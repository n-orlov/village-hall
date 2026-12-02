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

// sweepClock is the clock every store of a sweepBoard reads; the test moves it by hand.
type sweepClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *sweepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *sweepClock) add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// sweepBoard is a board with no sweeper of its own, whose every store reads clock: initiative aa with the one task
// aa-1. Its statements are recorded, and sweeper is a second store on the same database whose clock is a year
// later, so its ExpireDue expires every lease of aa-1 there is, the sweeper of another process committing whenever
// the test makes it run.
type sweepBoard struct {
	h       http.Handler
	token   string
	rec     *storetest.Recorder
	sweeper *leases.Store
	st      *store.Store
	clock   *sweepClock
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
	c := &sweepClock{now: before}
	keys := &auth.Keys{Store: st}
	token, _, err := keys.Create(context.Background(), "caller", "admin-cli", 0)
	if err != nil {
		t.Fatal(err)
	}
	ls := &leases.Store{Store: st, Now: c.Now}
	h := NewHandler(ok, (&auth.Verifier{Store: st}).Verify, nil, keys, WithInitiatives(&initiatives.Store{Store: st, Now: c.Now}),
		WithTasks(&tasks.Store{Store: st, Now: c.Now}, ls), WithLeases(ls), WithAsks(&asks.Store{Store: st, Now: c.Now}),
		WithAttention(&attention.Store{Store: st, Now: c.Now}), WithIdempotency(&idempotency.Store{Store: st}))
	b := sweepBoard{h: h, token: token, rec: rec, st: st, clock: c,
		sweeper: &leases.Store{Store: other, Now: func() time.Time { return before.Add(365 * 24 * time.Hour) }}}
	b.must(t, http.MethodPost, "/api/v1/initiatives", `{"slug":"aa","title":"aa"}`, http.StatusCreated, "")
	b.must(t, http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"task 1"}`, http.StatusCreated, "")
	return b
}

func (b sweepBoard) must(t *testing.T, method, path, body string, want int, key string) string {
	t.Helper()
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
		t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body)
	}
	return rec.Body.String()
}

// lease moves the clock on a second and starts a lease on aa-1: a new one (201), newer than every lease before it,
// once the last one has expired, else the renewal (200) of the one still live.
func (b sweepBoard) lease(t *testing.T) {
	t.Helper()
	b.clock.add(time.Second)
	r := httptest.NewRequest(http.MethodPost, "/api/v1/leases", strings.NewReader(`{"task":"aa-1","intent":"work"}`))
	r.Header.Set("Authorization", "Bearer "+b.token)
	r.Header.Set(ActorHeader, "codex@host")
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	b.h.ServeHTTP(rec, r)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("start a lease on aa-1 = %d %s", rec.Code, rec.Body)
	}
}

// readsLeases reports whether s is a statement that reads or writes the leases table. Only such a statement sees
// the sweeper's expiry, so a commit before any other statement splits the request's reads exactly as a commit before
// the next statement of the leases does: sweeping before each of these covers every split there is.
func readsLeases(s storetest.Statement) bool {
	return (s.Kind == storetest.Query || s.Kind == storetest.Exec) && strings.Contains(s.SQL, "leases")
}

// leaseStatements is how many statements of the leases the board's store issues while do runs.
func (b sweepBoard) leaseStatements(do func()) int {
	b.rec.Reset()
	do()
	n := 0
	for _, s := range b.rec.All() {
		if readsLeases(s) {
			n++
		}
	}
	return n
}

// sweepAt runs do with the sweeper started just before the store's statement of the leases numbered k (from 0), and
// waits briefly for its expiry to commit before that statement runs. When the request holds what the sweeper needs
// (the one SQLite writer of a unit of work, or a task row a unit locked on Postgres) the request goes on and the
// sweeper commits once the request lets it. It fails unless the sweeper expired one lease.
func (b sweepBoard) sweepAt(t *testing.T, k int, do func()) {
	t.Helper()
	var once sync.Once
	done := make(chan error, 1)
	n := 0
	b.rec.OnStatement(func(s storetest.Statement) {
		if !readsLeases(s) {
			return
		}
		if n++; n != k+1 {
			return
		}
		once.Do(func() {
			go func() {
				got, err := b.sweeper.ExpireDue(context.Background())
				if err == nil && got != 1 {
					err = fmt.Errorf("the sweeper expired %d leases, want the one live lease of aa-1", got)
				}
				done <- err
			}()
			select {
			case err := <-done:
				done <- err
			case <-time.After(50 * time.Millisecond):
			}
		})
	})
	do()
	b.rec.OnStatement(nil)
	if n <= k {
		t.Fatalf("the request read the leases in %d statements, fewer than its first run: the sweeper never started", n)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("sweeper: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the sweeper never committed")
	}
}

// TestATaskDocumentIsReadOnOneLeaseStateWhenTheSweeperCommitsMidRequestOnEveryLeg: the sweeper of another process
// commits the expiry of aa-1's live lease in the middle of the request, before each statement of the request that
// reads the leases in turn (so between every two of them). Wherever it lands, the task document judges ready, active,
// live_leases and the stranded reason against one lease state (SPEC 5.3, 6.4), on both database legs: the detail
// of the first GET and the list item of the first GET of the list (the finding's cases: the expiry committed after
// the attention was read and before the live leases were), and, of the same rule, the list filtered on ready=false,
// the count of ready tasks, the answer of a write (a patch), the answer of a write with an Idempotency-Key (a
// milestone, in a unit of work) and the answer of a move that writes nothing, in a unit. The next GET, after the
// sweeper, reports the lease stranded. Each position starts a new lease, newer than the one the last expired.
func TestATaskDocumentIsReadOnOneLeaseStateWhenTheSweeperCommitsMidRequestOnEveryLeg(t *testing.T) {
	forEachLeg(t, func(t *testing.T, _ string, dbs databases) {
		reads := []struct {
			name string
			read func(t *testing.T, b sweepBoard, k int) map[string]any
		}{
			{"first GET of the task", func(t *testing.T, b sweepBoard, _ int) map[string]any {
				return decodeBody(t, b.must(t, http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK, ""))
			}},
			{"first GET of the list", func(t *testing.T, b sweepBoard, _ int) map[string]any {
				return onlyItem(t, b.must(t, http.MethodGet, "/api/v1/tasks?limit=100", "", http.StatusOK, ""))
			}},
			{"list filtered on ready=false", func(t *testing.T, b sweepBoard, _ int) map[string]any {
				return onlyItem(t, b.must(t, http.MethodGet, "/api/v1/tasks?ready=false&limit=100", "", http.StatusOK, ""))
			}},
			{"count of ready tasks", func(t *testing.T, b sweepBoard, _ int) map[string]any {
				return decodeBody(t, b.must(t, http.MethodGet, "/api/v1/tasks/count?ready=true", "", http.StatusOK, ""))
			}},
			{"answer of a patch", func(t *testing.T, b sweepBoard, k int) map[string]any {
				return decodeBody(t, b.must(t, http.MethodPatch, "/api/v1/tasks/aa-1", fmt.Sprintf(`{"title":"renamed %d"}`, k), http.StatusOK, ""))
			}},
			{"answer of a milestone in a unit of work", func(t *testing.T, b sweepBoard, k int) map[string]any {
				return decodeBody(t, b.must(t, http.MethodPost, "/api/v1/tasks/aa-1/milestones", `{"summary":"step"}`, http.StatusOK, fmt.Sprintf("milestone-%d", k)))
			}},
			{"answer of a move in a unit of work", func(t *testing.T, b sweepBoard, k int) map[string]any {
				return decodeBody(t, b.must(t, http.MethodPost, "/api/v1/tasks/aa-1/move", `{"top":true}`, http.StatusOK, fmt.Sprintf("move-%d", k)))
			}},
		}
		for _, r := range reads {
			t.Run(r.name, func(t *testing.T) {
				t.Parallel()
				b := newSweepBoard(t, dbs)
				b.lease(t)
				n := b.leaseStatements(func() { r.read(t, b, -1) })
				if n < 2 {
					t.Fatalf("the request read the leases in %d statements: too few to sweep between", n)
				}
				for k := 0; k < n; k++ {
					t.Run(fmt.Sprintf("sweeper commits before lease statement %d of %d", k+1, n), func(t *testing.T) {
						b.lease(t)
						var doc map[string]any
						b.sweepAt(t, k, func() { doc = r.read(t, b, k) })
						if count, isCount := doc["count"]; isCount {
							if count != float64(0) {
								t.Errorf("count of ready tasks = %v, want 0: aa-1 is live or stranded, never ready", count)
							}
						} else {
							sameLeaseState(t, r.name, doc)
						}
						again := decodeBody(t, b.must(t, http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK, ""))
						if !sameLeaseState(t, "the next GET", again) {
							t.Errorf("the next GET, after the sweeper, did not report the lease stranded: %v", again)
						}
					})
				}
			})
		}
	})
}

// TestSettledReadsAgainUntilTheLeasesOfTheTaskHoldStillAndRejectsExhaustion: inside a unit of work on Postgres, a
// read during which the lease of aa-1 changes is discarded and read again, until a read leaves it as it found it; its
// answer is only ever such a read. When the lease changes during every one of settleReads reads (or more than that)
// settled fails with errTaskUnsettled and answers no document: exhaustion is never answered with the last read.
// Outside a unit the read runs once, whatever changes, since its snapshot reads one state; so it does inside a unit
// on SQLite, which holds the one write lock from its start, so no other writer commits during it
// (store.UnitReadsOneState, TestAUnitReadsOneStateOnSQLiteAndTheLatestCommitOnPostgres in internal/store); and an
// error of the read is settled's, on both.
func TestSettledReadsAgainUntilTheLeasesOfTheTaskHoldStillAndRejectsExhaustion(t *testing.T) {
	forEachLeg(t, func(t *testing.T, leg string, dbs databases) {
		b := newSweepBoard(t, dbs)
		b.lease(t)
		id, _ := decodeBody(t, b.must(t, http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK, ""))["id"].(string)
		o := taskOps{tasks: &tasks.Store{Store: b.st, Now: b.clock.Now}, leases: &leases.Store{Store: b.st, Now: b.clock.Now}}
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
		for _, c := range []struct {
			changes, wantReads int
			answers            bool
		}{{0, 1, true}, {1, 2, true}, {2, 3, true}, {settleReads - 1, settleReads, true},
			{settleReads, settleReads, false}, {settleReads + 1, settleReads, false}, {10, settleReads, false}} {
			uctx, unit, err := b.st.BeginUnit(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			reads := 0
			doc, err := o.settled(uctx, id, reading(c.changes, &reads))
			_ = unit.Rollback()
			if leg == "sqlite" {
				// a SQLite unit reads one state: the read runs once and is answered, whatever it changed
				c.wantReads, c.answers = 1, true
			}
			switch {
			case c.answers && (err != nil || doc.Title != fmt.Sprint(c.wantReads)):
				t.Errorf("a unit whose lease changes during %d reads answered %q (%v), want read %d, the first that held still",
					c.changes, doc.Title, err, c.wantReads)
			case !c.answers && (!errors.Is(err, errTaskUnsettled) || doc.Title != ""):
				t.Errorf("a unit whose lease changes during %d reads answered %q (%v), want no document and errTaskUnsettled",
					c.changes, doc.Title, err)
			}
			if reads != c.wantReads {
				t.Errorf("a unit whose lease changes during %d reads read %d times, want %d", c.changes, reads, c.wantReads)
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
