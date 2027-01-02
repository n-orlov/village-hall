package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/n-orlov/village-hall/internal/auth"
	"github.com/n-orlov/village-hall/internal/store"
)

// GrantsUsage is the single line printed to stderr for a malformed
// `vh admin grants` command line.
const GrantsUsage = "usage: vh admin grants add <handle> --role <role> (--all | --initiative <slug>... | --tag <tag>...) | list [<handle>] [--json] | remove <grant id> | revoke <handle>"

// grantsAction is one `vh admin grants` subcommand, parsed and ready to run.
type grantsAction func(context.Context, auth.Grants) error

// grantsCommand is a subcommand: the flags it takes, how many positional
// arguments, and the action they give, or false when they are no command line.
type grantsCommand struct {
	flags    []flagSpec
	min, max int
	action   func(p parsedArgs, stdout io.Writer) (grantsAction, bool)
}

var grantsCommands = map[string]grantsCommand{
	"add":    {flags: grantAddFlags, min: 1, max: 1, action: addGrant},
	"list":   {flags: grantListFlags, max: 1, action: listGrants},
	"remove": {min: 1, max: 1, action: removeGrant},
	"revoke": {min: 1, max: 1, action: revokeGrants},
}

// parseGrants reads the subcommand and its arguments.
func parseGrants(args []string, stdout io.Writer) (grantsAction, bool) {
	if len(args) == 0 {
		return nil, false
	}
	cmd, ok := grantsCommands[args[0]]
	if !ok {
		return nil, false
	}
	p, ok := parseArgs(args[1:], cmd.flags)
	if !ok || len(p.pos) < cmd.min || len(p.pos) > cmd.max {
		return nil, false
	}
	return cmd.action(p, stdout)
}

// adminGrants runs `vh admin grants ...` against the database directly.
func adminGrants(args []string, stdout, stderr io.Writer, env Env) int {
	run, ok := parseGrants(args, stdout)
	if !ok {
		_, _ = fmt.Fprintln(stderr, GrantsUsage)
		return ExitUsage
	}
	return withStore(env, stderr, func(ctx context.Context, st *store.Store) int {
		if err := run(ctx, auth.Grants{Store: st}); err != nil {
			return grantsRefused(stderr, err)
		}
		return ExitOK
	})
}

// grantsRefused prints the one stderr line of a failed subcommand and returns
// its exit code.
func grantsRefused(stderr io.Writer, err error) int {
	for _, r := range []struct {
		kind error
		next string
		code int
	}{
		{auth.ErrGrantInvalid, "", ExitUsage},
		{auth.ErrGrantUnknown, " → vh admin grants list", ExitNotFound},
		{auth.ErrGrantInitiative, " → vh init ls", ExitNotFound},
		{auth.ErrLastAdmin, " → vh admin grants add <handle> --role admin --all", ExitConflict},
	} {
		if errors.Is(err, r.kind) {
			_, _ = fmt.Fprintf(stderr, "vh: %v%s\n", err, r.next)
			return r.code
		}
	}
	return fail(stderr, err)
}

func addGrant(p parsedArgs, stdout io.Writer) (grantsAction, bool) {
	if p.count("--role") != 1 {
		return nil, false
	}
	n := auth.NewGrant{
		Handle: p.pos[0], Role: p.values["--role"][0], All: p.has("--all"),
		Initiatives: p.values["--initiative"], Tags: p.values["--tag"],
	}
	return func(ctx context.Context, g auth.Grants) error {
		grant, err := g.Add(ctx, adminCreatedBy, n)
		if err == nil {
			_, _ = fmt.Fprintf(stdout, "ok grant %s %s %s to %s\n", grant.ID, grant.Role, grantScope(grant), grant.Handle)
		}
		return err
	}, true
}

func listGrants(p parsedArgs, stdout io.Writer) (grantsAction, bool) {
	handle := ""
	if len(p.pos) == 1 {
		handle = strings.TrimSpace(p.pos[0])
	}
	return func(ctx context.Context, g auth.Grants) error {
		grants, err := g.List(ctx, handle)
		if err != nil {
			return err
		}
		if p.has("--json") {
			return json.NewEncoder(stdout).Encode(map[string]any{"grants": append([]auth.Grant{}, grants...)})
		}
		for _, grant := range grants {
			_, _ = fmt.Fprintf(stdout, "%s %s %s %s\n", grant.ID, grant.Handle, grant.Role, grantScope(grant))
		}
		return nil
	}, true
}

// grantScope is the scope of a grant as a line shows it: `all`, or the kind and
// its members.
func grantScope(g auth.Grant) string {
	if members := append(append([]string{}, g.Initiatives...), g.Tags...); len(members) > 0 {
		return g.Scope + " " + strings.Join(members, ",")
	}
	return g.Scope
}

func removeGrant(p parsedArgs, stdout io.Writer) (grantsAction, bool) {
	return func(ctx context.Context, g auth.Grants) error {
		grant, err := g.Remove(ctx, adminCreatedBy, p.pos[0])
		if err == nil {
			_, _ = fmt.Fprintf(stdout, "ok grant %s removed from %s\n", grant.ID, grant.Handle)
		}
		return err
	}, true
}

func revokeGrants(p parsedArgs, stdout io.Writer) (grantsAction, bool) {
	handle := strings.TrimSpace(p.pos[0])
	return func(ctx context.Context, g auth.Grants) error {
		gone, err := g.Revoke(ctx, adminCreatedBy, handle)
		if err == nil {
			_, _ = fmt.Fprintf(stdout, "ok grants of %s revoked: %d\n", handle, len(gone))
		}
		return err
	}, true
}
