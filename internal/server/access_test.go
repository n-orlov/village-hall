package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/n-orlov/village-hall/internal/access"
	"github.com/n-orlov/village-hall/internal/auth"
	"github.com/n-orlov/village-hall/internal/store"
)

// carried is what the access a request carried to a store read says of the
// initiatives A and B.
type carried struct {
	full, delegate bool
	a, b           access.Role
}

// accessServer serves a database over HTTP and records what each GET /readyz
// carried in its context.
type accessServer struct {
	t      *testing.T
	st     *store.Store
	base   string
	seen   []carried
	key    string
	cookie *http.Cookie
}

func newAccessServer(t *testing.T, dbs databases) *accessServer {
	t.Helper()
	ctx := context.Background()
	s := &accessServer{t: t, st: openStore(t, dbs.New(t))}
	if err := s.st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s.exec(`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ('AG', 'bot', 'agent', 1, 1)`)
	s.exec(`INSERT INTO initiatives (id, slug, title, created_by, created_at) VALUES ('A', 'a', 'a', 'AG', 1), ('B', 'b', 'b', 'AG', 1)`)
	s.exec(`INSERT INTO initiative_tags (initiative_id, tag) VALUES ('B', 'blue')`)
	sessions := auth.Sessions{Store: s.st}
	login := &Login{Identity: &fakeIdentity{}, Sessions: sessions, Allowed: map[string]bool{"alice@example.com": true}, Operator: "alice", PublicURL: publicURL}
	record := func(ctx context.Context) error {
		a, found := access.From(ctx)
		if !found {
			t.Error("the request carried no access")
		}
		s.seen = append(s.seen, carried{a.Full(), a.Delegate(), a.Role("A"), a.Role("B")})
		return nil
	}
	srv := httptest.NewServer(NewHandler(record, (&auth.Verifier{Store: s.st}).Verify, login, nil, WithAccess(&access.Loader{Store: s.st})))
	t.Cleanup(srv.Close)
	s.base = srv.URL
	id, _, err := sessions.Create(ctx, "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	s.cookie = &http.Cookie{Name: SessionCookie, Value: id, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}
	return s
}

func (s *accessServer) exec(query string) {
	s.t.Helper()
	if _, err := s.st.Writer().Exec(query); err != nil {
		s.t.Fatal(err)
	}
}

func (s *accessServer) get(path string, credential func(*http.Request)) int {
	s.t.Helper()
	req, err := http.NewRequest(http.MethodGet, s.base+path, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	if credential != nil {
		credential(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func (s *accessServer) keyed(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set(ActorHeader, "team-one")
}

func (s *accessServer) session(req *http.Request) { req.AddCookie(s.cookie) }

// ready sends GET /readyz with the credential and returns what it carried.
func (s *accessServer) ready(credential func(*http.Request)) carried {
	s.t.Helper()
	before := len(s.seen)
	if status := s.get("/readyz", credential); status != http.StatusOK || len(s.seen) != before+1 {
		s.t.Fatalf("GET /readyz = %d, %d reads", status, len(s.seen)-before)
	}
	return s.seen[before]
}

func TestARequestCarriesTheAccessItHasNow(t *testing.T) {
	t.Parallel()
	forEachLeg(t, func(t *testing.T, _ string, dbs databases) {
		ctx := context.Background()
		s := newAccessServer(t, dbs)
		grants := auth.Grants{Store: s.st}
		add := func(n auth.NewGrant) string {
			g, err := grants.Add(ctx, "admin-cli", n)
			if err != nil {
				t.Fatal(err)
			}
			return g.ID
		}
		wide := add(auth.NewGrant{Handle: "alice", Role: auth.RoleOperator, All: true})
		add(auth.NewGrant{Handle: "alice", Role: auth.RoleViewer, Tags: []string{"blue"}})
		plain, _, err := (&auth.Keys{Store: s.st}).CreateOwned(ctx, "team", "admin-cli", "alice", 0, auth.KeyAsk{})
		if err != nil {
			t.Fatal(err)
		}
		s.key = plain
		s.exec(`UPDATE api_keys SET scope = 'initiatives', delegate = TRUE`)
		s.exec(`INSERT INTO api_key_members (key_id, member) SELECT id, 'A' FROM api_keys`)
		s.exec(`INSERT INTO api_key_members (key_id, member) SELECT id, 'B' FROM api_keys`)

		if got, want := s.ready(s.keyed), (carried{false, true, access.Agent, access.Agent}); got != want {
			t.Errorf("key = %+v, want %+v", got, want)
		}
		if got, want := s.ready(s.session), (carried{true, false, access.Operator, access.Operator}); got != want {
			t.Errorf("session = %+v, want %+v", got, want)
		}
		if _, err := grants.Remove(ctx, "admin-cli", wide); err != nil {
			t.Fatal(err)
		}
		if got, want := s.ready(s.keyed), (carried{false, true, access.None, access.Viewer}); got != want {
			t.Errorf("key after the removal = %+v, want %+v", got, want)
		}
		if got, want := s.ready(s.session), (carried{false, false, access.None, access.Viewer}); got != want {
			t.Errorf("session after the removal = %+v, want %+v", got, want)
		}

		// A public request has no subject, and one whose access cannot be read
		// is not served.
		if status := s.get("/healthz", nil); status != http.StatusOK {
			t.Errorf("GET /healthz = %d", status)
		}
		s.exec(`ALTER TABLE grant_members RENAME TO gone`)
		reads := len(s.seen)
		for name, credential := range map[string]func(*http.Request){"key": s.keyed, "session": s.session} {
			if status := s.get("/readyz", credential); status != http.StatusServiceUnavailable {
				t.Errorf("%s without the grants: GET /readyz = %d, want 503", name, status)
			}
		}
		if len(s.seen) != reads {
			t.Error("a request without an access reached the operation")
		}
	})
}
