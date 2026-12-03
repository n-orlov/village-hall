package store_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/auth"
	"github.com/n-orlov/village-hall/internal/initiatives"
	"github.com/n-orlov/village-hall/internal/leases"
	"github.com/n-orlov/village-hall/internal/server"
	"github.com/n-orlov/village-hall/internal/store/storetest"
	"github.com/n-orlov/village-hall/internal/tasks"
)

// TestLeaseReadsDuringUncommittedExpiry: the lease L1 of aa-1 ran out a long time ago. The sweeper's expiry (ExpireDue)
// has marked it expired and is held just before its commit, so the row says live to every other transaction. A read
// of the lease then judges it at its own instant: GET /api/v1/leases/L1 says expired, the list with state=all shows it
// expired, state=live leaves it out and state=expired has it, each answered 200 within 5 s (a read does not wait for
// the held expiry). After the commit there is exactly one lease_expired event for the lease.
func TestLeaseReadsDuringUncommittedExpiry(t *testing.T) {
	withPostgresOn(t, func(t *testing.T) {
		st, rec, err := storetest.Open(newPostgresDatabase(t))
		mustOK(t, err)
		t.Cleanup(func() { _ = st.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// The lease is started in the past, so it has run out at the real instant the handler reads at.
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
		get := func(path string) map[string]any {
			t.Helper()
			rctx, stop := context.WithTimeout(ctx, 5*time.Second)
			defer stop()
			r := httptest.NewRequest(http.MethodGet, path, nil).WithContext(rctx)
			r.Header.Set("Authorization", "Bearer "+token)
			r.Header.Set(server.ActorHeader, "reader@host")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK || rctx.Err() != nil {
				t.Fatalf("GET %s = %d %s (context: %v), want 200 within 5 s", path, w.Code, w.Body, rctx.Err())
			}
			var doc map[string]any
			mustOK(t, json.Unmarshal(w.Body.Bytes(), &doc))
			return doc
		}
		listed := func(state string) map[string]string {
			out := map[string]string{}
			items, _ := get("/api/v1/leases?state=" + state)["items"].([]any)
			for _, it := range items {
				l := it.(map[string]any)
				out[l["ref"].(string)] = l["state"].(string)
			}
			return out
		}

		paused, release := make(chan struct{}), make(chan struct{})
		var held atomic.Bool
		rec.OnStatement(func(s storetest.Statement) {
			if s.Kind == storetest.Commit && held.CompareAndSwap(false, true) {
				close(paused)
				<-release
			}
		})
		defer rec.OnStatement(nil)
		defer func() {
			if held.Load() {
				select {
				case <-release:
				default:
					close(release)
				}
			}
		}()
		expiry := goRun(func() error { _, err := (leases.Store{Store: st}).ExpireDue(ctx); return err })
		select {
		case <-paused:
		case err := <-expiry:
			t.Fatalf("the expiry ended before its commit: %v", err)
		case <-ctx.Done():
			t.Fatal("the expiry never reached its commit")
		}
		var stored string
		mustOK(t, st.Reader().QueryRowContext(ctx, `SELECT state FROM leases WHERE id = $1`, res.Lease.ID).Scan(&stored))
		if stored != "live" {
			t.Fatalf("the held expiry's row reads %q to another transaction, want live (the setup is not the schedule under test)", stored)
		}

		if got := get("/api/v1/leases/L1")["state"]; got != "expired" {
			t.Errorf("GET /api/v1/leases/L1 says %v during the uncommitted expiry, want expired", got)
		}
		if got := listed("all"); got["L1"] != "expired" {
			t.Errorf("state=all shows %v during the uncommitted expiry, want L1 expired", got)
		}
		if got := listed("live"); len(got) != 0 {
			t.Errorf("state=live shows %v during the uncommitted expiry, want no lease", got)
		}
		if got := listed("expired"); got["L1"] != "expired" || len(got) != 1 {
			t.Errorf("state=expired shows %v during the uncommitted expiry, want L1 expired", got)
		}

		close(release)
		mustOK(t, awaitErr(ctx, expiry))
		var n int
		mustOK(t, st.Reader().QueryRowContext(ctx, `SELECT count(*) FROM events WHERE type = $1 AND ref_id = $2`, leases.EventExpired, res.Lease.ID).Scan(&n))
		if n != 1 {
			t.Errorf("%d lease_expired events for the lease after the commit, want exactly 1", n)
		}
		if got := get("/api/v1/leases/L1")["state"]; got != "expired" {
			t.Errorf("GET /api/v1/leases/L1 says %v after the commit, want expired", got)
		}
		mustOK(t, st.Reader().QueryRowContext(ctx, `SELECT count(*) FROM events WHERE type = $1`, leases.EventExpired).Scan(&n))
		if n != 1 {
			t.Errorf("%d lease_expired events after the reads, want 1", n)
		}
	})
}
