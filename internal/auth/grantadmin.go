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

// systemActor is the actor of an event that `vh admin grants` writes: the
// command line acts for no person, and above all not for the one the grant is
// about. No grant may name a handle under systemPrefix.
const (
	systemPrefix = "system:"
	systemActor  = systemPrefix + "admin-cli"
)

// The kinds of a refused change of the grants. A refused call writes nothing.
var (
	// ErrGrantInvalid is a role, a scope, a handle or a tag that cannot be.
	ErrGrantInvalid = errors.New("invalid grant")
	// ErrGrantUnknown is a grant or a person that does not exist.
	ErrGrantUnknown = errors.New("unknown grant")
	// ErrGrantInitiative is a scope that names no initiative.
	ErrGrantInitiative = errors.New("unknown initiative")
	// ErrLastAdmin is the removal of the last `admin` grant.
	ErrLastAdmin = errors.New("last admin grant")
)

// grantRefusal is an error of one of the kinds above with its own words.
type grantRefusal struct {
	kind error
	msg  string
}

func (r grantRefusal) Error() string { return r.msg }
func (r grantRefusal) Unwrap() error { return r.kind }

func refuse(kind error, format string, args ...any) error {
	return grantRefusal{kind: kind, msg: fmt.Sprintf(format, args...)}
}

