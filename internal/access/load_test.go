package access_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/n-orlov/village-hall/internal/access"
	"github.com/n-orlov/village-hall/internal/auth"
	"github.com/n-orlov/village-hall/internal/store"
)

type hallDB struct {
	t      *testing.T
	st     *store.Store
	grants auth.Grants
}

// newHall is a database holding the initiatives of hall, with the ids A, B and
// C.
func newHall(t *testing.T) hallDB {
	t.Helper()
	st, err := store.Open("sqlite://" + filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := hallDB{t: t, st: st, grants: auth.Grants{Store: st}}
	h.exec(`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ('AG', 'bot', 'agent', 1, 1)`)
	h.exec(`INSERT INTO initiatives (id, slug, title, created_by, created_at) VALUES ('A', 'a', 'a', 'AG', 1), ('B', 'b', 'b', 'AG', 1), ('C', 'c', 'c', 'AG', 1)`)
	h.exec(`INSERT INTO initiative_tags (initiative_id, tag) VALUES ('A', 'red'), ('B', 'blue'), ('B', 'green')`)
	return h
}

func (h hallDB) exec(query string) {
	h.t.Helper()
	if _, err := h.st.Writer().Exec(query); err != nil {
		h.t.Fatal(err)
	}
}

func (h hallDB) grant(handle, role string, all bool, initiatives, tags []string) string {
	h.t.Helper()
	g, err := h.grants.Add(context.Background(), "admin-cli", auth.NewGrant{Handle: handle, Role: role, All: all, Initiatives: initiatives, Tags: tags})
	if err != nil {
		h.t.Fatal(err)
	}
	return g.ID
}

func (h hallDB) remove(id string) {
	h.t.Helper()
	if _, err := h.grants.Remove(context.Background(), "admin-cli", id); err != nil {
		h.t.Fatal(err)
	}
}

// key makes a key of owner with the role given and the scope `follow`.
func (h hallDB) key(name, owner, role string) {
	h.t.Helper()
	if _, _, err := (&auth.Keys{Store: h.st}).CreateOwned(context.Background(), name, "admin-cli", owner, 0, auth.KeyAsk{}); err != nil {
		h.t.Fatal(err)
	}
	h.exec(`UPDATE api_keys SET role = '` + role + `' WHERE name = '` + name + `'`)
}

func (h hallDB) person(handle string) access.Access {
	h.t.Helper()
	a, err := access.Loader{Store: h.st}.Person(context.Background(), handle)
	if err != nil {
		h.t.Fatal(err)
	}
	return a
}

func (h hallDB) keyed(name string) access.Access {
	h.t.Helper()
	a, err := access.Loader{Store: h.st}.Key(context.Background(), name)
	if err != nil {
		h.t.Fatal(err)
	}
	return a
}

func (h hallDB) want(what string, a access.Access, roles string) {
	h.t.Helper()
	if got := rolesOf(a); got != roles {
		h.t.Errorf("%s: roles = %s, want %s", what, got, roles)
	}
}

func TestTheLoaderReadsTheGrantsOfAPerson(t *testing.T) {
	h := newHall(t)
	h.grant("boss", "admin", true, nil, nil)
	h.want("no grant", h.person("pat"), "----")
	h.grant("pat", "viewer", false, []string{"a", "c"}, nil)
	h.grant("pat", "operator", false, nil, []string{"green", "nowhere"})
	h.want("a list and tags", h.person(" pat "), "-vov")
	h.exec(`INSERT INTO initiative_tags (initiative_id, tag) VALUES ('C', 'green')`)
	h.want("a tag added later", h.person("pat"), "-voo")
	wide := h.grant("pat", "agent", true, nil, nil)
	h.want("and all", h.person("pat"), "aaoo")
	h.remove(wide)
	h.want("all removed", h.person("pat"), "-voo")
	h.want("the admin", h.person("boss"), "mmmm")
	if got := h.person("pat").Person(); got != "pat" {
		t.Errorf("person = %q", got)
	}
}

func TestTheLoaderReadsAKeyAndItsOwner(t *testing.T) {
	h := newHall(t)
	h.grant("boss", "admin", true, nil, nil)
	first := h.grant("pat", "operator", true, nil, nil)
	h.key("work", "pat", "operator")
	h.want("follow", h.keyed("work"), "oooo")
	if a := h.keyed("work"); a.Delegate() || a.Prefix() != "" || a.Person() != "pat" {
		t.Errorf("a plain key: delegate %v, prefix %q, person %q", a.Delegate(), a.Prefix(), a.Person())
	}

	h.key("team", "pat", "agent")
	h.exec(`UPDATE api_keys SET scope = 'initiatives', delegate = TRUE, handle_prefix = 'team-' WHERE name = 'team'`)
	h.exec(`INSERT INTO api_key_members (key_id, member) SELECT id, 'A' FROM api_keys WHERE name = 'team'`)
	h.exec(`INSERT INTO api_key_members (key_id, member) SELECT id, 'C' FROM api_keys WHERE name = 'team'`)
	h.want("narrowed to a list", h.keyed("team"), "-a-a")
	if a := h.keyed("team"); !a.Delegate() || a.Prefix() != "team-" {
		t.Errorf("team: delegate %v, prefix %q", a.Delegate(), a.Prefix())
	}
	h.exec(`UPDATE api_keys SET scope = 'tags' WHERE name = 'team'`)
	h.exec(`UPDATE api_key_members SET member = 'blue' WHERE member = 'A'`)
	h.want("narrowed to tags", h.keyed("team"), "--a-")

	// The owner is demoted after the keys were made.
	h.grant("pat", "viewer", false, []string{"b"}, nil)
	h.remove(first)
	h.want("follow, owner demoted", h.keyed("work"), "--v-")
	h.want("narrowed, owner demoted", h.keyed("team"), "--v-")

	h.exec(`UPDATE api_keys SET owner = NULL WHERE name = 'work'`)
	h.want("no owner", h.keyed("work"), "----")
	h.want("no such key", h.keyed("nobody"), "----")
}

func TestTheLoaderSaysWhatItCouldNotRead(t *testing.T) {
	// Each table the loader reads, and a subject that has it read that table.
	for _, table := range []string{"grant_members", "api_key_members", "initiative_tags"} {
		h := newHall(t)
		h.grant("boss", "admin", true, nil, nil)
		h.grant("pat", "viewer", false, []string{"a"}, nil)
		h.key("work", "pat", "agent")
		h.exec(`ALTER TABLE ` + table + ` RENAME TO gone`)
		l := access.Loader{Store: h.st}
		if _, err := l.Key(context.Background(), "work"); err == nil {
			t.Errorf("without %s: Key gave no error", table)
		}
		if _, err := l.Person(context.Background(), "pat"); err == nil && table != "api_key_members" {
			t.Errorf("without %s: Person gave no error", table)
		}
	}
}
