package access

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/n-orlov/village-hall/internal/store"
)

// Loader computes the access of a subject from the grants one store holds. It
// keeps nothing between calls, so a grant changed counts from the next one.
type Loader struct {
	Store *store.Store
}

// Person is the access of the person whose handle is handle.
func (l Loader) Person(ctx context.Context, handle string) (Access, error) {
	handle = strings.TrimSpace(handle)
	grants, err := l.grants(ctx, `a.handle = ?`, handle)
	if err != nil {
		return Access{}, fmt.Errorf("access of %s: %w", handle, err)
	}
	return l.compute(ctx, handle, grants, nil)
}

// Key is the access of the key called name. A key that does not exist, or has
// no owner, has none.
func (l Loader) Key(ctx context.Context, name string) (Access, error) {
	key, owner, err := l.key(ctx, name)
	if err != nil {
		return Access{}, fmt.Errorf("access of key %s: %w", name, err)
	}
	if owner.id == "" {
		return Access{}, nil
	}
	grants, err := l.grants(ctx, `a.id = ?`, owner.id)
	if err != nil {
		return Access{}, fmt.Errorf("access of key %s: %w", name, err)
	}
	return l.compute(ctx, owner.handle, grants, &key)
}

// compute reads the initiatives, when a scope looks at them, and computes.
func (l Loader) compute(ctx context.Context, person string, grants []Grant, key *Key) (Access, error) {
	var initiatives []Initiative
	if scoped(grants, key) {
		var err error
		if initiatives, err = l.initiatives(ctx); err != nil {
			return Access{}, fmt.Errorf("access of %s: %w", person, err)
		}
	}
	return Compute(person, grants, key, initiatives), nil
}

// scoped reports whether any scope of the subject names initiatives or tags.
func scoped(grants []Grant, key *Key) bool {
	return key != nil && key.Scope != ScopeFollow ||
		slices.ContainsFunc(grants, func(g Grant) bool { return g.Scope != ScopeAll })
}

// each runs query, whose ? are args, and hands every row's scan to row.
func (l Loader) each(ctx context.Context, row func(scan func(...any) error) error, query string, args ...any) error {
	rows, err := l.Store.ReaderFor(ctx).QueryContext(ctx, l.Store.Dialect().Rebind(query), args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := row(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}

// grants are the grants of the person row `a` that where picks.
func (l Loader) grants(ctx context.Context, where string, arg any) ([]Grant, error) {
	byID := map[string]*Grant{}
	err := l.each(ctx, func(scan func(...any) error) error {
		var id, role, scope string
		var member sql.NullString
		if err := scan(&id, &role, &scope, &member); err != nil {
			return err
		}
		g := byID[id]
		if g == nil {
			g = &Grant{Role: ParseRole(role), Scope: scope}
			byID[id] = g
		}
		if member.Valid {
			g.Members = append(g.Members, member.String)
		}
		return nil
	}, `SELECT g.id, g.role, g.scope, m.member FROM grants g JOIN actors a ON a.id = g.actor_id
		LEFT JOIN grant_members m ON m.grant_id = g.id WHERE `+where, arg)
	if err != nil {
		return nil, fmt.Errorf("read grants: %w", err)
	}
	var out []Grant
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		out = append(out, *byID[id])
	}
	return out, nil
}

// person is the row of a key's owner; empty for a key without one.
type person struct{ id, handle string }

// key is what the key called name carries, and its owner.
func (l Loader) key(ctx context.Context, name string) (Key, person, error) {
	var k Key
	var owner person
	err := l.each(ctx, func(scan func(...any) error) error {
		var role string
		var member sql.NullString
		if err := scan(&role, &k.Scope, &k.Delegate, &k.Prefix, &owner.id, &owner.handle, &member); err != nil {
			return err
		}
		k.Role = ParseRole(role)
		if member.Valid {
			k.Members = append(k.Members, member.String)
		}
		return nil
	}, `SELECT k.role, k.scope, k.delegate, k.handle_prefix, COALESCE(o.id, ''), COALESCE(o.handle, ''), m.member
		FROM api_keys k LEFT JOIN actors o ON o.id = k.owner LEFT JOIN api_key_members m ON m.key_id = k.id
		WHERE k.name = ?`, name)
	if err != nil {
		return Key{}, person{}, fmt.Errorf("read key: %w", err)
	}
	return k, owner, nil
}

// initiatives is every initiative with its tags.
func (l Loader) initiatives(ctx context.Context) ([]Initiative, error) {
	tags := map[string][]string{}
	err := l.each(ctx, func(scan func(...any) error) error {
		var id string
		var tag sql.NullString
		if err := scan(&id, &tag); err != nil {
			return err
		}
		tags[id] = append(tags[id], tag.String)
		return nil
	}, `SELECT i.id, t.tag FROM initiatives i LEFT JOIN initiative_tags t ON t.initiative_id = i.id`)
	if err != nil {
		return nil, fmt.Errorf("read initiatives: %w", err)
	}
	var out []Initiative
	for id, t := range tags {
		out = append(out, Initiative{ID: id, Tags: t})
	}
	return out, nil
}
