package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/asks"
	"github.com/n-orlov/village-hall/internal/attention"
	"github.com/n-orlov/village-hall/internal/auth"
	"github.com/n-orlov/village-hall/internal/idempotency"
	"github.com/n-orlov/village-hall/internal/initiatives"
	"github.com/n-orlov/village-hall/internal/leases"
	"github.com/n-orlov/village-hall/internal/store"
	"github.com/n-orlov/village-hall/internal/store/storetest"
	"github.com/n-orlov/village-hall/internal/tasks"
)

// sweepBoard is a board whose every store reads the one fixed instant before, with no sweeper of its own:
// initiative aa with the one task aa-1 holding one live lease. Its statements are recorded, and sweeper is a
// second store on the same database whose clock is a month later, so its ExpireDue expires that lease, the
// sweeper of another process committing whenever the test makes it run.
type sweepBoard struct {
	t       *testing.T
	h       http.Handler
	token   string
	rec     *storetest.Recorder
	sweeper *leases.Store
	st      *store.Store
	clock   func() time.Time
}

func newSweepBoard(t *testing.T, dbs databases) sweepBoard {
	t.Helper()
	url := dbs.New(t)
	st, rec, err := storetest.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	other := openStore(t, url)
	before := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return before }
	keys := &auth.Keys{Store: st}
	token, _, err := keys.Create(context.Background(), "caller", "admin-cli", 0)
	if err != nil {
		t.Fatal(err)
	}
	ls := &leases.Store{Store: st, Now: clock}
	h := NewHandler(ok, (&auth.Verifier{Store: st}).Verify, nil, keys, WithInitiatives(&initiatives.Store{Store: st, Now: clock}),
		WithTasks(&tasks.Store{Store: st, Now: clock}, ls), WithLeases(ls), WithAsks(&asks.Store{Store: st, Now: clock}),
		WithAttention(&attention.Store{Store: st, Now: clock}), WithIdempotency(&idempotency.Store{Store: st}))
	b := sweepBoard{t: t, h: h, token: token, rec: rec, st: st, clock: clock,
		sweeper: &leases.Store{Store: other, Now: func() time.Time { return before.Add(30 * 24 * time.Hour) }}}
	b.must(http.MethodPost, "/api/v1/initiatives", `{"slug":"aa","title":"aa"}`, http.StatusCreated, "")
	b.must(http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"task 1"}`, http.StatusCreated, "")
	b.must(http.MethodPost, "/api/v1/leases", `{"task":"aa-1","intent":"work"}`, http.StatusCreated, "")
	return b
}

func (b sweepBoard) must(method, path, body string, want int, key string) string {
	b.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+b.token)
	r.Header.Set(ActorHeader, "codex@host")
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	rec := httptest.NewRecorder()
	b.h.ServeHTTP(rec, r)
	if rec.Code != want {
		b.t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body)
	}
	return rec.Body.String()
}

// statements is how many statements the board's store issues while do runs.
func (b sweepBoard) statements(do func()) int {
	b.rec.Reset()
	do()
	return b.rec.Statements("")
}

// sweepAt runs do with the sweeper started just before the store's k+1th statement of it (k counts from 0), and
// waits for the sweeper's expiry to commit before that statement runs, unless the request holds what the sweeper
// needs (the one SQLite writer of a unit of work, or the lease rows a unit holds on Postgres): then the request
// goes on and the sweeper commits once the request lets it. It fails unless the sweeper expired the lease.
func (b sweepBoard) sweepAt(k int, do func()) {
	b.t.Helper()
	var once sync.Once
	done := make(chan error, 1)
	n := 0
	b.rec.OnStatement(func(s storetest.Statement) {
		if s.Kind != storetest.Query && s.Kind != storetest.Exec {
			return
		}
		if n++; n != k+1 {
			return
		}
		once.Do(func() {
			go func() {
				got, err := b.sweeper.ExpireDue(context.Background())
				if err == nil && got != 1 {
					err = fmt.Errorf("the sweeper expired %d leases, want the one lease of aa-1", got)
				}
				done <- err
			}()
			select {
			case err := <-done:
				done <- err
			case <-time.After(250 * time.Millisecond):
			}
		})
	})
	do()
	b.rec.OnStatement(nil)
	select {
	case err := <-done:
		if err != nil {
			b.t.Fatalf("sweeper: %v", err)
		}
	case <-time.After(15 * time.Second):
		b.t.Fatal("the sweeper never committed")
	}
}

// TestATaskDocumentIsReadOnOneLeaseStateWhenTheSweeperCommitsMidRequestOnEveryLeg: the sweeper of another process
// commits the expiry of aa-1's only lease between two statements of the request, for every pair from before the
// first statement to before the last one. Whenever it lands, the task document judges ready, active, live_leases
// and the stranded reason against one lease state (SPEC 5.3, 6.4), on both database legs: the detail of the first
// GET and the list item of the first GET of the list (the finding's cases: the expiry committed after the attention
// was read and before the live leases were), and, of the same rule, the list filtered on ready=false, the count of
// ready tasks, the answer of a write (a patch), the answer of a write with an Idempotency-Key (a milestone, in a unit of
// work) and the answer of a move that writes nothing, in a unit. The next GET, after the sweeper, reports the lease stranded.
func TestATaskDocumentIsReadOnOneLeaseStateWhenTheSweeperCommitsMidRequestOnEveryLeg(t *testing.T) {
	forEachLeg(t, func(t *testing.T, _ string, dbs databases) {
		reads := []struct {
			name string
			read func(b sweepBoard, k int) map[string]any
		}{
			{"first GET of the task", func(b sweepBoard, _ int) map[string]any {
				return decodeBody(b.t, b.must(http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK, ""))
			}},
			{"first GET of the list", func(b sweepBoard, _ int) map[string]any {
				return onlyItem(b.t, b.must(http.MethodGet, "/api/v1/tasks?limit=100", "", http.StatusOK, ""))
			}},
			{"list filtered on ready=false", func(b sweepBoard, _ int) map[string]any {
				return onlyItem(b.t, b.must(http.MethodGet, "/api/v1/tasks?ready=false&limit=100", "", http.StatusOK, ""))
			}},
			{"count of ready tasks", func(b sweepBoard, _ int) map[string]any {
				return decodeBody(b.t, b.must(http.MethodGet, "/api/v1/tasks/count?ready=true", "", http.StatusOK, ""))
			}},
			{"answer of a patch", func(b sweepBoard, _ int) map[string]any {
				return decodeBody(b.t, b.must(http.MethodPatch, "/api/v1/tasks/aa-1", `{"title":"renamed"}`, http.StatusOK, ""))
			}},
			{"answer of a milestone in a unit of work", func(b sweepBoard, k int) map[string]any {
				return decodeBody(b.t, b.must(http.MethodPost, "/api/v1/tasks/aa-1/milestones", `{"summary":"step"}`, http.StatusOK, fmt.Sprintf("milestone-%d", k)))
			}},
			{"answer of a move in a unit of work", func(b sweepBoard, k int) map[string]any {
				return decodeBody(b.t, b.must(http.MethodPost, "/api/v1/tasks/aa-1/move", `{"top":true}`, http.StatusOK, fmt.Sprintf("move-%d", k)))
			}},
		}
		for _, r := range reads {
			n := 0
			t.Run(r.name+"/statements", func(t *testing.T) {
				b := newSweepBoard(t, dbs)
				n = b.statements(func() { r.read(b, -1) })
				if n < 3 {
					t.Fatalf("the request issued %d statements: too few to sweep between", n)
				}
			})
			for k := 0; k < n; k++ {
				t.Run(fmt.Sprintf("%s/sweeper commits before statement %d of %d", r.name, k+1, n), func(t *testing.T) {
					b := newSweepBoard(t, dbs)
					var doc map[string]any
					b.sweepAt(k, func() { doc = r.read(b, k) })
					if count, isCount := doc["count"]; isCount {
						if count != float64(0) {
							t.Errorf("count of ready tasks = %v, want 0: aa-1 is live or stranded, never ready", count)
						}
					} else {
						sameLeaseState(t, r.name, doc)
					}
					again := decodeBody(t, b.must(http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK, ""))
					if !sameLeaseState(t, "the next GET", again) {
						t.Errorf("the next GET, after the sweeper, did not report the lease stranded: %v", again)
					}
				})
			}
		}
	})
}

// TestSettledReadsAgainUntilTheLeasesOfTheTaskHoldStillAtMostSettleReadsTimes: inside a unit of work, a read during
// which the lease of aa-1 changes is read again, until a read leaves it as it found it, and never more than
// settleReads times (the last read is the answer); outside a unit the read runs once, whatever changes, since its
// snapshot reads one state; and an error of the read is settled's.
func TestSettledReadsAgainUntilTheLeasesOfTheTaskHoldStillAtMostSettleReadsTimes(t *testing.T) {
	forEachLeg(t, func(t *testing.T, _ string, dbs databases) {
		b := newSweepBoard(t, dbs)
		id, _ := decodeBody(t, b.must(http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK, ""))["id"].(string)
		o := taskOps{tasks: &tasks.Store{Store: b.st, Now: b.clock}, leases: &leases.Store{Store: b.st, Now: b.clock}}
		// reading changes the lease's deadline during each of the first changes reads, and answers which read it was
		reading := func(changes int, reads *int) func(context.Context) (TaskDetail, error) {
			return func(ctx context.Context) (TaskDetail, error) {
				*reads++
				if *reads <= changes {
					if _, err := b.st.WriterFor(ctx).ExecContext(ctx, b.st.Dialect().Rebind(
						`UPDATE leases SET expires_at = expires_at + 1 WHERE task_id = ?`), id); err != nil {
						return TaskDetail{}, err
					}
				}
				return TaskDetail{Title: fmt.Sprint(*reads)}, nil
			}
		}
		for _, c := range []struct{ changes, want int }{{0, 1}, {1, 2}, {settleReads - 1, settleReads}, {settleReads, settleReads}, {10, settleReads}} {
			uctx, unit, err := b.st.BeginUnit(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			reads := 0
			doc, err := o.settled(uctx, id, reading(c.changes, &reads))
			_ = unit.Rollback()
			if err != nil || reads != c.want || doc.Title != fmt.Sprint(c.want) {
				t.Errorf("a unit whose lease changes during %d reads: %d reads answering read %q (%v), want %d answering the last",
					c.changes, reads, doc.Title, err, c.want)
			}
		}
		reads := 0
		if doc, err := o.settled(context.Background(), id, reading(5, &reads)); err != nil || reads != 1 || doc.Title != "1" {
			t.Errorf("outside a unit: %d reads answering %q (%v), want the one read", reads, doc.Title, err)
		}
		uctx, unit, err := b.st.BeginUnit(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = unit.Rollback() }()
		refused := errors.New("refused")
		if _, err := o.settled(uctx, id, func(context.Context) (TaskDetail, error) { return TaskDetail{}, refused }); !errors.Is(err, refused) {
			t.Errorf("settled with a failing read = %v, want the read's error", err)
		}
	})
}
