package store_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/asks"
	"github.com/n-orlov/village-hall/internal/attention"
	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/checkin"
	"github.com/n-orlov/village-hall/internal/cursors"
	"github.com/n-orlov/village-hall/internal/domain"
	"github.com/n-orlov/village-hall/internal/initiatives"
	"github.com/n-orlov/village-hall/internal/leases"
	"github.com/n-orlov/village-hall/internal/notes"
	"github.com/n-orlov/village-hall/internal/store"
	"github.com/n-orlov/village-hall/internal/tasks"
)

// The lease lock-order tests are the lease side of internal/tasks/lockorder_test.go: a lease write (a ping, a start,
// a renewal, a block, a finish) and a move that renumbers the whole initiative share one actor row, on Postgres. One of
// them is paused just before its actor upsert by a trigger on actors that waits on an advisory lock the test holds, so
// the paused write holds every row it takes before the actor and none after. A write that took the actor before a task
// row it still needed would then wait on the paused move's task row while the move waits on the actor: a lock cycle,
// which Postgres ends by failing one of them.

const leaseLockGate = 4343

var (
	leaseT0     = time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	leasePaused = leaseT0.Add(10 * time.Minute)
	leaseFree   = leaseT0.Add(20 * time.Minute)
	leaseShared = audit.Actor{Handle: "shared@host"}
)

// leaseWorld is one Postgres database: initiative aa with aa-1 to aa-4 ranked 1 to 4 (so moving aa-3 after aa-1
// renumbers every task), leaseShared holding a one-hour lease on each task of held, and the pause trigger armed for
// the instant leasePaused.
type leaseWorld struct {
	t      *testing.T
	st     *store.Store
	leases map[string]string // task ref -> lease ref
}

func newLeaseWorld(t *testing.T, held ...string) *leaseWorld {
	t.Helper()
	st, err := store.Open(newPostgresDatabase(t))
	mustOK(t, err)
	t.Cleanup(func() { _ = st.Close() })
	w := &leaseWorld{t: t, st: st, leases: map[string]string{}}
	ctx := context.Background()
	at := func() time.Time { return leaseT0 }
	_, err = (initiatives.Store{Store: st, Now: at}).Create(ctx, leaseShared, "key:x", initiatives.New{Slug: "aa", Title: "I"})
	mustOK(t, err)
	for i := 0; i < 4; i++ {
		_, err = (tasks.Store{Store: st, Now: at}).Create(ctx, leaseShared, "key:x", tasks.New{Initiative: "aa", Title: "t"})
		mustOK(t, err)
	}
	_, err = st.Writer().ExecContext(ctx, `UPDATE tasks SET backlog_rank = seq`)
	mustOK(t, err)
	hour := int64(3600)
	for _, ref := range held {
		res, err := (leases.Store{Store: st, Now: at}).Start(ctx, leaseShared, "key:x", leases.Start{Task: ref, Intent: "work", TTL: &hour})
		mustOK(t, err)
		w.leases[ref] = res.Lease.Ref
	}
	for _, q := range []string{
		fmt.Sprintf(`CREATE FUNCTION vh_pause() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_advisory_xact_lock(%d); RETURN NEW; END $$`, leaseLockGate),
		fmt.Sprintf(`CREATE TRIGGER vh_pause BEFORE INSERT ON actors FOR EACH ROW WHEN (NEW.last_seen_at = %d) EXECUTE FUNCTION vh_pause()`, store.EncodeTime(leasePaused)),
	} {
		_, err = st.Writer().ExecContext(ctx, q)
		mustOK(t, err)
	}
	return w
}

// checkinAt is the composite check-in store over the world whose every clock reads at.
func (w *leaseWorld) checkinAt(at time.Time) checkin.Store {
	now := func() time.Time { return at }
	return checkin.Store{
		Leases: &leases.Store{Store: w.st, Now: now}, Asks: &asks.Store{Store: w.st, Now: now}, Notes: &notes.Store{Store: w.st, Now: now},
		Cursors: &cursors.Store{Store: w.st, Now: now}, Attention: &attention.Store{Store: w.st, Now: now},
		Tasks: &tasks.Store{Store: w.st, Now: now}, Now: now,
	}
}

// move moves aa-3 after aa-1 as leaseShared at the instant at, which renumbers every task of aa.
func (w *leaseWorld) move(at time.Time) error {
	_, err := (tasks.Store{Store: w.st, Now: func() time.Time { return at }}).Move(context.Background(), leaseShared, "key:m", "aa-3",
		tasks.Move{Position: tasks.PositionAfter, Anchor: "aa-1"})
	return err
}

