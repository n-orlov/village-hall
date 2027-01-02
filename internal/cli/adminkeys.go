package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/n-orlov/village-hall/internal/auth"
	"github.com/n-orlov/village-hall/internal/domain"
	"github.com/n-orlov/village-hall/internal/envvar"
	"github.com/n-orlov/village-hall/internal/store"
)

// KeysUsage is the single line printed to stderr for a malformed
// `vh admin keys` command line.
const KeysUsage = "usage: vh admin keys create <name> [--expires 90d] [--owner <handle>] [--role <role>] " +
	"[--initiative <slug>... | --tag <tag>...] [--delegate] [--prefix <prefix>] | list | revoke <name>"

// ExitNotFound is the exit code for an unknown name (SPEC §8.1).
const ExitNotFound = 4

// adminCreatedBy is the created_by of a key made from the command line.
const adminCreatedBy = "admin-cli"

const dateLayout = "2006-01-02"

// ParseExpiry reads an --expires value (see auth.ParseExpiry).
func ParseExpiry(s string) (time.Duration, error) {
	d, err := auth.ParseExpiry(s)
	if err != nil {
		return 0, fmt.Errorf("--expires %w", err)
	}
	return d, nil
}

// createOpts is what `vh admin keys create` was asked for: the key's name, its
// lifetime, the handle of the operator that owns it (empty: the default) and its
// grant.
type createOpts struct {
	name  string
	ttl   time.Duration
	owner string
	grant auth.KeyAsk
	// defaultOwner is VH_OPERATOR_HANDLE, the owner when --owner is not given.
	defaultOwner string
}

// createFlags are the flags of `vh admin keys create`, each with whether it
// takes a value.
var createFlags = []flagSpec{{"--expires", true}, {"--owner", true}, {"--role", true},
	{"--initiative", true}, {"--tag", true}, {"--delegate", false}, {"--prefix", true}}

// parseCreate reads `<name>` and the flags of createFlags in any order.
func parseCreate(args []string) (createOpts, error) {
	var o createOpts
	for i := 0; i < len(args); i++ {
		var err error
		if o, i, err = createArg(args, i, o); err != nil {
			return createOpts{}, err
		}
	}
	if o.name == "" {
		return createOpts{}, errUsage
	}
	return o, nil
}

// createArg reads args[i], which is the name or a flag with its value, and
// returns the options after it and the index of the last argument it consumed.
func createArg(args []string, i int, o createOpts) (createOpts, int, error) {
	if !strings.HasPrefix(args[i], "-") {
		if o.name != "" {
			return o, i, errUsage
		}
		o.name = args[i]
		return o, i, nil
	}
	flag, value, i, err := flagAt(args, i)
	switch {
	case err != nil:
		return o, i, err
	case flag == "--delegate":
		o.grant.Delegate = true
		return o, i, nil
	}
	o, err = createFlag(o, flag, value)
	return o, i, err
}

// flagAt reads the flag of createFlags at args[i] and its value, joined to it by
// `=` or the next argument, and the index of the last argument it consumed. A
// flag that takes no value has none.
func flagAt(args []string, i int) (flag, value string, last int, err error) {
	flag, value, joined := strings.Cut(args[i], "=")
	spec := slices.IndexFunc(createFlags, func(f flagSpec) bool { return f.Name == flag })
	switch {
	case spec < 0:
		return flag, value, i, errUsage
	case !createFlags[spec].Value:
		if joined {
			return flag, value, i, errUsage
		}
	case !joined:
		if i+1 >= len(args) {
			return flag, value, i, errUsage
		}
		i++
		value = args[i]
	}
	return flag, value, i, nil
}

// createFlag sets the option the flag names to its value.
func createFlag(o createOpts, flag, value string) (createOpts, error) {
	var err error
	switch flag {
	case "--owner":
		if err := domain.ValidateHandle(value); err != nil {
			return o, fmt.Errorf("--owner %w", err)
		}
		o.owner = value
	case "--expires":
		o.ttl, err = ParseExpiry(value)
	default:
		o, err = grantFlag(o, flag, value)
	}
	return o, err
}

