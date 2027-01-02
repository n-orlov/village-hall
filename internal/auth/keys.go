package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/domain"
	"github.com/n-orlov/village-hall/internal/store"
)

// Errors a caller tells apart.
var (
	ErrKeyExists   = errors.New("key name already exists")
	ErrKeyNotFound = errors.New("key not found")
	ErrInvalidName = errors.New("key name must be 1-64 characters of a-z, A-Z, 0-9, '.', '_' or '-', starting with a letter or digit")
	// ErrOwnerNotOperator is a key owner that is no existing operator actor.
	ErrOwnerNotOperator = errors.New("a key's owner must be the handle of an existing operator")
)

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidateName reports whether name may name a key. A name is typed back into
// commands and appears in URL paths, so it holds no separator or space.
func ValidateName(name string) error {
	if !namePattern.MatchString(name) {
		return ErrInvalidName
	}
	return nil
}

// Key is one api_keys row. It never holds the key itself.
type Key struct {
	ID            string
	Name          string
	DisplayPrefix string
	CreatedAt     time.Time
	CreatedBy     string
	// Owner is the handle of the operator actor that owns the key, or empty
	// when none was known when the key was made and no start of `serve` has
	// given it one since (SPEC 3.3).
	Owner string
	// Role, Scope, Initiatives (slugs, sorted), Tags (sorted), Delegate and
	// Prefix are the key's grant (SPEC 4.13). Scope is `follow`, `initiatives`
	// or `tags`; Prefix is empty for no handle prefix.
	Role        string
	Scope       string
	Initiatives []string
	Tags        []string
	Delegate    bool
	Prefix      string

	LastUsedAt *time.Time
	ExpiresAt  *time.Time
	RevokedAt  *time.Time
}

// Status is "revoked", "expired" or "active" at the instant now.
func (k Key) Status(now time.Time) string {
	switch {
	case k.RevokedAt != nil:
		return "revoked"
	case k.ExpiresAt != nil && !now.Before(*k.ExpiresAt):
		return "expired"
	}
	return "active"
}

// Keys reads and writes the api_keys table of one store.
type Keys struct {
	Store *store.Store
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// People are the handles that are a person's by configuration, whether or
	// not they have a row yet: no handle prefix may start one of them.
	People []string
}

func (k Keys) now() time.Time {
	if k.Now != nil {
		return k.Now().UTC()
	}
	return time.Now().UTC()
}

var keyColumns = []string{"id", "name", "key_hash", "display_prefix", "created_at", "created_by", "expires_at", "owner",
	"role", "scope", "delegate", "handle_prefix"}

// execer is the part of *sql.DB and *sql.Tx that writes.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// newRow makes a key and its row for name. The plaintext is returned once. A
// ttl above zero sets expires_at.
func (k Keys) newRow(name, createdBy string, ttl time.Duration) (string, Key, error) {
	if err := ValidateName(name); err != nil {
		return "", Key{}, err
	}
	now := k.now()
	plain, err := NewKey()
	if err != nil {
		return "", Key{}, err
	}
	id, err := domain.NewULID(now)
	if err != nil {
		return "", Key{}, err
	}
	row := Key{ID: id, Name: name, DisplayPrefix: DisplayPrefix(plain), CreatedAt: now, CreatedBy: createdBy, Role: RoleAgent, Scope: ScopeFollow}
	if ttl > 0 {
		at := now.Add(ttl)
		row.ExpiresAt = &at
	}
	return plain, row, nil
}

// Create makes a key called name and returns it with its row. The plaintext
// is returned once and stored nowhere: the row keeps its hash and display
// prefix. A ttl above zero sets expires_at. It records no event: it is the
// command line's path, which has no actor. The key has the default grant and
// no owner.
func (k Keys) Create(ctx context.Context, name, createdBy string, ttl time.Duration) (string, Key, error) {
	plain, row, err := k.newRow(name, createdBy, ttl)
	if err != nil {
		return "", Key{}, err
	}
	if err := k.insert(ctx, k.Store.WriterFor(ctx), row, HashKey(plain), nil); err != nil {
		return "", Key{}, err
	}
	return plain, row, nil
}

