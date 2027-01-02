package cli

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/n-orlov/village-hall/internal/store"
)

func accessStore(t *testing.T, url string) *store.Store {
	t.Helper()
	st, err := store.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// grantsInOrder is `handle role scope` of every grant, earliest first.
func grantsInOrder(t *testing.T, st *store.Store) []string {
	t.Helper()
	rows, err := st.Reader().QueryContext(context.Background(),
		`SELECT a.handle || ' ' || g.role || ' ' || g.scope FROM grants g JOIN actors a ON a.id = g.actor_id ORDER BY g.created_at, g.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

// TestBootstrapAccessGrantsTheConfiguredPeopleAndOwnsTheLooseKeys starts a
// migrated store: VH_OPERATOR_HANDLE's person is granted first, the mapped
// people after them in handle order, and an ownerless key goes to that first one.
func TestBootstrapAccessGrantsTheConfiguredPeopleAndOwnsTheLooseKeys(t *testing.T) {
	ctx := context.Background()
	url := sqliteURL(t)
	st := accessStore(t, url)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Writer().ExecContext(ctx,
		`INSERT INTO api_keys (id, name, key_hash, display_prefix, created_at, created_by) VALUES ('K1', 'loose', 'h1', 'p', 1, 'admin-cli')`); err != nil {
		t.Fatal(err)
	}
	env := envWith(map[string]string{"VH_OPERATOR_HANDLE": "zed", "VH_OIDC_OPERATORS": "b@example.com=bob,a@example.com=amy,z@example.com=zed"})
	for range 2 {
		if err := bootstrapAccess(ctx, st, env); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := grantsInOrder(t, st), []string{"zed admin all", "amy admin all", "bob admin all"}; !slices.Equal(got, want) {
		t.Errorf("grants = %q, want %q", got, want)
	}
	if got := keyOwner(t, url, "loose"); got != "zed" {
		t.Errorf("owner of the loose key = %q, want zed", got)
	}
}

func TestBootstrapAccessDefaultsToTheBuiltInOperator(t *testing.T) {
	ctx := context.Background()
	st := accessStore(t, sqliteURL(t))
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := bootstrapAccess(ctx, st, envWith(nil)); err != nil {
		t.Fatal(err)
	}
	if got, want := grantsInOrder(t, st), []string{DefaultOperatorHandle + " admin all"}; !slices.Equal(got, want) {
		t.Errorf("grants = %q, want %q", got, want)
	}
}

// TestBootstrapAccessWaitsRefusesAndReports covers a database that is not
// migrated (nothing to do yet), a malformed mapping and a write that fails.
func TestBootstrapAccessWaitsRefusesAndReports(t *testing.T) {
	ctx := context.Background()
	st := accessStore(t, sqliteURL(t))
	if err := bootstrapAccess(ctx, st, envWith(nil)); err != nil {
		t.Fatalf("on an unmigrated database: %v", err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	err := bootstrapAccess(ctx, st, envWith(map[string]string{"VH_OIDC_OPERATORS": "nobody"}))
	if err == nil || !strings.Contains(err.Error(), "VH_OIDC_OPERATORS") {
		t.Fatalf("a malformed mapping = %v", err)
	}
	if got := grantsInOrder(t, st); len(got) != 0 {
		t.Errorf("a refused start granted %q", got)
	}
	if _, err := st.Writer().ExecContext(ctx, `ALTER TABLE events RENAME TO gone`); err != nil {
		t.Fatal(err)
	}
	if err := bootstrapAccess(ctx, st, envWith(nil)); err == nil {
		t.Error("a first start that could not write its event succeeded")
	}
}
