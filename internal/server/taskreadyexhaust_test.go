package server

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/n-orlov/village-hall/internal/store/storetest"
)

// leaseStateStatement reports whether s is the read of the lease state of a task (leases.Store.StateOf), which
// settled issues before and after each read of the task document.
func leaseStateStatement(s storetest.Statement) bool {
	return s.Kind == storetest.Query && strings.Contains(s.SQL, "COALESCE(l.acked_at, 0)")
}

// count answers the one number the SQL selects.
func (b sweepBoard) count(t *testing.T, sql string) int {
	t.Helper()
	var n int
	if err := b.st.Reader().QueryRowContext(t.Context(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// changeLeaseDuring runs do with the deadline of aa-1's lease moved, from a second connection that commits at once,
// just before the settled read's closing StateOf statement of each of the first n reads of the request: every one of
// those reads sees the lease change. It answers how many reads it changed the lease in.
func (b sweepBoard) changeLeaseDuring(t *testing.T, n int, do func()) int {
	t.Helper()
	var states, changed atomic.Int32
	b.rec.OnStatement(func(s storetest.Statement) {
		if !leaseStateStatement(s) || states.Add(1)%2 != 0 || int(changed.Load()) >= n {
			return
		}
		changed.Add(1)
		if _, err := b.sweeper.Store.WriterFor(t.Context()).ExecContext(t.Context(), b.sweeper.Store.Dialect().Rebind(
			`UPDATE leases SET expires_at = expires_at + 1 WHERE task_id = (SELECT id FROM tasks WHERE seq = ?)`), 1); err != nil {
			t.Errorf("change the lease: %v", err)
		}
	})
	do()
	b.rec.OnStatement(nil)
	return int(changed.Load())
}

// TestAKeyedWriteWhoseTaskDocumentNeverSettlesIsRolledBackAnd503ThenRetriedOnce: on PostgreSQL, where a unit of work
// is not a snapshot, the lease of aa-1 changes (from a second connection) during every one of the settleReads reads
// of the task document a keyed write answers with. No read is of one lease state, so the answer is none: the write
// answers a 503 problem whose next says to send the same request with the same Idempotency-Key again, writes
// nothing, and stores no answer under the key. The same request with the same key then runs once and answers a
// document that judges ready, active, live_leases, attention and stranded_lease in one state (the lease is live: active, not
// ready, no attention, no stranded lease), and sent a third time it replays that answer and writes nothing again. The
// writes are the finding's (a milestone) and, of the same rule, a dependency added and a move.
func TestAKeyedWriteWhoseTaskDocumentNeverSettlesIsRolledBackAnd503ThenRetriedOnce(t *testing.T) {
	forEachLeg(t, func(t *testing.T, leg string, dbs databases) {
		if leg != "postgres" {
			return
		}
		cases := []struct {
			name, path, body string
			writes           bool
		}{
			{"a milestone", "/api/v1/tasks/aa-1/milestones", `{"summary":"step"}`, true},
			{"a dependency", "/api/v1/tasks/aa-1/deps/aa-2", "", true},
			{"a move", "/api/v1/tasks/aa-1/move", `{"top":true}`, false},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				b := newSweepBoard(t, dbs)
				b.must(t, http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"task 2"}`, http.StatusCreated, "")
				b.lease(t)
				const events, keys = `SELECT COUNT(*) FROM events`, `SELECT COUNT(*) FROM idempotency_keys`
				e0, k0 := b.count(t, events), b.count(t, keys)

				var refused string
				changed := b.changeLeaseDuring(t, settleReads, func() {
					refused = b.must(t, http.MethodPost, c.path, c.body, http.StatusServiceUnavailable, "key-1")
				})
				if changed != settleReads {
					t.Fatalf("the lease changed in %d reads, want all %d", changed, settleReads)
				}
				if next := decodeBody(t, refused)["next"]; !strings.Contains(fmt.Sprint(next), "same Idempotency-Key") {
					t.Errorf("the 503's next = %v, want guidance to send the same request with the same Idempotency-Key: %s", next, refused)
				}
				if e, k := b.count(t, events), b.count(t, keys); e != e0 || k != k0 {
					t.Errorf("after the refused write: %d events, %d keys, want the %d and %d before it: it must roll back and store no answer", e, k, e0, k0)
				}

				doc := decodeBody(t, b.must(t, http.MethodPost, c.path, c.body, http.StatusOK, "key-1"))
				if sameLeaseState(t, "the retry", doc) {
					t.Errorf("the retry judged the live lease stranded: %v", doc)
				}
				if att, _ := doc["attention"].([]any); len(att) != 0 {
					t.Errorf("the retry carries attention %v for a live lease", att)
				}
				written := b.count(t, events)
				if c.writes && written <= e0 {
					t.Errorf("the retry wrote no event (%d, was %d)", written, e0)
				}
				if !c.writes && written != e0 {
					t.Errorf("the retry of a move that changes nothing wrote %d events", written-e0)
				}
				again := decodeBody(t, b.must(t, http.MethodPost, c.path, c.body, http.StatusOK, "key-1"))
				if fmt.Sprint(again) != fmt.Sprint(doc) {
					t.Errorf("the replay answered %v, want the retry's %v", again, doc)
				}
				if e := b.count(t, events); e != written {
					t.Errorf("the replay wrote %d more events", e-written)
				}
			})
		}
	})
}