// CreateOwned is Create for a key owned by the operator actor with the handle
// owner, with the grant ask names. A handle that names no operator is
// ErrOwnerNotOperator, a grant the owner cannot give is refused (keygrant.go),
// and nothing is written.
func (k Keys) CreateOwned(ctx context.Context, name, createdBy, owner string, ttl time.Duration, ask KeyAsk) (string, Key, error) {
	plain, row, err := k.newRow(name, createdBy, ttl)
	if err != nil {
		return "", Key{}, err
	}
	row.Owner = owner
	err = k.inTx(ctx, func(tx *sql.Tx) error {
		if err := k.lockPrefixes(ctx, tx, ask); err != nil {
			return err
		}
		id, err := audit.OperatorID(ctx, tx, k.Store.Dialect(), owner)
		if err != nil {
			return fmt.Errorf("create key: %w", err)
		}
		if id == "" {
			return fmt.Errorf("%w: %s", ErrOwnerNotOperator, owner)
		}
		return k.insertGranted(ctx, tx, &row, plain, id, ask)
	})
	if err != nil {
		return "", Key{}, err
	}
	return plain, row, nil
}

// CreateDefaultOwned is Create for a key made without --owner: its owner is the
// person preferred while they are an admin, otherwise the earliest admin
// (defaultOwner), and the key has no owner while there is no admin, and then
// takes only the default grant or delegate. The choice and the insert share one
// transaction.
func (k Keys) CreateDefaultOwned(ctx context.Context, name, createdBy, preferred string, ttl time.Duration, ask KeyAsk) (string, Key, error) {
	plain, row, err := k.newRow(name, createdBy, ttl)
	if err != nil {
		return "", Key{}, err
	}
	err = k.inTx(ctx, func(tx *sql.Tx) error {
		if err := k.lockPrefixes(ctx, tx, ask); err != nil {
			return err
		}
		id, handle, err := defaultOwner(ctx, tx, k.Store.Dialect(), preferred)
		if err != nil {
			return fmt.Errorf("create key: %w", err)
		}
		row.Owner = handle
		return k.insertGranted(ctx, tx, &row, plain, id, ask)
	})
	if err != nil {
		return "", Key{}, err
	}
	return plain, row, nil
}

// CreateAs is Create for a request: created_by is who's principal, and the
// creation is appended to the events with that principal and who's actor, in
// the same transaction as the row. The key is owned by the operator behind the
// request: who's own actor for a session, the owner of the key the request came
// through (audit.WithOrigin) for a key; when the request has none the owner is
// null. The key carries the grant ask names, which the event's data shows.
func (k Keys) CreateAs(ctx context.Context, who Identity, name string, ttl time.Duration, ask KeyAsk) (string, Key, error) {
	plain, row, err := k.newRow(name, who.Principal, ttl)
	if err != nil {
		return "", Key{}, err
	}
	err = k.inTx(ctx, func(tx *sql.Tx) error {
		if err := k.lockPrefixes(ctx, tx, ask); err != nil {
			return err
		}
		return k.createAs(ctx, tx, who, &row, plain, ask)
	})
	if err != nil {
		return "", Key{}, err
	}
	return plain, row, nil
}

// createAs inserts row, owned by the operator behind the request, and appends
// the event of its creation, in tx.
func (k Keys) createAs(ctx context.Context, tx *sql.Tx, who Identity, row *Key, plain string, ask KeyAsk) error {
	d := k.Store.Dialect()
	actorID, err := audit.UpsertActor(ctx, tx, d, who.AuditActor(), row.CreatedAt)
	if err != nil {
		return err
	}
	owner, err := requestOwner(ctx, tx, d, who, actorID)
	if err != nil {
		return err
	}
	ownerID, owned := owner.(string)
	if owned {
		row.Owner = ownerHandle(ctx, who)
	}
	if err := k.insertGranted(ctx, tx, row, plain, ownerID, ask); err != nil {
		return err
	}
	return audit.AppendAs(ctx, tx, d, actorID, row.CreatedAt, audit.Event{
		Principal: who.Principal, Type: EventKeyCreated, RefID: row.ID, Summary: "key " + row.Name + " created", Data: createdData(*row)})
}

