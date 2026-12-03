package store_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/auth"
	"github.com/n-orlov/village-hall/internal/initiatives"
	"github.com/n-orlov/village-hall/internal/leases"
	"github.com/n-orlov/village-hall/internal/server"
	"github.com/n-orlov/village-hall/internal/store"
	"github.com/n-orlov/village-hall/internal/store/storetest"
	"github.com/n-orlov/village-hall/internal/tasks"
)

// expiryReadWorld is the board of the uncommitted-expiry read tests on the store url names: aa-1's lease L1, started an
// hour before the real instant with a 60 s ttl, so it has run out when the handler reads; a handler serving leases; and
// get, which reads a path through it as an authenticated caller within 5 s of request time.
type expiryReadWorld struct {
	st      *store.Store
	rec     *storetest.Recorder
	h       http.Handler
	token   string
	leaseID string
}

func newExpiryReadWorld(ctx context.Context, t *testing.T, url string) expiryReadWorld {
	t.Helper()
	st, rec, err := storetest.Open(url)
	mustOK(t, err)
	t.Cleanup(func() { _ = st.Close() })
	mustOK(t, st.Migrate(ctx))
	started := time.Now().UTC().Add(-time.Hour)
	at := func() time.Time { return started }
	op := audit.Actor{Handle: "op@host", Operator: true}
	_, err = (initiatives.Store{Store: st, Now: at}).Create(ctx, op, "key:x", initiatives.New{Slug: "aa", Title: "I"})
	mustOK(t, err)
	_, err = (tasks.Store{Store: st, Now: at}).Create(ctx, op, "key:x", tasks.New{Initiative: "aa", Title: "t"})
	mustOK(t, err)
	ttl := int64(60)
	res, err := (leases.Store{Store: st, Now: at}).Start(ctx, audit.Actor{Handle: "holder@host"}, "key:x", leases.Start{Task: "aa-1", Intent: "work", TTL: &ttl})
	mustOK(t, err)
	keys := &auth.Keys{Store: st}
	token, _, err := keys.Create(ctx, "caller", "admin-cli", 0)
	mustOK(t, err)
	h := server.NewHandler(st.Ready, (&auth.Verifier{Store: st}).Verify, nil, keys, server.WithLeases(&leases.Store{Store: st}))
	return expiryReadWorld{st: st, rec: rec, h: h, token: token, leaseID: res.Lease.ID}
}

// serve answers GET path under a 5 s request deadline, and reports whether that deadline passed.
func (w expiryReadWorld) serve(ctx context.Context, path string) (*httptest.ResponseRecorder, error) {
	rctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	r := httptest.NewRequest(http.MethodGet, path, nil).WithContext(rctx)
	r.Header.Set("Authorization", "Bearer "+w.token)
	r.Header.Set(server.ActorHeader, "reader@host")
	rw := httptest.NewRecorder()
	w.h.ServeHTTP(rw, r)
	return rw, rctx.Err()
}

func (w expiryReadWorld) get(ctx context.Context, t *testing.T, path string) map[string]any {
	t.Helper()
	rw, cerr := w.serve(ctx, path)
	if rw.Code != http.StatusOK || cerr != nil {
		t.Fatalf("GET %s = %d %s (context: %v), want 200 within 5 s", path, rw.Code, rw.Body, cerr)
	}
	var doc map[string]any
	mustOK(t, json.Unmarshal(rw.Body.Bytes(), &doc))
	return doc
}

// holdExpiry runs the sweeper's expiry (ExpireDue) and holds it just before its commit. release lets it commit, and
// done carries its result. The hold is lifted at cleanup if the test has not lifted it.
func (w expiryReadWorld) holdExpiry(ctx context.Context, t *testing.T) (release func(), done <-chan error) {
	t.Helper()
	paused, gate := make(chan struct{}), make(chan struct{})
	var held atomic.Bool
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	w.rec.OnStatement(func(s storetest.Statement) {
		if s.Kind == storetest.Commit && held.CompareAndSwap(false, true) {
			close(paused)
			<-gate
		}
	})
	t.Cleanup(func() { release(); w.rec.OnStatement(nil) })
	done = goRun(func() error { _, err := (leases.Store{Store: w.st}).ExpireDue(ctx); return err })
	select {
	case <-paused:
	case err := <-done:
		t.Fatalf("the expiry ended before its commit: %v", err)
	case <-ctx.Done():
		t.Fatal("the expiry never reached its commit")
	}
	return release, done
}

func (w expiryReadWorld) expiredEvents(ctx context.Context, t *testing.T) int {
	t.Helper()
	var n int
	q := w.st.Dialect().Rebind(`SELECT count(*) FROM events WHERE type = ? AND ref_id = ?`)
	mustOK(t, w.st.Reader().QueryRowContext(ctx, q, leases.EventExpired, w.leaseID).Scan(&n))
	return n
}

