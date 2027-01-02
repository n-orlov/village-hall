package auth

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

const (
	grantRows  = `SELECT a.handle || ' ' || a.kind || ' ' || g.role || ' ' || g.scope FROM grants g JOIN actors a ON a.id = g.actor_id ORDER BY a.handle, g.role, g.scope`
	memberRows = `SELECT m.member FROM grant_members m ORDER BY m.member`
	grantLog   = `SELECT e.type || ' ' || a.handle || ' ' || a.kind || ' ' || e.principal || ' ' || COALESCE(e.origin, '-') || ' ' || e.summary || ' ' || e.data
		FROM events e JOIN actors a ON a.id = e.actor_id ORDER BY e.n`
	lastSeen = `SELECT handle || ' ' || CAST(last_seen_at AS TEXT) FROM actors WHERE handle <> 'system:admin-cli' ORDER BY handle`
)

func add(t *testing.T, s Grants, n NewGrant) Grant {
	t.Helper()
	g, err := s.Add(context.Background(), "admin-cli", n)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// refused requires err to be of kind, to say says, and the database to hold the
// one grant of boss and its one event still.
func refused(t *testing.T, s Grants, err error, kind error, says string) {
	t.Helper()
	if !errors.Is(err, kind) || !strings.Contains(err.Error(), says) {
		t.Errorf("error = %v, want one of kind %v saying %q", err, kind, says)
	}
	expect(t, s, grantRows, "boss operator admin all")
	expect(t, s, `SELECT handle FROM actors ORDER BY handle`, "boss", "system:admin-cli")
	if got := textRows(t, s, grantLog); len(got) != 1 {
		t.Errorf("events = %q, want one", got)
	}
}

func TestAddGrant(t *testing.T) {
	s := newGrants(t)
	execSQL(t, s, `INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ('AG', 'zed', 'agent', 1, 1)`)
	execSQL(t, s, `INSERT INTO initiatives (id, slug, title, created_by, created_at) VALUES ('I1', 'trip', 'trip', 'AG', 1), ('I2', 'house', 'house', 'AG', 1)`)

	got := add(t, s, NewGrant{Handle: " zed ", Role: RoleOperator, Initiatives: []string{"trip", "House", "trip"}})
	want := Grant{ID: got.ID, Handle: "zed", Role: RoleOperator, Scope: ScopeInitiatives,
		Initiatives: []string{"house", "trip"}, CreatedAt: t0, CreatedBy: "admin-cli"}
	if !reflect.DeepEqual(got, want) || got.ID == "" {
		t.Errorf("Add = %+v, want %+v", got, want)
	}
	add(t, s, NewGrant{Handle: "bob", Role: RoleViewer, Tags: []string{"Work", "ops", "work"}})

	expect(t, s, grantRows, "bob operator viewer tags", "zed operator operator initiatives")
	expect(t, s, memberRows, "I1", "I2", "ops", "work")
	expect(t, s, lastSeen, "bob 1793880000000", "zed 1")
	expect(t, s, grantLog,
		`grant_added system:admin-cli agent admin-cli - grant operator initiatives to zed {"handle":"zed","initiatives":["house","trip"],"role":"operator","scope":"initiatives"}`,
		`grant_added system:admin-cli agent admin-cli - grant viewer tags to bob {"handle":"bob","role":"viewer","scope":"tags","tags":["ops","work"]}`)
}

func TestAddGrantRefused(t *testing.T) {
	s := newGrants(t)
	add(t, s, NewGrant{Handle: "boss", Role: RoleAdmin, All: true})
	for says, n := range map[string]NewGrant{
		`role "root" is not`:            {Handle: "bob", Role: "root", All: true},
		"needs a scope":                 {Handle: "bob", Role: RoleAgent},
		"not all and initiatives":       {Handle: "bob", Role: RoleAgent, All: true, Initiatives: []string{"x"}},
		"not initiatives and tags":      {Handle: "bob", Role: RoleAgent, Initiatives: []string{"x"}, Tags: []string{"x"}},
		"admin grant takes --all":       {Handle: "bob", Role: RoleAdmin, Tags: []string{"x"}},
		"a handle is not empty":         {Handle: " ", Role: RoleAgent, All: true},
		`does not start with "system:"`: {Handle: "system:x", Role: RoleAgent, All: true},
		"must match":                    {Handle: "bob", Role: RoleAgent, Tags: []string{"ok", "no!"}},
	} {
		_, err := s.Add(context.Background(), "admin-cli", n)
		refused(t, s, err, ErrGrantInvalid, says)
	}
	_, err := s.Add(context.Background(), "admin-cli", NewGrant{Handle: "bob", Role: RoleAgent, Initiatives: []string{"nowhere"}})
	refused(t, s, err, ErrGrantInitiative, `initiative "nowhere" not found`)
}

func TestListGrants(t *testing.T) {
	s := newGrants(t)
	if got, err := s.List(context.Background(), ""); err != nil || len(got) != 0 {
		t.Fatalf("List of none = %+v, %v", got, err)
	}
	boss := add(t, s, NewGrant{Handle: "boss", Role: RoleAdmin, All: true})
	bob := add(t, s, NewGrant{Handle: "bob", Role: RoleAgent, Tags: []string{"b", "a"}})
	all, err := s.List(context.Background(), "")
	if err != nil || !reflect.DeepEqual(all, []Grant{bob, boss}) {
		t.Errorf("List = %+v, %v, want %+v", all, err, []Grant{bob, boss})
	}
	one, err := s.List(context.Background(), "boss")
	if err != nil || !reflect.DeepEqual(one, []Grant{boss}) {
		t.Errorf("List of boss = %+v, %v, want %+v", one, err, boss)
	}
}

func TestRemoveAndRevokeGrants(t *testing.T) {
	ctx := context.Background()
	s := newGrants(t)
	boss := add(t, s, NewGrant{Handle: "boss", Role: RoleAdmin, All: true})

	_, err := s.Remove(ctx, "admin-cli", boss.ID)
	refused(t, s, err, ErrLastAdmin, "the last admin grant stays")
	_, err = s.Revoke(ctx, "admin-cli", "boss")
	refused(t, s, err, ErrLastAdmin, "the last admin grant stays")
	_, err = s.Remove(ctx, "admin-cli", "none")
	refused(t, s, err, ErrGrantUnknown, `grant "none" not found`)
	_, err = s.Revoke(ctx, "admin-cli", "nobody")
	refused(t, s, err, ErrGrantUnknown, `person "nobody" not found`)
	_, err = s.Revoke(ctx, "admin-cli", "system:admin-cli")
	refused(t, s, err, ErrGrantUnknown, "not found")

	tagged := add(t, s, NewGrant{Handle: "bob", Role: RoleAgent, Tags: []string{"a"}})
	second := add(t, s, NewGrant{Handle: "bob", Role: RoleAdmin, All: true})
	// With two admins either one may go, and then the other is the last.
	gone, err := s.Remove(ctx, "admin-cli", boss.ID)
	if err != nil || !reflect.DeepEqual(gone, boss) {
		t.Fatalf("Remove = %+v, %v", gone, err)
	}
	if _, err := s.Remove(ctx, "admin-cli", second.ID); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("Remove of the other admin = %v", err)
	}
	if got, err := s.Revoke(ctx, "admin-cli", "boss"); err != nil || len(got) != 0 {
		t.Errorf("Revoke of a person without grants = %+v, %v", got, err)
	}
	add(t, s, NewGrant{Handle: "boss", Role: RoleAdmin, All: true})
	revoked, err := s.Revoke(ctx, "admin-cli", "bob")
	if err != nil || !reflect.DeepEqual(revoked, []Grant{tagged, second}) {
		t.Errorf("Revoke = %+v, %v, want %+v", revoked, err, []Grant{tagged, second})
	}
	expect(t, s, grantRows, "boss operator admin all")
	expect(t, s, memberRows)
	expect(t, s, `SELECT type || ' ' || summary FROM events ORDER BY n`,
		"grant_added grant admin all to boss",
		"grant_added grant agent tags to bob",
		"grant_added grant admin all to bob",
		"grant_removed grant admin all removed from boss",
		"grant_added grant admin all to boss",
		"grant_removed grant agent tags removed from bob",
		"grant_removed grant admin all removed from bob")
}

// With no admin grant at all, which only a database before its first start can
// hold, another grant can still be taken away.
func TestRemoveWithoutAnyAdmin(t *testing.T) {
	s := newGrants(t)
	g := add(t, s, NewGrant{Handle: "bob", Role: RoleAgent, All: true})
	if _, err := s.Remove(context.Background(), "admin-cli", g.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, s, grantRows)
}
