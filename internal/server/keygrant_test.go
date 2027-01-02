package server

import (
	"net/http"
	"testing"
)

// The caller of a key server has no owner, so its new keys take only the default
// grant or delegate; each other grant is answered by the kind of its refusal.
func TestARefusedKeyGrantIsAProblemWithItsStatus(t *testing.T) {
	t.Parallel()
	s := newKeyServer(t).ownerless()
	for _, c := range []struct {
		body string
		want int
	}{
		{`{"name":"a","role":"viewer"}`, http.StatusForbidden},
		{`{"name":"b","tags":["red"],"handle_prefix":"x"}`, http.StatusForbidden},
		{`{"name":"c","initiatives":["nowhere"],"handle_prefix":"x"}`, http.StatusForbidden},
		{`{"name":"d","role":""}`, http.StatusBadRequest},
		{`{"name":"e","handle_prefix":"x y"}`, http.StatusBadRequest},
		{`{"name":"f","role":"agent","delegate":true}`, http.StatusCreated},
	} {
		rec := s.send(http.MethodPost, "/api/v1/keys", c.body, "claude@laptop")
		doc := decode(t, rec)
		if rec.Code != c.want {
			t.Errorf("%s = %d %s, want %d", c.body, rec.Code, rec.Body, c.want)
		}
		if next, _ := doc["next"].(string); rec.Code >= 400 && next == "" {
			t.Errorf("%s: no next in %s", c.body, rec.Body)
		}
		if rec.Code == http.StatusCreated && (doc["role"] != "agent" || doc["delegate"] != true) {
			t.Errorf("%s: %s", c.body, rec.Body)
		}
	}
}

func TestKeyRoleEnumAcceptsOnlyTheFourRoles(t *testing.T) {
	t.Parallel()
	for _, role := range []KeyRole{"viewer", "agent", "operator", "admin"} {
		if !role.Valid() {
			t.Errorf("%s is a declared role", role)
		}
	}
	if KeyRole("root").Valid() {
		t.Error("root is not a declared role")
	}
}