// TestLeaseReadsDuringUncommittedExpiry: the lease L1 of aa-1 ran out a long time ago. The sweeper's expiry (ExpireDue)
// has marked it expired and is held just before its commit, so the row says live to every other transaction. A read
// of the lease then judges it at its own instant: GET /api/v1/leases/L1 says expired, the list with state=all shows it
// expired, state=live leaves it out and state=expired has it, each answered 200 within 5 s (a read does not wait for
// the held expiry). After the commit there is exactly one lease_expired event for the lease.
func TestLeaseReadsDuringUncommittedExpiry(t *testing.T) {
	withPostgresOn(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		w := newExpiryReadWorld(ctx, t, newPostgresDatabase(t))
		listed := func(state string) map[string]string {
			out := map[string]string{}
			items, _ := w.get(ctx, t, "/api/v1/leases?state="+state)["items"].([]any)
			for _, it := range items {
				l := it.(map[string]any)
				out[l["ref"].(string)] = l["state"].(string)
			}
			return out
		}

		release, expiry := w.holdExpiry(ctx, t)
		var stored string
		mustOK(t, w.st.Reader().QueryRowContext(ctx, `SELECT state FROM leases WHERE id = $1`, w.leaseID).Scan(&stored))
		if stored != "live" {
			t.Fatalf("the held expiry's row reads %q to another transaction, want live (the setup is not the schedule under test)", stored)
		}

		if got := w.get(ctx, t, "/api/v1/leases/L1")["state"]; got != "expired" {
			t.Errorf("GET /api/v1/leases/L1 says %v during the uncommitted expiry, want expired", got)
		}
		if got := listed(leases.StateAll); got["L1"] != "expired" {
			t.Errorf("state=all shows %v during the uncommitted expiry, want L1 expired", got)
		}
		if got := listed("live"); len(got) != 0 {
			t.Errorf("state=live shows %v during the uncommitted expiry, want no lease", got)
		}
		if got := listed("expired"); got["L1"] != "expired" || len(got) != 1 {
			t.Errorf("state=expired shows %v during the uncommitted expiry, want L1 expired", got)
		}

		release()
		mustOK(t, awaitErr(ctx, expiry))
		if n := w.expiredEvents(ctx, t); n != 1 {
			t.Errorf("%d lease_expired events for the lease after the commit, want exactly 1", n)
		}
		if got := w.get(ctx, t, "/api/v1/leases/L1")["state"]; got != "expired" {
			t.Errorf("GET /api/v1/leases/L1 says %v after the commit, want expired", got)
		}
		if n := w.expiredEvents(ctx, t); n != 1 {
			t.Errorf("%d lease_expired events after the reads, want 1", n)
		}
	})
}

// TestLeaseReadOnSQLiteWaitsForTheWriterThenSaysExpired: SQLite has one writer connection, and the read that finds the
// due lease L1 takes it to record the expiry (SPEC §4.4). With the sweeper's expiry held just before its commit, GET
// /api/v1/leases/L1 is still unanswered after 300 ms; once the expiry commits it answers 200, state expired, and the
// lease has exactly one lease_expired event.
func TestLeaseReadOnSQLiteWaitsForTheWriterThenSaysExpired(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	w := newExpiryReadWorld(ctx, t, "sqlite://"+filepath.Join(t.TempDir(), "b.db"))
	release, expiry := w.holdExpiry(ctx, t)
	type answer struct {
		rw  *httptest.ResponseRecorder
		err error
	}
	read := make(chan answer, 1)
	go func() {
		rw, err := w.serve(ctx, "/api/v1/leases/L1")
		read <- answer{rw, err}
	}()
	select {
	case a := <-read:
		t.Fatalf("GET /api/v1/leases/L1 answered %d %s while the expiry held the one writer, want it to wait", a.rw.Code, a.rw.Body)
	case <-time.After(300 * time.Millisecond):
	}
	release()
	mustOK(t, awaitErr(ctx, expiry))
	a := <-read
	if a.rw.Code != http.StatusOK || a.err != nil {
		t.Fatalf("GET /api/v1/leases/L1 = %d %s (context: %v) after the expiry committed, want 200", a.rw.Code, a.rw.Body, a.err)
	}
	var doc map[string]any
	mustOK(t, json.Unmarshal(a.rw.Body.Bytes(), &doc))
	if doc["state"] != "expired" {
		t.Errorf("GET /api/v1/leases/L1 says %v after the expiry committed, want expired", doc["state"])
	}
	if n := w.expiredEvents(ctx, t); n != 1 {
		t.Errorf("%d lease_expired events for the lease, want exactly 1", n)
	}
}