// grantFlag adds to the key's grant what the flag says. An empty value is
// refused: `--initiative "$UNSET"` must not make a key that is not narrowed.
func grantFlag(o createOpts, flag, value string) (createOpts, error) {
	if value == "" {
		return o, fmt.Errorf("%s needs a value", flag)
	}
	switch flag {
	case "--role":
		o.grant.Role = &value
	case "--initiative":
		o.grant.Initiatives = append(o.grant.Initiatives, value)
	case "--tag":
		o.grant.Tags = append(o.grant.Tags, value)
	case "--prefix":
		o.grant.Prefix = value
	}
	return o, nil
}

var errUsage = errors.New("usage")

// keysAction is one `vh admin keys` subcommand, parsed and ready to run on
// an open database.
type keysAction func(context.Context, auth.Keys) int

// parseKeys reads the subcommand and its arguments.
func parseKeys(args []string, stdout, stderr io.Writer, env Env) (keysAction, error) {
	if len(args) == 0 {
		return nil, errUsage
	}
	switch rest := args[1:]; args[0] {
	case "create":
		return parseCreateAction(rest, stdout, stderr, env)
	case "list":
		if len(rest) == 0 {
			return func(ctx context.Context, k auth.Keys) int { return listKeys(ctx, k, stdout, stderr) }, nil
		}
	case "revoke":
		if len(rest) == 1 {
			return func(ctx context.Context, k auth.Keys) int { return revokeKey(ctx, k, stdout, stderr, rest[0]) }, nil
		}
	}
	return nil, errUsage
}

// parseCreateAction reads the arguments of `vh admin keys create` and what the
// environment says about its owner.
func parseCreateAction(args []string, stdout, stderr io.Writer, env Env) (keysAction, error) {
	opts, err := parseCreate(args)
	if err != nil {
		return nil, err
	}
	opts.defaultOwner = envvar.OperatorHandle.Get(env)
	var people []string
	// Only a handle prefix is compared with them.
	if opts.grant.Prefix != "" {
		if people, err = configuredPeople(env); err != nil {
			return nil, err
		}
	}
	return func(ctx context.Context, k auth.Keys) int {
		k.People = people
		return createKey(ctx, k, stdout, stderr, opts)
	}, nil
}

// adminKeys runs `vh admin keys ...` against the database directly.
func adminKeys(args []string, stdout, stderr io.Writer, env Env) int {
	run, err := parseKeys(args, stdout, stderr, env)
	if err != nil {
		return keysArgError(stderr, err)
	}
	return withKeys(env, stderr, run)
}

func keysUsage(stderr io.Writer) int {
	_, _ = fmt.Fprintln(stderr, KeysUsage)
	return ExitUsage
}

func keysArgError(stderr io.Writer, err error) int {
	if errors.Is(err, errUsage) {
		return keysUsage(stderr)
	}
	_, _ = fmt.Fprintf(stderr, "vh: %v\n", err)
	return ExitUsage
}

// withKeys runs f on the keys of the migrated database named by VH_DB_URL.
func withKeys(env Env, stderr io.Writer, f keysAction) int {
	return withStore(env, stderr, func(ctx context.Context, st *store.Store) int {
		return f(ctx, auth.Keys{Store: st})
	})
}

// withStore opens the migrated database named by VH_DB_URL and runs f.
func withStore(env Env, stderr io.Writer, f func(context.Context, *store.Store) int) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	st, err := store.Open(dbURL(env))
	if err != nil {
		return fail(stderr, err)
	}
	defer func() { _ = st.Close() }()
	if err := st.Ready(ctx); err != nil {
		if errors.Is(err, store.ErrNotMigrated) {
			err = fmt.Errorf("%w → vh admin migrate", err)
		}
		return fail(stderr, err)
	}
	return f(ctx, st)
}

// makeKey creates the key. An --owner that names no operator is refused and
// changes nothing. Without --owner the owner is the person VH_OPERATOR_HANDLE
// names (default "operator") while they are an admin, otherwise the earliest
// admin, and the key has no owner while there is no admin.
func makeKey(ctx context.Context, k auth.Keys, o createOpts) (string, auth.Key, error) {
	if o.owner != "" {
		return k.CreateOwned(ctx, o.name, adminCreatedBy, o.owner, o.ttl, o.grant)
	}
	return k.CreateDefaultOwned(ctx, o.name, adminCreatedBy, orDefaultOperator(o.defaultOwner), o.ttl, o.grant)
}