// holdGate takes the advisory lock the trigger waits on, in a transaction the returned release commits.
func (w *leaseWorld) holdGate() (release func()) {
	w.t.Helper()
	tx, err := w.st.Writer().BeginTx(context.Background(), nil)
	mustOK(w.t, err)
	w.t.Cleanup(func() { _ = tx.Rollback() })
	_, err = tx.ExecContext(context.Background(), fmt.Sprintf(`SELECT pg_advisory_xact_lock(%d)`, leaseLockGate))
	mustOK(w.t, err)
	return func() { mustOK(w.t, tx.Commit()) }
}

// waitFor polls until n lock requests wait.
func (w *leaseWorld) waitFor(n int, what string) {
	w.t.Helper()
	got := 0
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		mustOK(w.t, w.st.Reader().QueryRowContext(context.Background(), `SELECT count(*) FROM pg_locks WHERE NOT granted`).Scan(&got))
		if got >= n {
			return
		}
	}
	w.t.Fatalf("%s never waited (%d lock requests waiting, want %d)", what, got, n)
}

func (w *leaseWorld) events() map[string]int {
	w.t.Helper()
	rows, err := w.st.Reader().QueryContext(context.Background(), `SELECT type, count(*) FROM events GROUP BY type`)
	mustOK(w.t, err)
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var typ string
		var n int
		mustOK(w.t, rows.Scan(&typ, &n))
		out[typ] = n
	}
	return out
}

func (w *leaseWorld) order() string {
	w.t.Helper()
	rows, err := w.st.Reader().QueryContext(context.Background(), `SELECT seq FROM tasks ORDER BY backlog_rank, seq`)
	mustOK(w.t, err)
	defer func() { _ = rows.Close() }()
	var refs []string
	for rows.Next() {
		var seq int
		mustOK(w.t, rows.Scan(&seq))
		refs = append(refs, fmt.Sprintf("aa-%d", seq))
	}
	return strings.Join(refs, " ")
}

func (w *leaseWorld) lease(task string) leases.Lease {
	w.t.Helper()
	l, err := (leases.Store{Store: w.st, Now: func() time.Time { return leaseFree }}).Get(context.Background(), w.leases[task])
	mustOK(w.t, err)
	return l
}

// leaseWrite is one real lease write as leaseShared, the leases it holds before it runs, the events it appends, and
// what it leaves behind on the leases it touched.
type leaseWrite struct {
	name   string
	held   []string
	events map[string]int
	do     func(w *leaseWorld, at time.Time) error
	check  func(w *leaseWorld, at time.Time)
}

func progress(s string) *string { return &s }

// renewedAt checks that the lease on each task was renewed at the instant at.
func renewedAt(refs ...string) func(w *leaseWorld, at time.Time) {
	return func(w *leaseWorld, at time.Time) {
		for _, ref := range refs {
			if l := w.lease(ref); !l.RenewedAt.Equal(at) || l.State != domain.LeaseLive {
				w.t.Errorf("lease on %s: %s, renewed at %v, want live and renewed at %v", ref, l.State, l.RenewedAt, at)
			}
		}
	}
}

// endedAt checks that the lease on the task was ended.
func endedAt(ref string) func(w *leaseWorld, at time.Time) {
	return func(w *leaseWorld, _ time.Time) {
		if l := w.lease(ref); l.State != domain.LeaseEnded {
			w.t.Errorf("lease on %s is %s, want ended", ref, l.State)
		}
	}
}