// createdData is the data of the key_created event of row: its name, expiry and
// grant, never the key.
func createdData(row Key) map[string]any {
	data := map[string]any{"name": row.Name, "expires_at": nil, "role": row.Role, "delegate": row.Delegate}
	if row.ExpiresAt != nil {
		data["expires_at"] = row.ExpiresAt.Format(time.RFC3339)
	}
	if len(row.Initiatives) > 0 {
		data["initiatives"] = row.Initiatives
	}
	if len(row.Tags) > 0 {
		data["tags"] = row.Tags
	}
	if row.Prefix != "" {
		data["handle_prefix"] = row.Prefix
	}
	return data
}

// ownerHandle is the handle of the operator behind the request.
func ownerHandle(ctx context.Context, who Identity) string {
	if who.Operator {
		return strings.TrimSpace(who.Actor)
	}
	h, _ := audit.OriginFrom(ctx)
	return h
}

// requestOwner is the actor id of the operator behind the request, or nil when
// it has none: a session's own actor row, or the operator the request's origin
// names.
func requestOwner(ctx context.Context, tx *sql.Tx, d store.Dialect, who Identity, actorID string) (any, error) {
	if who.Operator {
		return actorID, nil
	}
	h, _ := audit.OriginFrom(ctx)
	if h == "" {
		return nil, nil
	}
	id, err := audit.OperatorID(ctx, tx, d, h)
	if err != nil || id == "" {
		return nil, err
	}
	return id, nil
}

