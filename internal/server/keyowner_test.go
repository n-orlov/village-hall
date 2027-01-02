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
	// A key without an owner has no role, so a write that needs one is refused
	// and records no actor.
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

// A key without an owner has no role, yet keeps the three writes about its
// caller that need none (SPEC 3.5). Each records the caller with no origin, in
// place of the one an owned key left, and the catch-up its event with none.
func TestAnOwnerlessKeyStillRecordsWhatItsCallerHasReadWithNoOrigin(t *testing.T) {
	t.Parallel()
	s, owned := ownedServer(t)
	ownerless := s.token
	originOf := func(query string) string {
		t.Helper()
		var origin string
		if err := s.st.Reader().QueryRow(query).Scan(&origin); err != nil {
			t.Fatal(err)
		}
		return origin
	}
	actor := `SELECT COALESCE(origin, 'none') FROM actors WHERE handle = 'claude@host'`
	s.token = owned
	if rec := s.send(http.MethodPost, "/api/v1/notes", `{"summary":"read me"}`, "writer@host"); rec.Code != http.StatusCreated {
		t.Fatalf("note = %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/v1/actors/me/protocol-seen", `{"version":7}`},
		{http.MethodPost, "/api/v1/catchup", `{}`},
		{http.MethodPut, "/api/v1/cursors/notes", `{"position":"N1"}`},
	} {
		s.token = owned
		if rec := s.send(http.MethodPut, "/api/v1/actors/me/protocol-seen", `{"version":1}`, "claude@host"); rec.Code != http.StatusOK {
			t.Fatalf("protocol-seen through the owned key = %d %s", rec.Code, rec.Body)
		}
		if got := originOf(actor); got != "OP1" {
			t.Fatalf("origin after the owned key's write = %s, want OP1", got)
		}
		s.token = ownerless
		if rec := s.send(c.method, c.path, c.body, "claude@host"); rec.Code != http.StatusOK {
			t.Errorf("%s %s through an ownerless key = %d %s, want 200", c.method, c.path, rec.Code, rec.Body)
		}
		if got := originOf(actor); got != "none" {
			t.Errorf("origin after %s %s = %s, want none", c.method, c.path, got)
		}
	}
	if seen := s.protocolSeen("claude@host"); seen == nil || *seen != 7 {
		t.Errorf("protocol_seen = %v, want 7", seen)
	}
	if got := originOf(`SELECT COALESCE(origin, 'none') FROM events WHERE type = 'catchup'`); got != "none" {
		t.Errorf("origin of the catchup event = %s, want none", got)
	}
}
