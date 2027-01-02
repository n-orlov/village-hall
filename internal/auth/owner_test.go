package auth

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/store"
)

func seedActors(t *testing.T, k Keys, rows ...[2]string) {
	t.Helper()
	for _, r := range rows {
		if _, err := k.Store.Writer().Exec(`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES (?, ?, ?, 1, 1)`, "ID-"+r[0], r[0], r[1]); err != nil {
			t.Fatal(err)
		}
	}
}

func originOfEvent(t *testing.T, k Keys, typ string) string {
	t.Helper()
	var got sql.NullString
	err := k.Store.Reader().QueryRow(`SELECT o.handle FROM events e LEFT JOIN actors o ON o.id = e.origin WHERE e.type = ?`, typ).Scan(&got)
	if err != nil {
		t.Fatal(err)
	}
	return got.String
}

// grantAdmin gives the person handle the grant `admin` with scope `all`, which
// an owner needs for a key, making their row (first seen at t0) when there is
// none.
func grantAdmin(t *testing.T, k Keys, handle string) {
	t.Helper()
	d := k.Store.Dialect()
	at := store.EncodeTime(t0)
	if _, err := k.Store.Writer().Exec(d.Rebind(`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at)
		VALUES (?, ?, 'operator', ?, ?) ON CONFLICT (handle) DO NOTHING`), "P-"+handle, handle, at, at); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Store.Writer().Exec(d.Rebind(`INSERT INTO grants (id, actor_id, role, scope, created_at, created_by)
		SELECT ?, id, 'admin', 'all', ?, 'test' FROM actors WHERE handle = ?`), "G-"+handle, at, handle); err != nil {
		t.Fatal(err)
	}
}

func TestCreateOwnedNeedsAnExistingOperatorAndWritesNothingOtherwise(t *testing.T) {
	k := newKeys(t, t0)
	ctx := context.Background()
	seedActors(t, k, [2]string{"alice-op", "operator"}, [2]string{"claude", "agent"})
	grantAdmin(t, k, "alice-op")
	for _, owner := range []string{"nobody", "claude"} {
		if _, _, err := k.CreateOwned(ctx, "laptop", "admin-cli", owner, 0, KeyAsk{}); !errors.Is(err, ErrOwnerNotOperator) {
			t.Fatalf("owner %q = %v, want ErrOwnerNotOperator", owner, err)
		}
	}
	if keys, err := k.List(ctx); err != nil || len(keys) != 0 {
		t.Fatalf("a refused create left keys %v (%v)", keys, err)
	}
	if _, _, err := k.CreateOwned(ctx, "bad name", "admin-cli", "alice-op", 0, KeyAsk{}); !errors.Is(err, ErrInvalidName) {
		t.Errorf("bad name = %v", err)
	}
	_, row, err := k.CreateOwned(ctx, "laptop", "admin-cli", "alice-op", 0, KeyAsk{})
	if err != nil || row.Owner != "alice-op" {
		t.Fatalf("CreateOwned = %+v, %v", row, err)
	}
	if _, _, err := k.CreateOwned(ctx, "laptop", "admin-cli", "alice-op", 0, KeyAsk{}); !errors.Is(err, ErrKeyExists) {
		t.Errorf("duplicate = %v, want ErrKeyExists", err)
	}
	if got, err := k.Get(ctx, "laptop"); err != nil || got.Owner != "alice-op" {
		t.Errorf("Get = %+v, %v, want owner alice-op", got, err)
	}
}

func TestCreateWithoutAnOwnerLeavesItNull(t *testing.T) {
	k := newKeys(t, t0)
	ctx := context.Background()
	if _, _, err := k.Create(ctx, "plain", "admin-cli", 0); err != nil {
		t.Fatal(err)
	}
	if got, err := k.Get(ctx, "plain"); err != nil || got.Owner != "" {
		t.Errorf("Get = %+v, %v, want no owner", got, err)
	}
}

