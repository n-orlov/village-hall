package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/domain"
	"github.com/n-orlov/village-hall/internal/store"
)

// The roles of a grant, lowest first, and the kinds of its scope.
const (
	RoleViewer   = "viewer"
	RoleAgent    = "agent"
	RoleOperator = "operator"
	RoleAdmin    = "admin"

	ScopeAll         = "all"
	ScopeInitiatives = "initiatives"
	ScopeTags        = "tags"
)

// Grants reads and writes the grants of people of one store (SPEC 4.13). A
// person is an `operator` actor row.
type Grants struct {
	Store *store.Store
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

func (g Grants) now() time.Time {
	if g.Now != nil {
		return g.Now().UTC()
	}
	return time.Now().UTC()
}

// FirstStart gives `admin` with scope `all` to each of people who holds no
// grant, creating their rows, once per database: the first call records that it
// was made, and every later call gives nothing and reports false. Each grant
// appends one grant_added event made by the person bootstrap under principal, in
// the one transaction of the record, the rows and the grants. The grants are
// made in the order of people, so of those made here the first is the earliest
// admin.
func (g Grants) FirstStart(ctx context.Context, bootstrap, principal string, people []string) (bool, error) {
	tx, err := g.Store.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("first start: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	first, err := g.claimFirstStart(ctx, tx.Tx)
	if err != nil || !first {
		return false, err
	}
	if err := g.grantAdmins(ctx, tx.Tx, bootstrap, principal, people); err != nil {
		return false, fmt.Errorf("first start: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("first start: %w", err)
	}
	return true, nil
}

// claimFirstStart writes the record of the first start and reports whether this
// call wrote it. A second server that starts at the same moment waits here for
// the first one's transaction and then finds the record.
func (g Grants) claimFirstStart(ctx context.Context, tx *sql.Tx) (bool, error) {
	res, err := tx.ExecContext(ctx, g.Store.Dialect().Rebind(
		`INSERT INTO first_start (id, done_at) VALUES (1, ?) ON CONFLICT (id) DO NOTHING`), store.EncodeTime(g.now()))
	if err != nil {
		return false, fmt.Errorf("first start: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("first start: %w", err)
	}
	return n == 1, nil
}

// grantAdmins makes the grants of FirstStart in tx.
func (g Grants) grantAdmins(ctx context.Context, tx *sql.Tx, bootstrap, principal string, people []string) error {
	missing, err := g.withoutGrant(ctx, tx, people)
	if err != nil || len(missing) == 0 {
		return err
	}
	now := g.now()
	bootstrap = strings.TrimSpace(bootstrap)
	ids, err := g.personRows(ctx, tx, append([]string{bootstrap}, missing...), now)
	if err != nil {
		return err
	}
	for _, handle := range missing {
		if err := g.addAdmin(ctx, tx, ids[bootstrap], principal, ids[handle], handle, now); err != nil {
			return err
		}
	}
	return nil
}

// withoutGrant is the handles of people who hold no grant, each once, in the
// order given.
func (g Grants) withoutGrant(ctx context.Context, tx *sql.Tx, people []string) ([]string, error) {
	var missing []string
	for _, p := range people {
		handle := strings.TrimSpace(p)
		if slices.Contains(missing, handle) {
			continue
		}
		var n int
		err := tx.QueryRowContext(ctx, g.Store.Dialect().Rebind(
			`SELECT COUNT(*) FROM grants g JOIN actors a ON a.id = g.actor_id WHERE a.handle = ?`), handle).Scan(&n)
		if err != nil {
			return nil, fmt.Errorf("grants of %s: %w", handle, err)
		}
		if n == 0 {
			missing = append(missing, handle)
		}
	}
	return missing, nil
}

// personRows makes sure each handle has a person's row and returns the ids by
// handle. The rows are taken in handle order, as every write that takes two of
// them does (audit.UpsertActorAndBehalf).
func (g Grants) personRows(ctx context.Context, tx *sql.Tx, handles []string, now time.Time) (map[string]string, error) {
	sorted := slices.Clone(handles)
	slices.Sort(sorted)
	ids := map[string]string{}
	for _, handle := range slices.Compact(sorted) {
		id, err := audit.UpsertActor(ctx, tx, g.Store.Dialect(), audit.Actor{Handle: handle, Operator: true}, now)
		if err != nil {
			return nil, err
		}
		ids[handle] = id
	}
	return ids, nil
}

// addAdmin writes one `admin` grant of the person row personID and its event,
// made by the actor row actorID.
func (g Grants) addAdmin(ctx context.Context, tx *sql.Tx, actorID, principal, personID, handle string, now time.Time) error {
	d := g.Store.Dialect()
	id, err := domain.NewULID(now)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, d.Rebind(d.Insert("grants", []string{"id", "actor_id", "role", "scope", "created_at", "created_by"})),
		id, personID, RoleAdmin, ScopeAll, store.EncodeTime(now), principal)
	if err != nil {
		return fmt.Errorf("grant %s: %w", handle, err)
	}
	return audit.AppendAs(ctx, tx, d, actorID, now, audit.Event{
		Principal: principal, Type: EventGrantAdded, RefID: id,
		Summary: "grant " + RoleAdmin + " " + ScopeAll + " to " + handle,
		Data:    map[string]any{"handle": handle, "role": RoleAdmin, "scope": ScopeAll},
	})
}

// earliestAdmin orders the `admin` grants by the time they were made and then
// their id, the person named by its one argument before all others.
const earliestAdmin = ` FROM grants g JOIN actors a ON a.id = g.actor_id WHERE g.role = 'admin'
	ORDER BY CASE WHEN a.handle = ? THEN 0 ELSE 1 END, g.created_at, g.id LIMIT 1`

// defaultOwner is the person a key made without an owner goes to: preferred
// while they are an admin, otherwise the earliest admin. It returns empty
// strings while there is no admin.
func defaultOwner(ctx context.Context, tx *sql.Tx, d store.Dialect, preferred string) (id, handle string, err error) {
	err = tx.QueryRowContext(ctx, d.Rebind(`SELECT a.id, a.handle`+earliestAdmin), strings.TrimSpace(preferred)).Scan(&id, &handle)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("earliest admin: %w", err)
	}
	return id, handle, nil
}

// OwnKeys gives every key without an owner the earliest admin as its owner and
// returns how many it gave one. While there is no admin it changes nothing.
func (g Grants) OwnKeys(ctx context.Context) (int64, error) {
	res, err := g.Store.WriterFor(ctx).ExecContext(ctx,
		`UPDATE api_keys SET owner = (SELECT g.actor_id FROM grants g WHERE g.role = 'admin' ORDER BY g.created_at, g.id LIMIT 1)
		WHERE owner IS NULL AND EXISTS (SELECT 1 FROM grants WHERE role = 'admin')`)
	if err != nil {
		return 0, fmt.Errorf("own keys: %w", err)
	}
	return res.RowsAffected()
}
