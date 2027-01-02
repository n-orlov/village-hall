package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/n-orlov/village-hall/internal/auth"
)

// ownedServer is a key server with an operator row, alice-op, and a second key,
// "owned", of role admin, that she owns.
func ownedServer(t *testing.T) (*keyServer, string) {
	t.Helper()
	s := newKeyServer(t).ownerless().accessed()
	if _, err := s.st.Writer().Exec(`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ('OP1', 'alice-op', 'operator', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	grantAdmin(t, s.st, "alice-op")
	role := auth.RoleAdmin
	token, _, err := s.keys.CreateOwned(context.Background(), "owned", "admin-cli", "alice-op", 0, auth.KeyAsk{Role: &role})
	if err != nil {
		t.Fatal(err)
	}
	return s, token
}

func TestAKeyWriteCarriesTheKeysOwnerAsItsOriginAndTheAgentTakesIt(t *testing.T) {
	t.Parallel()
	s, owned := ownedServer(t)
	call := func(token, method, path, body, actor string) map[string]any {
		t.Helper()
		saved := s.token
		s.token = token
		defer func() { s.token = saved }()
		rec := s.send(method, path, body, actor)
		if rec.Code >= 300 {
			t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body)
		}
		return decode(t, rec)
	}
	call(owned, http.MethodPost, "/api/v1/initiatives", `{"slug":"mine","title":"Mine"}`, "claude@host")
	// A key without an owner has no access: it writes nothing, so no origin-less
	// row of its own follows.
	if rec := s.send(http.MethodPost, "/api/v1/initiatives", `{"slug":"theirs","title":"Theirs"}`, "codex@host"); rec.Code != http.StatusForbidden {
		t.Errorf("create through an ownerless key = %d %s, want 403", rec.Code, rec.Body)
	}
	evs := call(owned, http.MethodGet, "/api/v1/events?type=initiative_created", "", "reader")["items"].([]any)
	got := map[string]any{}
	for _, e := range evs {
		m := e.(map[string]any)
		got[m["initiative"].(string)] = m["origin"]
	}
	if len(got) != 1 || got["mine"] != "alice-op" {
		t.Errorf("origins by initiative = %v, want mine from alice-op alone", got)
	}
	if actor := call(owned, http.MethodGet, "/api/v1/actors/claude@host", "", "reader"); actor["origin"] != "alice-op" {
		t.Errorf("actor = %v, want origin alice-op", actor)
	}
	var rows int
	if err := s.st.Reader().QueryRow(`SELECT COUNT(*) FROM actors WHERE handle = 'codex@host'`).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("actor rows of the refused write = %d (%v), want none", rows, err)
	}
	// A key made through the owned key is owned by alice-op, and says so on the
	// 201 and in the list; the ownerless key makes none.
	if made := call(owned, http.MethodPost, "/api/v1/keys", `{"name":"child"}`, "claude@host"); made["owner"] != "alice-op" {
		t.Errorf("created = %v, want owner alice-op", made)
	}
	if rec := s.send(http.MethodPost, "/api/v1/keys", `{"name":"orphan"}`, "codex@host"); rec.Code != http.StatusForbidden {
		t.Errorf("create through an ownerless key = %d %s, want 403", rec.Code, rec.Body)
	}
	owners := map[string]any{}
	for _, k := range call(owned, http.MethodGet, "/api/v1/keys", "", "reader")["items"].([]any) {
		m := k.(map[string]any)
		owners[m["name"].(string)] = m["owner"]
	}
	want := map[string]any{"caller": nil, "owned": "alice-op", "child": "alice-op"}
	if len(owners) != len(want) {
		t.Errorf("listed = %v, want %v", owners, want)
	}
	for name, owner := range want {
		if owners[name] != owner {
			t.Errorf("listed owner of %s = %v, want %v (all: %v)", name, owners[name], owner, owners)
		}
	}
}