func leaseWrites() []leaseWrite {
	hour := int64(3600)
	return []leaseWrite{
		{"ping with progress", []string{"aa-2"}, map[string]int{leases.EventRenewed: 1, tasks.EventMilestone: 1},
			func(w *leaseWorld, at time.Time) error {
				_, err := w.checkinAt(at).Ping(context.Background(), leaseShared, "key:p", checkin.PingRequest{Progress: progress("halfway")})
				return err
			}, renewedAt("aa-2")},
		{"ping without progress", []string{"aa-2"}, map[string]int{leases.EventRenewed: 1},
			func(w *leaseWorld, at time.Time) error {
				_, err := w.checkinAt(at).Ping(context.Background(), leaseShared, "key:p", checkin.PingRequest{})
				return err
			}, renewedAt("aa-2")},
		{"ping with progress on two leases", []string{"aa-4", "aa-2"}, map[string]int{leases.EventRenewed: 2, tasks.EventMilestone: 2},
			func(w *leaseWorld, at time.Time) error {
				_, err := w.checkinAt(at).Ping(context.Background(), leaseShared, "key:p", checkin.PingRequest{Progress: progress("halfway")})
				return err
			}, renewedAt("aa-2", "aa-4")},
		{"renew a lease", []string{"aa-2"}, map[string]int{leases.EventRenewed: 1},
			func(w *leaseWorld, at time.Time) error {
				_, err := w.checkinAt(at).Leases.Renew(context.Background(), leaseShared, "key:r", w.leases["aa-2"], leases.Renew{})
				return err
			}, renewedAt("aa-2")},
		{"start a lease", nil, map[string]int{leases.EventStarted: 1},
			func(w *leaseWorld, at time.Time) error {
				_, err := w.checkinAt(at).Leases.Start(context.Background(), leaseShared, "key:s", leases.Start{Task: "aa-2", Intent: "work", TTL: &hour})
				return err
			}, func(*leaseWorld, time.Time) {}},
		{"block on an ask and stop the lease", []string{"aa-2"}, map[string]int{asks.EventRaised: 1, leases.EventEnded: 1},
			func(w *leaseWorld, at time.Time) error {
				_, err := w.checkinAt(at).Block(context.Background(), leaseShared, "key:b",
					asks.New{Task: "aa-2", Question: "which way?", LeaseAction: domain.LeaseActionStop})
				return err
			}, endedAt("aa-2")},
		{"finish the lease with a note", []string{"aa-2"}, map[string]int{leases.EventEnded: 1, notes.EventPosted: 1},
			func(w *leaseWorld, at time.Time) error {
				_, err := w.checkinAt(at).Finish(context.Background(), leaseShared, "key:f", checkin.FinishRequest{Task: "aa-2", Outcome: "stopped here"})
				return err
			}, endedAt("aa-2")},
	}
}

// awaitDone waits for the write to end and fails the test on its error (a lock cycle among them).
func awaitDone(t *testing.T, name string, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("%s did not finish: it waits on the other write", name)
	}
}

func goRun(f func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- f() }()
	return done
}

// assertBoth: the order is the move's, exactly one task_moved event and the write's own events were appended since
// before, and the write left its leases as it should.
func assertBoth(w *leaseWorld, before map[string]int, lw leaseWrite, writeAt time.Time) {
	w.t.Helper()
	want := map[string]int{tasks.EventMoved: 1}
	for typ, n := range lw.events {
		want[typ] = n
	}
	got := w.events()
	for typ := range mergeKeys(got, want) {
		if d := got[typ] - before[typ]; d != want[typ] {
			w.t.Errorf("events of type %s: %d appended, want %d", typ, d, want[typ])
		}
	}
	if o := w.order(); o != "aa-1 aa-3 aa-2 aa-4" {
		w.t.Errorf("final order %q, want aa-1 aa-3 aa-2 aa-4", o)
	}
	lw.check(w, writeAt)
}

func mergeKeys(a, b map[string]int) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

// TestALeaseWriteHoldingItsTaskRowAndARenumberingMoveSharingItsActorBothCommitOnPostgres: the lease write is paused
// before its actor upsert, holding its task rows (and, for a ping on two tasks, the initiative), and the renumbering
// move queues on them before it reaches the actor. Both commit.
func TestALeaseWriteHoldingItsTaskRowAndARenumberingMoveSharingItsActorBothCommitOnPostgres(t *testing.T) {
	withPostgresOn(t, func(t *testing.T) {
		for _, lw := range leaseWrites() {
			t.Run(lw.name, func(t *testing.T) {
				w := newLeaseWorld(t, lw.held...)
				before := w.events()
				release := w.holdGate()
				writer := goRun(func() error { return lw.do(w, leasePaused) })
				w.waitFor(1, "the lease write")
				mover := goRun(func() error { return w.move(leaseFree) })
				w.waitFor(2, "the move")
				release()
				awaitDone(t, "the lease write", writer)
				awaitDone(t, "the move", mover)
				assertBoth(w, before, lw, leasePaused)
			})
		}
	})
}

// TestARenumberingMoveHoldingEveryTaskRowAndALeaseWriteSharingItsActorBothCommitOnPostgres is the other order: the
// move holds the initiative and every task row and is paused before the actor, and the lease write must queue on its
// task row without having taken the actor (a ping that upserted the actor first and then waited for its task row was
// the deadlock). Both commit.
func TestARenumberingMoveHoldingEveryTaskRowAndALeaseWriteSharingItsActorBothCommitOnPostgres(t *testing.T) {
	withPostgresOn(t, func(t *testing.T) {
		for _, lw := range leaseWrites() {
			t.Run(lw.name, func(t *testing.T) {
				w := newLeaseWorld(t, lw.held...)
				before := w.events()
				release := w.holdGate()
				mover := goRun(func() error { return w.move(leasePaused) })
				w.waitFor(1, "the move")
				writer := goRun(func() error { return lw.do(w, leaseFree) })
				w.waitFor(2, "the lease write")
				release()
				awaitDone(t, "the move", mover)
				awaitDone(t, "the lease write", writer)
				assertBoth(w, before, lw, leaseFree)
			})
		}
	})
}