func createKey(ctx context.Context, k auth.Keys, stdout, stderr io.Writer, o createOpts) int {
	name := o.name
	plain, row, err := makeKey(ctx, k, o)
	if code, refused := grantRefused(stderr, err); refused {
		return code
	}
	switch {
	case errors.Is(err, auth.ErrOwnerNotOperator):
		return ownerRefused(stderr, o.owner)
	case errors.Is(err, auth.ErrInvalidName):
		return keysArgError(stderr, err)
	case errors.Is(err, auth.ErrKeyExists):
		_, _ = fmt.Fprintf(stderr, "vh: key %q already exists → vh admin keys list\n", name)
		return ExitError
	case err != nil:
		return fail(stderr, err)
	}
	exp := ""
	if row.ExpiresAt != nil {
		exp = " exp " + row.ExpiresAt.Format(dateLayout)
	}
	_, _ = fmt.Fprintf(stdout, "ok key %s created%s %s\n", row.Name, exp, plain)
	return ExitOK
}

// grantRefused prints the one stderr line for a refused grant and returns the
// exit code, or false when err is no such refusal.
func grantRefused(stderr io.Writer, err error) (int, bool) {
	for _, r := range []struct {
		kind error
		code int
		hint string
	}{
		{auth.ErrKeyGrantInvalid, ExitUsage, ""},
		{auth.ErrGrantInitiative, ExitNotFound, " → vh init ls"},
		{auth.ErrKeyGrantForbidden, ExitError, " → vh admin grants list"},
		{auth.ErrKeyPrefixTaken, ExitError, " → choose another --prefix"},
	} {
		if errors.Is(err, r.kind) {
			_, _ = fmt.Fprintf(stderr, "vh: %v%s\n", err, r.hint)
			return r.code, true
		}
	}
	return 0, false
}

func listKeys(ctx context.Context, k auth.Keys, stdout, stderr io.Writer) int {
	keys, err := k.List(ctx)
	if err != nil {
		return fail(stderr, err)
	}
	now := time.Now().UTC()
	for _, key := range keys {
		_, _ = fmt.Fprintln(stdout, keyLine(key, now))
	}
	return ExitOK
}

// keyLine is one list line: name, display prefix, status, the dates the key
// has, then its grant.
func keyLine(key auth.Key, now time.Time) string {
	line := fmt.Sprintf("%s %s%s %s created %s", key.Name, auth.KeyPrefix, key.DisplayPrefix,
		key.Status(now), key.CreatedAt.Format(dateLayout))
	for _, d := range []struct {
		label string
		at    *time.Time
	}{{"exp", key.ExpiresAt}, {"used", key.LastUsedAt}, {"revoked", key.RevokedAt}} {
		if d.at != nil {
			line += " " + d.label + " " + d.at.Format(dateLayout)
		}
	}
	return line + grantWords(key)
}

// grantWords is the grant of a list line: the role, then the initiatives or the
// tags that narrow the key, `delegate` and the handle prefix, each where the key
// has it.
func grantWords(key auth.Key) string {
	words := " role " + key.Role
	if len(key.Initiatives) > 0 {
		words += " initiatives " + strings.Join(key.Initiatives, ",")
	}
	if len(key.Tags) > 0 {
		words += " tags " + strings.Join(key.Tags, ",")
	}
	if key.Delegate {
		words += " delegate"
	}
	if key.Prefix != "" {
		words += " prefix " + key.Prefix
	}
	return words
}

func revokeKey(ctx context.Context, k auth.Keys, stdout, stderr io.Writer, name string) int {
	already, err := k.Revoke(ctx, name)
	switch {
	case errors.Is(err, auth.ErrKeyNotFound):
		_, _ = fmt.Fprintf(stderr, "vh: key %q not found → vh admin keys list\n", name)
		return ExitNotFound
	case err != nil:
		return fail(stderr, err)
	case already:
		_, _ = fmt.Fprintf(stdout, "ok key %s already revoked\n", name)
	default:
		_, _ = fmt.Fprintf(stdout, "ok key %s revoked\n", name)
	}
	return ExitOK
}

// ownerRefused prints the one stderr line for an --owner that is no operator.
func ownerRefused(stderr io.Writer, owner string) int {
	_, _ = fmt.Fprintf(stderr, "vh: --owner %q is not an operator (an operator exists once its browser session has signed in)\n", owner)
	return ExitUsage
}