func TestCreateAsOwnsTheKeyByTheOperatorBehindTheRequest(t *testing.T) {
	k := newKeys(t, t0)
	bg := context.Background()
	grantAdmin(t, k, "alice-op")
	session := Identity{Principal: "oidc:a@example.com", Actor: "alice-op", Operator: true}
	_, row, err := k.CreateAs(bg, session, "by-session", 0, KeyAsk{})
	if err != nil || row.Owner != "alice-op" {
		t.Fatalf("session create = %+v, %v, want owner alice-op", row, err)
	}
	// The bare context carries no origin and the actor row is an operator, so
	// the event's origin is that operator itself.
	if got := originOfEvent(t, k, EventKeyCreated); got != "alice-op" {
		t.Errorf("event origin = %q, want alice-op", got)
	}
	// A key request: the owner is the owner of the key it came through.
	ctx := audit.WithOrigin(bg, "alice-op")
	_, row, err = k.CreateAs(ctx, Identity{Principal: "key:by-session", Actor: "claude"}, "child", 0, KeyAsk{})
	if err != nil || row.Owner != "alice-op" {
		t.Fatalf("key create = %+v, %v, want owner alice-op", row, err)
	}
	if got, _ := k.Get(bg, "child"); got.Owner != "alice-op" {
		t.Errorf("stored owner = %q, want alice-op", got.Owner)
	}
	// A request with no known operator, or one naming a handle that is no
	// operator, makes an ownerless key.
	for i, o := range []context.Context{audit.WithOrigin(bg, ""), audit.WithOrigin(bg, "claude"), bg} {
		name := []string{"orphan-a", "orphan-b", "orphan-c"}[i]
		_, row, err = k.CreateAs(o, Identity{Principal: "key:x", Actor: "claude"}, name, 0, KeyAsk{})
		if err != nil || row.Owner != "" {
			t.Errorf("%s = %+v, %v, want no owner", name, row, err)
		}
	}
}

func TestVerifyHandsTheKeysOwnerToTheRequest(t *testing.T) {
	k := newKeys(t, t0)
	bg := context.Background()
	grantAdmin(t, k, "alice-op")
	owned, _, err := k.CreateOwned(bg, "owned", "admin-cli", "alice-op", 0, KeyAsk{})
	if err != nil {
		t.Fatal(err)
	}
	plain, _, err := k.Create(bg, "ownerless", "admin-cli", 0)
	if err != nil {
		t.Fatal(err)
	}
	v := &Verifier{Store: k.Store, Now: k.Now}
	for key, want := range map[string]string{owned: "alice-op", plain: ""} {
		ctx, usage := WithDeferredUsage(bg)
		if _, err := v.Verify(ctx, key); err != nil {
			t.Fatal(err)
		}
		if got := usage.Owner(); got != want {
			t.Errorf("Owner = %q, want %q", got, want)
		}
	}
}

func TestCreateDefaultOwnedGoesToThePreferredAdminElseTheEarliest(t *testing.T) {
	k := newKeys(t, t0)
	ctx := context.Background()
	seedActors(t, k, [2]string{"claude", "agent"}, [2]string{"operator", "operator"}, [2]string{"alice-op", "operator"}, [2]string{"bob-op", "operator"})
	check := func(name, preferred, want string) {
		t.Helper()
		_, row, err := k.CreateDefaultOwned(ctx, name, "admin-cli", preferred, 0, KeyAsk{})
		if err != nil || row.Owner != want {
			t.Fatalf("default %q = %+v, %v, want owner %q", preferred, row, err, want)
		}
		if got, err := k.Get(ctx, name); err != nil || got.Owner != want {
			t.Fatalf("stored %s = %+v, %v, want owner %q", name, got, err, want)
		}
	}
	check("no-admin", "operator", "")
	for _, q := range []string{
		`INSERT INTO grants (id, actor_id, role, scope, created_at, created_by) VALUES ('G1', 'ID-operator', 'operator', 'all', 1, 'test')`,
		`INSERT INTO grants (id, actor_id, role, scope, created_at, created_by) VALUES ('G2', 'ID-bob-op', 'admin', 'all', 3, 'test')`,
		`INSERT INTO grants (id, actor_id, role, scope, created_at, created_by) VALUES ('G3', 'ID-alice-op', 'admin', 'all', 2, 'test')`,
	} {
		if _, err := k.Store.Writer().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	check("preferred", "bob-op", "bob-op")
	for name, preferred := range map[string]string{"not-admin": "operator", "agent": "claude", "unknown": "ghost"} {
		check(name, preferred, "alice-op")
	}
	if _, _, err := k.CreateDefaultOwned(ctx, "bad name", "admin-cli", "alice-op", 0, KeyAsk{}); !errors.Is(err, ErrInvalidName) {
		t.Errorf("bad name = %v", err)
	}
}