// TestAPingOnTwoLeasesAndAMoveThatRenumbersInAnotherOrderBothCommitOnPostgres: the move takes aa-4, the task it
// moves, and then renumbers the initiative in rank order from aa-1; it is paused on aa-1's new rank, holding aa-4. A
// ping holding leases on aa-2 and aa-4 that took aa-2 and then waited for aa-4 would hold the row the move needs next
// while waiting for one the move holds. The ping takes the initiative's row before its task rows, so it queues behind
// the move instead, and both commit.
func TestAPingOnTwoLeasesAndAMoveThatRenumbersInAnotherOrderBothCommitOnPostgres(t *testing.T) {
	withPostgresOn(t, func(t *testing.T) {
		w := newLeaseWorld(t, "aa-2", "aa-4")
		ctx := context.Background()
		_, err := w.st.Writer().ExecContext(ctx, `CREATE TRIGGER vh_pause_rank BEFORE UPDATE ON tasks FOR EACH ROW
			WHEN (NEW.seq = 1 AND OLD.backlog_rank <> NEW.backlog_rank) EXECUTE FUNCTION vh_pause()`)
		mustOK(t, err)
		before := w.events()
		release := w.holdGate()
		mover := goRun(func() error {
			_, err := (tasks.Store{Store: w.st, Now: func() time.Time { return leaseFree }}).Move(ctx, leaseShared, "key:m", "aa-4",
				tasks.Move{Position: tasks.PositionAfter, Anchor: "aa-1"})
			return err
		})
		w.waitFor(1, "the move")
		pinger := goRun(func() error {
			_, err := w.checkinAt(leaseFree).Ping(ctx, leaseShared, "key:p", checkin.PingRequest{Progress: progress("halfway")})
			return err
		})
		w.waitFor(2, "the ping")
		release()
		awaitDone(t, "the move", mover)
		awaitDone(t, "the ping", pinger)
		got := w.events()
		for typ, want := range map[string]int{tasks.EventMoved: 1, leases.EventRenewed: 2, tasks.EventMilestone: 2} {
			if d := got[typ] - before[typ]; d != want {
				t.Errorf("events of type %s: %d appended, want %d", typ, d, want)
			}
		}
		if o := w.order(); o != "aa-1 aa-4 aa-2 aa-3" {
			t.Errorf("final order %q, want aa-1 aa-4 aa-2 aa-3", o)
		}
		renewedAt("aa-2", "aa-4")(w, leaseFree)
	})
}

// TestAnInitiativeEditAndARenumberingMoveSharingItsActorBothCommitOnPostgres: an initiative edit takes the initiative's
// row before the actor row, as the move does, so whichever of them is paused before its actor upsert, the other queues
// on the initiative's row without holding the actor (an edit that upserted the actor and then updated the initiative
// row the paused move holds was a lock cycle). Both commit.
func TestAnInitiativeEditAndARenumberingMoveSharingItsActorBothCommitOnPostgres(t *testing.T) {
	withPostgresOn(t, func(t *testing.T) {
		for _, movePaused := range []bool{false, true} {
			t.Run(fmt.Sprintf("move paused %v", movePaused), func(t *testing.T) {
				w := newLeaseWorld(t)
				before := w.events()
				moveAt, editAt := leaseFree, leasePaused
				if movePaused {
					moveAt, editAt = leasePaused, leaseFree
				}
				edit := func() error {
					_, err := (initiatives.Store{Store: w.st, Now: func() time.Time { return editAt }}).Patch(context.Background(), leaseShared, "key:e", "aa",
						initiatives.Patch{Title: initiatives.Field[string]{Set: true, Value: "renamed"}})
					return err
				}
				release := w.holdGate()
				var first, second <-chan error
				if movePaused {
					first = goRun(func() error { return w.move(moveAt) })
					w.waitFor(1, "the move")
					second = goRun(edit)
				} else {
					first = goRun(edit)
					w.waitFor(1, "the edit")
					second = goRun(func() error { return w.move(moveAt) })
				}
				w.waitFor(2, "the second write")
				release()
				awaitDone(t, "the first write", first)
				awaitDone(t, "the second write", second)
				assertBoth(w, before, leaseWrite{events: map[string]int{initiatives.EventUpdated: 1}, check: func(*leaseWorld, time.Time) {}}, editAt)
			})
		}
	})
}
