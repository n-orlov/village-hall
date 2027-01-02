package server

import (
	"context"
	"testing"

	"github.com/n-orlov/village-hall/internal/store"
)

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
