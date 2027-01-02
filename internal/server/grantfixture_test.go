package server

import (
	"context"
	"testing"

	"github.com/n-orlov/village-hall/internal/auth"
	"github.com/n-orlov/village-hall/internal/store"
)

// rigOwner is the person who owns the keys a rig authenticates with.
const rigOwner = "rig-owner"

// notTheRigs is the condition on `actors` that leaves out the row rigKey made
// while it is as rigKey left it: no request made that one.
const notTheRigs = `NOT (handle = '` + rigOwner + `' AND kind = 'operator' AND first_seen_at = 1 AND last_seen_at = 1)`

// rigKey makes the key called name that a rig authenticates with, owned by the
// admin rigOwner, as a delegate with role: `operator` for a test that is not
// about access, `admin` where the test manages keys through the key.
func rigKey(t *testing.T, st *store.Store, name, role string) string {
	t.Helper()
	q := `INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES (?, ?, 'operator', 1, 1) ON CONFLICT (handle) DO NOTHING`
	if _, err := st.Writer().ExecContext(context.Background(), st.Dialect().Rebind(q), "ACT-"+rigOwner, rigOwner); err != nil {
		t.Fatal(err)
	}
	grantAdmin(t, st, rigOwner)
	token, _, err := (&auth.Keys{Store: st}).CreateOwned(context.Background(), name, "admin-cli", rigOwner, 0,
		auth.KeyAsk{Role: &role, Delegate: true})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// managingKeys gives the key "caller" the role `admin` and computes access, for
// a test that manages keys through it.
func (s *keyServer) managingKeys() *keyServer {
	s.t.Helper()
	s.execKeys(`UPDATE api_keys SET role = 'admin' WHERE name = 'caller'`)
	return s.accessed()
}

// ownerless leaves the key "caller" as `vh admin keys create` leaves one while
// there is no admin: no owner and the default grant. For a test about that.
func (s *keyServer) ownerless() *keyServer {
	s.t.Helper()
	s.execKeys(`UPDATE api_keys SET owner = NULL, role = 'agent', delegate = FALSE WHERE name = 'caller'`)
	return s
}

func (s *keyServer) execKeys(query string) {
	s.t.Helper()
	if _, err := s.st.Writer().ExecContext(context.Background(), query); err != nil {
		s.t.Fatal(err)
	}
}

// grantAdmin gives the person handle the grant `admin` with scope `all`, which a
// session needs to make a key. A missing actor row is made an agent's and one
// that exists keeps its kind, so the write under test still sets it.
func grantAdmin(t *testing.T, st *store.Store, handle string) {
	t.Helper()
	d := st.Dialect()
	for _, q := range []string{
		`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES (?, ?, 'agent', 1, 1) ON CONFLICT (handle) DO NOTHING`,
		`INSERT INTO grants (id, actor_id, role, scope, created_at, created_by)
			SELECT ?, id, 'admin', 'all', 1, 'test' FROM actors WHERE handle = ? ON CONFLICT (id) DO NOTHING`,
	} {
		if _, err := st.Writer().ExecContext(context.Background(), d.Rebind(q), "G-"+handle, handle); err != nil {
			t.Fatal(err)
		}
	}
}