// Grant is one grant of a person. Initiatives holds the slugs of a scope by
// initiatives and Tags the tags of a scope by tags, each sorted.
type Grant struct {
	ID          string    `json:"id"`
	Handle      string    `json:"handle"`
	Role        string    `json:"role"`
	Scope       string    `json:"scope"`
	Initiatives []string  `json:"initiatives,omitempty"`
	Tags        []string  `json:"tags,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	CreatedBy   string    `json:"created_by"`
}

// NewGrant is the grant Add is asked to make. Exactly one of All, Initiatives
// (slugs) and Tags says its scope.
type NewGrant struct {
	Handle, Role      string
	All               bool
	Initiatives, Tags []string
}

// scope is the kind of the scope n names; none and two kinds are refused.
func (n NewGrant) scope() (string, error) {
	var kinds []string
	for _, k := range []struct {
		name  string
		given bool
	}{{ScopeAll, n.All}, {ScopeInitiatives, len(n.Initiatives) > 0}, {ScopeTags, len(n.Tags) > 0}} {
		if k.given {
			kinds = append(kinds, k.name)
		}
	}
	switch len(kinds) {
	case 0:
		return "", refuse(ErrGrantInvalid, "a grant needs a scope: --all, --initiative <slug> or --tag <tag>")
	case 1:
		return kinds[0], nil
	}
	return "", refuse(ErrGrantInvalid, "a grant takes one kind of scope: --all, --initiative or --tag, not %s", strings.Join(kinds, " and "))
}

// check returns the grant n asks for, without what only the database knows: its
// handle, role and scope, and its tags normalised.
func (n NewGrant) check() (Grant, error) {
	g := Grant{Handle: strings.TrimSpace(n.Handle), Role: n.Role}
	if !slices.Contains([]string{RoleViewer, RoleAgent, RoleOperator, RoleAdmin}, g.Role) {
		return g, refuse(ErrGrantInvalid, "role %q is not viewer, agent, operator or admin", g.Role)
	}
	var err error
	if g.Scope, err = n.scope(); err != nil {
		return g, err
	}
	if g.Role == RoleAdmin && g.Scope != ScopeAll {
		return g, refuse(ErrGrantInvalid, "an admin grant takes --all")
	}
	if err := checkPersonHandle(g.Handle); err != nil {
		return g, err
	}
	g.Tags, err = grantTags(n.Tags)
	return g, err
}

// checkPersonHandle refuses a handle no person can have.
func checkPersonHandle(handle string) error {
	if err := domain.ValidateHandle(handle); err != nil {
		return refuse(ErrGrantInvalid, "%v", err)
	}
	if strings.HasPrefix(handle, systemPrefix) {
		return refuse(ErrGrantInvalid, "a person's handle does not start with %q", systemPrefix)
	}
	return nil
}

// grantTags normalises the tags of a scope as the tags of an initiative are
// (domain.NormalizeTags), one at a time: a scope holds as many as are named.
func grantTags(tags []string) ([]string, error) {
	var out []string
	for _, tag := range tags {
		one, err := domain.NormalizeTags([]string{tag})
		if err != nil {
			return nil, refuse(ErrGrantInvalid, "%v", err)
		}
		out = append(out, one...)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// inTx runs f in one transaction that belongs to no request, so the events it
// appends name no origin.
func (g Grants) inTx(ctx context.Context, f func(context.Context, *sql.Tx) error) error {
	ctx = audit.WithOrigin(ctx, "")
	return Keys{Store: g.Store, Now: g.Now}.inTx(ctx, func(tx *sql.Tx) error { return f(ctx, tx) })
}

// Add makes the grant n asks for, creating the person's row when there is none
// and making an agent row of the handle a person's, and appends grant_added
// under principal, in one transaction.
func (g Grants) Add(ctx context.Context, principal string, n NewGrant) (Grant, error) {
	grant, err := n.check()
	if err != nil {
		return Grant{}, err
	}
	now := g.now()
	if grant.ID, err = domain.NewULID(now); err != nil {
		return Grant{}, err
	}
	grant.CreatedAt, grant.CreatedBy = now, principal
	err = g.inTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		ids, slugs, err := g.initiativeIDs(ctx, tx, n.Initiatives)
		if err != nil {
			return err
		}
		grant.Initiatives = slugs
		if err := g.insertGrant(ctx, tx, grant, slices.Concat(ids, grant.Tags)); err != nil {
			return err
		}
		return g.record(ctx, tx, principal, EventGrantAdded, "grant "+grant.Role+" "+grant.Scope+" to "+grant.Handle, grant)
	})
	if err != nil {
		return Grant{}, err
	}
	return grant, nil
}

// initiativeIDs is the ids and the slugs of the initiatives named, each once, in
// slug order. A slug that names none is refused.
func (g Grants) initiativeIDs(ctx context.Context, tx *sql.Tx, named []string) (ids, slugs []string, err error) {
	slugs = normalSlugs(named)
	for _, slug := range slugs {
		var id string
		err := tx.QueryRowContext(ctx, g.Store.Dialect().Rebind(`SELECT id FROM initiatives WHERE slug = ?`), slug).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, refuse(ErrGrantInitiative, "initiative %q not found", slug)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("initiative %s: %w", slug, err)
		}
		ids = append(ids, id)
	}
	return ids, slugs, nil
}

// normalSlugs is the slugs named, in lower case, each once, in order.
func normalSlugs(named []string) []string {
	var slugs []string
	for _, s := range named {
		slugs = append(slugs, strings.ToLower(strings.TrimSpace(s)))
	}
	slices.Sort(slugs)
	return slices.Compact(slugs)
}

// insertGrant writes the grant and its members, for the person of grant.Handle.
// It takes the person's row and the system actor's in handle order, as every
// write that takes two of them does (audit.UpsertActorAndBehalf).
func (g Grants) insertGrant(ctx context.Context, tx *sql.Tx, grant Grant, members []string) error {
	d := g.Store.Dialect()
	if systemActor < grant.Handle {
		if _, err := g.systemRow(ctx, tx, grant.CreatedAt); err != nil {
			return err
		}
	}
	person, err := audit.EnsurePerson(ctx, tx, d, grant.Handle, grant.CreatedAt)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, d.Rebind(d.Insert("grants", []string{"id", "actor_id", "role", "scope", "created_at", "created_by"})),
		grant.ID, person, grant.Role, grant.Scope, store.EncodeTime(grant.CreatedAt), grant.CreatedBy)
	if err != nil {
		return fmt.Errorf("grant %s: %w", grant.Handle, err)
	}
	return g.insertMembers(ctx, tx, grant, members)
}

// insertMembers writes the initiative ids or the tags of the grant's scope.
func (g Grants) insertMembers(ctx context.Context, tx *sql.Tx, grant Grant, members []string) error {
	d := g.Store.Dialect()
	for _, m := range members {
		if _, err := tx.ExecContext(ctx, d.Rebind(d.Insert("grant_members", []string{"grant_id", "member"})), grant.ID, m); err != nil {
			return fmt.Errorf("grant %s: %w", grant.Handle, err)
		}
	}
	return nil
}

func (g Grants) systemRow(ctx context.Context, tx *sql.Tx, now time.Time) (string, error) {
	return audit.UpsertActor(ctx, tx, g.Store.Dialect(), audit.Actor{Handle: systemActor}, now)
}

// record appends one event about grant, made by the system actor.
func (g Grants) record(ctx context.Context, tx *sql.Tx, principal, typ, summary string, grant Grant) error {
	now := g.now()
	actor, err := g.systemRow(ctx, tx, now)
	if err != nil {
		return err
	}
	data := map[string]any{"handle": grant.Handle, "role": grant.Role, "scope": grant.Scope}
	if len(grant.Initiatives) > 0 {
		data["initiatives"] = grant.Initiatives
	}
	if len(grant.Tags) > 0 {
		data["tags"] = grant.Tags
	}
	return audit.AppendAs(ctx, tx, g.Store.Dialect(), actor, now,
		audit.Event{Principal: principal, Type: typ, RefID: grant.ID, Summary: summary, Data: data})
}

// List is the grants of the person handle names, or of everyone when it is
// empty: by handle, then in the order they were made.
func (g Grants) List(ctx context.Context, handle string) ([]Grant, error) {
	if handle == "" {
		return g.load(ctx, g.Store.Reader(), "")
	}
	return g.load(ctx, g.Store.Reader(), "a.handle = ?", handle)
}

// querier is the part of *sql.DB and *sql.Tx that reads rows.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// load reads the grants the condition selects, with their members.
func (g Grants) load(ctx context.Context, q querier, where string, args ...any) ([]Grant, error) {
	if where != "" {
		where = " WHERE " + where
	}
	var out []Grant
	err := g.each(ctx, q, `SELECT g.id, a.handle, g.role, g.scope, g.created_at, g.created_by FROM grants g JOIN actors a ON a.id = g.actor_id`+
		where+` ORDER BY a.handle, g.created_at, g.id`, args, func(rows *sql.Rows) error {
		var grant Grant
		var at int64
		if err := rows.Scan(&grant.ID, &grant.Handle, &grant.Role, &grant.Scope, &at, &grant.CreatedBy); err != nil {
			return err
		}
		grant.CreatedAt = store.DecodeTime(at)
		out = append(out, grant)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, g.loadMembers(ctx, q, out, where, args)
}

// loadMembers fills in the initiatives and tags of grants, which the condition
// where selected.
func (g Grants) loadMembers(ctx context.Context, q querier, grants []Grant, where string, args []any) error {
	members := map[string][]string{}
	err := g.each(ctx, q, `SELECT m.grant_id, COALESCE(i.slug, m.member) FROM grant_members m
		JOIN grants g ON g.id = m.grant_id JOIN actors a ON a.id = g.actor_id
		LEFT JOIN initiatives i ON g.scope = 'initiatives' AND i.id = m.member`+where+` ORDER BY 1, 2`, args, func(rows *sql.Rows) error {
		var id, member string
		if err := rows.Scan(&id, &member); err != nil {
			return err
		}
		members[id] = append(members[id], member)
		return nil
	})
	for i := range grants {
		switch grants[i].Scope {
		case ScopeInitiatives:
			grants[i].Initiatives = members[grants[i].ID]
		case ScopeTags:
			grants[i].Tags = members[grants[i].ID]
		}
	}
	return err
}

// each runs query and calls row for every row of the answer.
func (g Grants) each(ctx context.Context, q querier, query string, args []any, row func(*sql.Rows) error) error {
	rows, err := q.QueryContext(ctx, g.Store.Dialect().Rebind(query), args...)
	if err != nil {
		return fmt.Errorf("read grants: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := row(rows); err != nil {
			return fmt.Errorf("read grants: %w", err)
		}
	}
	return rows.Err()
}

// admins is the ids of the `admin` grants, locked until tx ends, so two removals
// that run at once cannot each leave the other's grant as the last one.
func (g Grants) admins(ctx context.Context, tx *sql.Tx) ([]string, error) {
	var ids []string
	err := g.each(ctx, tx, `SELECT g.id FROM grants g WHERE g.role = 'admin' ORDER BY g.id`+g.Store.Dialect().LockRow("g"), nil,
		func(rows *sql.Rows) error {
			var id string
			err := rows.Scan(&id)
			ids = append(ids, id)
			return err
		})
	return ids, err
}

// Remove takes away the grant with the id and appends grant_removed under
// principal, in one transaction. The last `admin` grant stays.
func (g Grants) Remove(ctx context.Context, principal, id string) (Grant, error) {
	gone, err := g.take(ctx, principal, "g.id = ?", id)
	if err != nil {
		return Grant{}, err
	}
	if len(gone) == 0 {
		return Grant{}, refuse(ErrGrantUnknown, "grant %q not found", id)
	}
	return gone[0], nil
}

// Revoke takes away every grant of the person handle names, with one
// grant_removed each, in one transaction, and returns them; a person without a
// grant loses none. It is refused whole while they hold the only `admin` grants.
func (g Grants) Revoke(ctx context.Context, principal, handle string) ([]Grant, error) {
	var n int
	err := g.Store.Reader().QueryRowContext(ctx, g.Store.Dialect().Rebind(
		`SELECT COUNT(*) FROM actors WHERE handle = ? AND kind = 'operator'`), handle).Scan(&n)
	if err != nil {
		return nil, fmt.Errorf("person %s: %w", handle, err)
	}
	if n == 0 {
		return nil, refuse(ErrGrantUnknown, "person %q not found", handle)
	}
	return g.take(ctx, principal, "a.handle = ?", handle)
}

// take removes the grants the condition selects and records each.
func (g Grants) take(ctx context.Context, principal, where string, arg any) ([]Grant, error) {
	var gone []Grant
	err := g.inTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		admins, err := g.admins(ctx, tx)
		if err != nil {
			return err
		}
		found, err := g.load(ctx, tx, where, arg)
		if err != nil {
			return err
		}
		if lastAdmin(admins, found) {
			return refuse(ErrLastAdmin, "the last admin grant stays")
		}
		gone, err = g.deleteGrants(ctx, tx, principal, found)
		return err
	})
	return gone, err
}

// lastAdmin reports whether taking found away would take every one of the
// `admin` grants, of which there is at least one.
func lastAdmin(admins []string, found []Grant) bool {
	left := slices.DeleteFunc(slices.Clone(admins), func(id string) bool {
		return slices.ContainsFunc(found, func(g Grant) bool { return g.ID == id })
	})
	return len(admins) > 0 && len(left) == 0
}

// deleteGrants deletes the grants and appends one event for each that was still
// there to delete.
func (g Grants) deleteGrants(ctx context.Context, tx *sql.Tx, principal string, grants []Grant) ([]Grant, error) {
	var gone []Grant
	for _, grant := range grants {
		res, err := tx.ExecContext(ctx, g.Store.Dialect().Rebind(`DELETE FROM grants WHERE id = ?`), grant.ID)
		if err != nil {
			return nil, fmt.Errorf("remove grant %s: %w", grant.ID, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, fmt.Errorf("remove grant %s: %w", grant.ID, err)
		}
		if n == 0 {
			continue
		}
		summary := "grant " + grant.Role + " " + grant.Scope + " removed from " + grant.Handle
		if err := g.record(ctx, tx, principal, EventGrantRemoved, summary, grant); err != nil {
			return nil, err
		}
		gone = append(gone, grant)
	}
	return gone, nil
}
