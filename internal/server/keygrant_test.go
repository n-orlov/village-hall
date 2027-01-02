package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/n-orlov/village-hall/internal/access"
	"github.com/n-orlov/village-hall/internal/auth"
	"github.com/n-orlov/village-hall/internal/store"
)

// viewerSession is a signed-in person, "operator", whose one grant is viewer.
type viewerSession struct {
	t        *testing.T
	h        http.Handler
	st       *store.Store
	id, csrf string
}

func newViewerSession(t *testing.T) viewerSession {
	t.Helper()
	l := newLogin(t, &fakeIdentity{})
	st := l.Sessions.Store
	if _, err := (auth.Grants{Store: st}).Add(context.Background(), "admin-cli", auth.NewGrant{Handle: "operator", Role: auth.RoleViewer, All: true}); err != nil {
		t.Fatal(err)
	}
	id, sess, err := l.Sessions.Create(context.Background(), "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(ok, acceptKey, l, &auth.Keys{Store: st}, WithAccess(&access.Loader{Store: st}))
	return viewerSession{t: t, h: h, st: st, id: id, csrf: sess.CSRFToken}
}

func (s viewerSession) send(method, path, body string) *httptest.ResponseRecorder {
	s.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.AddCookie(&http.Cookie{Name: SessionCookie, Value: s.id, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	r.Header.Set(CSRFHeader, s.csrf)
	r.Header.Set("Origin", publicURL)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, r)
	return rec
}

// A viewer asks for more than a viewer has, and for what no one can have; each
// is answered by the kind of its refusal.
func TestARefusedKeyGrantIsAProblemWithItsStatus(t *testing.T) {
	t.Parallel()
	s := newViewerSession(t)
	for _, c := range []struct {
		body string
		want int
	}{
		{`{"name":"a","role":"agent"}`, http.StatusForbidden},
		{`{"name":"b","delegate":true}`, http.StatusForbidden},
		{`{"name":"c","initiatives":["nowhere"],"handle_prefix":"x"}`, http.StatusNotFound},
		{`{"name":"d","role":""}`, http.StatusBadRequest},
		{`{"name":"e","handle_prefix":"x y"}`, http.StatusBadRequest},
		{`{"name":"g","handle_prefix":"oper"}`, http.StatusConflict},
		{`{"name":"f","role":"viewer"}`, http.StatusCreated},
	} {
		rec := s.send(http.MethodPost, "/api/v1/keys", c.body)
		doc := decode(t, rec)
		if rec.Code != c.want {
			t.Errorf("%s = %d %s, want %d", c.body, rec.Code, rec.Body, c.want)
		}
		if next, _ := doc["next"].(string); rec.Code >= 400 && next == "" {
			t.Errorf("%s: no next in %s", c.body, rec.Body)
		}
		if rec.Code == http.StatusCreated && (doc["role"] != "viewer" || doc["delegate"] != false) {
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