// inTx runs f in a transaction on the writer and commits when f returns nil.
func (k Keys) inTx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := k.Store.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	if err := f(tx.Tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// insertGranted gives row the grant ask names, as far as its owner (the actor
// id, empty for none) may give it, and writes the row and the members of its
// scope in tx.
func (k Keys) insertGranted(ctx context.Context, tx *sql.Tx, row *Key, plain, owner string, ask KeyAsk) error {
	members, err := k.grantKey(ctx, tx, owner, ask, row)
	if err != nil {
		return err
	}
	var ownerID any
	if owner != "" {
		ownerID = owner
	}
	if err := k.insert(ctx, tx, *row, HashKey(plain), ownerID); err != nil {
		return err
	}
	d := k.Store.Dialect()
	for _, member := range members {
		if _, err := tx.ExecContext(ctx, d.Rebind(d.Insert("api_key_members", []string{"key_id", "member"})), row.ID, member); err != nil {
			return fmt.Errorf("create key: %w", err)
		}
	}
	return nil
}

func (k Keys) insert(ctx context.Context, ex execer, row Key, hash string, owner any) error {
	d := k.Store.Dialect()
	var expires any
	if row.ExpiresAt != nil {
		expires = store.EncodeTime(*row.ExpiresAt)
	}
	_, err := ex.ExecContext(ctx, d.Rebind(d.Insert("api_keys", keyColumns)),
		row.ID, row.Name, hash, row.DisplayPrefix, store.EncodeTime(row.CreatedAt), row.CreatedBy, expires, owner,
		row.Role, row.Scope, row.Delegate, row.Prefix)
	switch {
	case d.IsUniqueViolation(err):
		return fmt.Errorf("%w: %s", ErrKeyExists, row.Name)
	case err != nil:
		return fmt.Errorf("create key: %w", err)
	}
	return nil
}

// Revoke sets revoked_at on the key called name and reports whether it was
// already revoked, which leaves the first revocation time alone. It records no
// event: it is the command line's path.
func (k Keys) Revoke(ctx context.Context, name string) (already bool, err error) {
	err = k.inTx(ctx, func(tx *sql.Tx) error {
		_, already, err = k.revoke(ctx, tx, name)
		return err
	})
	return already, err
}

// RevokeAs is Revoke for a request: a revocation that happens is appended to
// the events with who's principal and actor, in the same transaction. It
// returns the key as it stands afterwards.
func (k Keys) RevokeAs(ctx context.Context, who Identity, name string) (key Key, already bool, err error) {
	err = k.inTx(ctx, func(tx *sql.Tx) error {
		var id string
		id, already, err = k.revoke(ctx, tx, name)
		if err != nil || already {
			return err
		}
		return record(ctx, tx, k.Store.Dialect(), who, k.now(), EventKeyRevoked, id, "key "+name+" revoked", map[string]any{"name": name})
	})
	if err != nil {
		return Key{}, false, err
	}
	key, err = k.Get(ctx, name)
	return key, already, err
}

// revoke revokes the key called name inside tx and returns its id.
func (k Keys) revoke(ctx context.Context, tx *sql.Tx, name string) (id string, already bool, err error) {
	d := k.Store.Dialect()
	var revoked sql.NullInt64
	err = tx.QueryRowContext(ctx, d.Rebind(`SELECT id, revoked_at FROM api_keys WHERE name = ?`), name).Scan(&id, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, fmt.Errorf("%w: %s", ErrKeyNotFound, name)
	}
	if err != nil {
		return "", false, fmt.Errorf("revoke key: %w", err)
	}
	if revoked.Valid {
		return id, true, nil
	}
	if _, err = tx.ExecContext(ctx, d.Rebind(`UPDATE api_keys SET revoked_at = ? WHERE id = ?`), store.EncodeTime(k.now()), id); err != nil {
		return "", false, fmt.Errorf("revoke key: %w", err)
	}
	return id, false, nil
}

// Get returns the key called name.
func (k Keys) Get(ctx context.Context, name string) (Key, error) {
	keys, err := k.query(ctx, ` WHERE k.name = ?`, name)
	if err != nil {
		return Key{}, err
	}
	if len(keys) == 0 {
		return Key{}, fmt.Errorf("%w: %s", ErrKeyNotFound, name)
	}
	return keys[0], nil
}

// List returns every key, oldest first.
func (k Keys) List(ctx context.Context) ([]Key, error) {
	return k.query(ctx, ``)
}

func (k Keys) query(ctx context.Context, where string, args ...any) ([]Key, error) {
	d := k.Store.Dialect()
	rows, err := k.Store.ReaderFor(ctx).QueryContext(ctx, d.Rebind(
		`SELECT k.id, k.name, k.display_prefix, k.created_at, k.created_by, k.last_used_at, k.expires_at, k.revoked_at, o.handle,
		k.role, k.scope, k.delegate, k.handle_prefix
		FROM api_keys k LEFT JOIN actors o ON o.id = k.owner`+where+` ORDER BY k.n`), args...)
	if err != nil {
		return nil, fmt.Errorf("list keys: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var keys []Key
	for rows.Next() {
		key, err := scanKey(rows)
		if err != nil {
			return nil, fmt.Errorf("list keys: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list keys: %w", err)
	}
	return keys, k.loadKeyMembers(ctx, keys, where, args)
}

// loadKeyMembers fills in the initiatives and tags of the narrowed keys of keys,
// which the condition where selected.
func (k Keys) loadKeyMembers(ctx context.Context, keys []Key, where string, args []any) error {
	members := map[string][]string{}
	err := Grants{Store: k.Store}.each(ctx, k.Store.ReaderFor(ctx), `SELECT m.key_id, COALESCE(i.slug, m.member) FROM api_key_members m
		JOIN api_keys k ON k.id = m.key_id LEFT JOIN initiatives i ON k.scope = 'initiatives' AND i.id = m.member`+where+` ORDER BY 1, 2`,
		args, func(rows *sql.Rows) error {
			var id, member string
			err := rows.Scan(&id, &member)
			members[id] = append(members[id], member)
			return err
		})
	for i := range keys {
		switch keys[i].Scope {
		case ScopeInitiatives:
			keys[i].Initiatives = members[keys[i].ID]
		case ScopeTags:
			keys[i].Tags = members[keys[i].ID]
		}
	}
	return err
}

func scanKey(rows *sql.Rows) (Key, error) {
	var key Key
	var created int64
	var used, expires, revoked sql.NullInt64
	var owner sql.NullString
	err := rows.Scan(&key.ID, &key.Name, &key.DisplayPrefix, &created, &key.CreatedBy, &used, &expires, &revoked, &owner,
		&key.Role, &key.Scope, &key.Delegate, &key.Prefix)
	key.Owner = owner.String
	key.CreatedAt = store.DecodeTime(created)
	key.LastUsedAt, key.ExpiresAt, key.RevokedAt = nullTime(used), nullTime(expires), nullTime(revoked)
	return key, err
}

func nullTime(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := store.DecodeTime(v.Int64)
	return &t
}
