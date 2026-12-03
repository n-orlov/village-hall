package store_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/asks"
	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/checkin"
	"github.com/n-orlov/village-hall/internal/domain"
	"github.com/n-orlov/village-hall/internal/leases"
	"github.com/n-orlov/village-hall/internal/store"
	"github.com/n-orlov/village-hall/internal/tasks"
)

// The due-lease lock-order tests are the expiry side of leaselockorder_test.go. Expiring a lease that ran out writes
// its row, so the expiring transaction holds that row until it ends. A write that expired the due leases of the whole
// board held another task's lease row while it waited for a task, initiative or actor row, or for its own lease, and
// two such writes waited on each other in a lock cycle, which Postgres ends by failing one of them. A lease write now
// locks only the lease rows of the tasks whose rows it holds (and the one lease it ends or acknowledges), after every
// task, initiative and actor row it takes; the due leases of the rest are the expiry's, which skips (SKIP LOCKED) a
// lease another transaction holds and holds no task, initiative or actor row. A write that must see one lease
// expired (a close, an acknowledgement) waits for that task's or that lease's rows alone.

var leaseOther = audit.Actor{Handle: "other@host"}

// dueOn makes the lease leaseShared holds on the task with the seq run out at leaseT0 plus five minutes, before
// every instant a test writes at.
func (w *leaseWorld) dueOn(seq int) {
	w.t.Helper()
	_, err := w.st.Writer().ExecContext(context.Background(), `UPDATE leases SET expires_at = $1
		WHERE task_id = (SELECT id FROM tasks WHERE seq = $2) AND actor_id = (SELECT id FROM actors WHERE handle = $3)`,
		store.EncodeTime(leaseT0.Add(5*time.Minute)), seq, leaseShared.Handle)
	mustOK(w.t, err)
}

// startOther starts a one-hour lease of leaseOther on the task at leaseT0 and returns its ref.
func (w *leaseWorld) startOther(task string) string {
	w.t.Helper()
	hour := int64(3600)
	res, err := (leases.Store{Store: w.st, Now: func() time.Time { return leaseT0 }}).Start(context.Background(), leaseOther, "key:o",
		leases.Start{Task: task, Intent: "work", TTL: &hour})
	mustOK(w.t, err)
	return res.Lease.Ref
}

// leaseByRef reads the lease ref names, as at leaseFree.
func (w *leaseWorld) leaseByRef(ref string) leases.Lease {
	w.t.Helper()
	l, err := (leases.Store{Store: w.st, Now: func() time.Time { return leaseFree }}).Get(context.Background(), ref)
	mustOK(w.t, err)
	return l
}

// appended fails the test unless exactly the events of want were appended since before.
func (w *leaseWorld) appended(before, want map[string]int) {
	w.t.Helper()
	got := w.events()
	for typ := range mergeKeys(got, want) {
		if d := got[typ] - before[typ]; d != want[typ] {
			w.t.Errorf("events of type %s: %d appended, want %d", typ, d, want[typ])
		}
	}
}

// leftToTheExpiry asserts that no write took the due lease on the task: it is still stored live, no write expired it,
// and the expiry (the sweeper's call, ExpireDue) then expires it once, with one lease_expired.
func (w *leaseWorld) leftToTheExpiry(before map[string]int, task string) {
	w.t.Helper()
	ctx := context.Background()
	stored := func() string {
		var state string
		n, ok := domain.ParseLeaseRef(w.leases[task])
		if !ok {
			w.t.Fatalf("lease ref %q", w.leases[task])
		}
		mustOK(w.t, w.st.Reader().QueryRowContext(ctx, `SELECT state FROM leases WHERE n = $1`, n).Scan(&state))
		return state
	}
	if got := stored(); got != domain.LeaseLive {
		w.t.Errorf("the due lease on %s is stored %s after the writes, want live: a write locks no lease of a task it does not hold", task, got)
	}
	expired, err := (leases.Store{Store: w.st, Now: func() time.Time { return leaseFree }}).ExpireDue(ctx)
	mustOK(w.t, err)
	if expired != 1 || stored() != domain.LeaseExpired {
		w.t.Errorf("the expiry expired %d leases and the lease on %s is stored %s, want 1 and expired", expired, task, stored())
	}
	if d := w.events()[leases.EventExpired] - before[leases.EventExpired]; d != 1 {
		w.t.Errorf("lease_expired events appended: %d, want 1", d)
	}
}

// TestABlockAMoveAndAPingBesideADueLeaseAllCommitOnPostgres is the three-way cycle review found: a block holding its
// task row (aa-2) is paused before its actor; a move renumbering the initiative queues on that row holding the
// initiative; a ping by the same actor, whose other lease (on aa-1) ran out, queues on the initiative. A ping that
// expired aa-1's lease before it queued held that lease's row, and the released block, expiring the due leases in
// turn, waited for it: block, move and ping each waited on the next. All three commit, with one event per change.
func TestABlockAMoveAndAPingBesideADueLeaseAllCommitOnPostgres(t *testing.T) {
	withPostgresOn(t, func(t *testing.T) {
		w := newLeaseWorld(t, "aa-1", "aa-2")
		w.dueOn(1)
		before := w.events()
		release := w.holdGate()
		blocker := goRun(func() error {
			_, err := w.checkinAt(leasePaused).Block(context.Background(), leaseShared, "key:b",
				asks.New{Task: "aa-2", Question: "which way?", LeaseAction: domain.LeaseActionKeep})
			return err
		})
		w.waitFor(1, "the block")
		mover := goRun(func() error { return w.move(leaseFree) })
		w.waitFor(2, "the move")
		pinger := goRun(func() error {
			_, err := w.checkinAt(leaseFree).Ping(context.Background(), leaseShared, "key:p", checkin.PingRequest{})
			return err
		})
		w.waitFor(3, "the ping")
		release()
		awaitDone(t, "the block", blocker)
		awaitDone(t, "the move", mover)
		awaitDone(t, "the ping", pinger)
		w.appended(before, map[string]int{asks.EventRaised: 1, tasks.EventMoved: 1, leases.EventRenewed: 1})
		if o := w.order(); o != "aa-1 aa-3 aa-2 aa-4" {
			t.Errorf("final order %q, want aa-1 aa-3 aa-2 aa-4", o)
		}
		w.leftToTheExpiry(before, "aa-1")
		renewedAt("aa-2")(w, leaseFree)
	})
}

// TestALeaseWriteThatQueuesOnABlockExpiringTheDueLeasesBothCommitOnPostgres: a block that stops its lease on aa-2 is
// paused holding aa-2's row, and will expire the due lease on aa-1 before it ends its own; another actor's lease write
// on aa-2 queues on that row. A write that expired aa-1's lease before it queued (each of these did) held the row the
// block then waited for, while the block held the row it waited for. Both commit, and aa-1's lease is expired once.
func TestALeaseWriteThatQueuesOnABlockExpiringTheDueLeasesBothCommitOnPostgres(t *testing.T) {
	hour := int64(3600)
	for _, c := range []struct {
		name   string
		holds  bool
		events map[string]int
		do     func(w *leaseWorld, ref string) error
	}{
		{"another actor's ping", true, map[string]int{leases.EventRenewed: 1}, func(w *leaseWorld, _ string) error {
			_, err := w.checkinAt(leaseFree).Ping(context.Background(), leaseOther, "key:p", checkin.PingRequest{})
			return err
		}},
		{"another actor's renewal", true, map[string]int{leases.EventRenewed: 1}, func(w *leaseWorld, ref string) error {
			_, err := w.checkinAt(leaseFree).Leases.Renew(context.Background(), leaseOther, "key:r", ref, leases.Renew{})
			return err
		}},
		{"another actor's start", false, map[string]int{leases.EventStarted: 1}, func(w *leaseWorld, _ string) error {
			_, err := w.checkinAt(leaseFree).Leases.Start(context.Background(), leaseOther, "key:s", leases.Start{Task: "aa-2", Intent: "work", TTL: &hour})
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			withPostgresOn(t, func(t *testing.T) {
				w := newLeaseWorld(t, "aa-1", "aa-2")
				ref := ""
				if c.holds {
					ref = w.startOther("aa-2")
				}
				w.dueOn(1)
				before := w.events()
				release := w.holdGate()
				blocker := goRun(func() error {
					_, err := w.checkinAt(leasePaused).Block(context.Background(), leaseShared, "key:b",
						asks.New{Task: "aa-2", Question: "which way?", LeaseAction: domain.LeaseActionStop})
					return err
				})
				w.waitFor(1, "the block")
				writer := goRun(func() error { return c.do(w, ref) })
				w.waitFor(2, "the lease write")
				release()
				awaitDone(t, "the block", blocker)
				awaitDone(t, "the lease write", writer)
				want := map[string]int{asks.EventRaised: 1, leases.EventEnded: 1}
				for typ, n := range c.events {
					want[typ] += n
				}
				w.appended(before, want)
				w.leftToTheExpiry(before, "aa-1")
				endedAt("aa-2")(w, leaseFree)
			})
		})
	}
}

// TestAnExpiryInFlightNeitherStallsAnotherWriteNorHidesItsLeaseOnPostgres: an expiry is paused after it wrote the due
// lease on aa-1 expired, before its event, so it holds that row. Another actor's ping, which expires the due leases
// too, skips the row and commits while the expiry is still paused. A close of aa-1, or a manual acknowledgement of
// that lease, must see it expired, so it waits for that one lease and acknowledges it once the expiry commits: one
// lease_expired, one lease_acked.
func TestAnExpiryInFlightNeitherStallsAnotherWriteNorHidesItsLeaseOnPostgres(t *testing.T) {
	op := audit.Actor{Handle: "op@host", Operator: true}
	for _, c := range []struct {
		name   string
		events map[string]int
		do     func(w *leaseWorld) error
	}{
		{"a close of its task", map[string]int{tasks.EventClosed: 1}, func(w *leaseWorld) error {
			_, err := (tasks.Store{Store: w.st, Now: func() time.Time { return leaseFree }}).Close(context.Background(), op, "key:c", "aa-1", "dropped")
			return err
		}},
		{"a manual acknowledgement", nil, func(w *leaseWorld) error {
			_, err := (leases.Store{Store: w.st, Now: func() time.Time { return leaseFree }}).Ack(context.Background(), op, "key:a", w.leases["aa-1"])
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			withPostgresOn(t, func(t *testing.T) {
				w := newLeaseWorld(t, "aa-1")
				w.startOther("aa-2")
				w.dueOn(1)
				_, err := w.st.Writer().ExecContext(context.Background(), `CREATE TRIGGER vh_pause_expiry BEFORE INSERT ON events
					FOR EACH ROW WHEN (NEW.type = 'lease_expired') EXECUTE FUNCTION vh_pause()`)
				mustOK(t, err)
				before := w.events()
				release := w.holdGate()
				expirer := goRun(func() error {
					_, err := (leases.Store{Store: w.st, Now: func() time.Time { return leaseFree }}).ExpireDue(context.Background())
					return err
				})
				w.waitFor(1, "the expiry")
				pinger := goRun(func() error {
					_, err := w.checkinAt(leaseFree).Ping(context.Background(), leaseOther, "key:p", checkin.PingRequest{})
					return err
				})
				select {
				case err := <-pinger:
					mustOK(t, err)
				case <-time.After(10 * time.Second):
					release()
					t.Fatal("the ping waited for the lease the paused expiry holds")
				}
				writer := goRun(func() error { return c.do(w) })
				w.waitFor(2, "the "+c.name)
				release()
				awaitDone(t, "the expiry", expirer)
				awaitDone(t, c.name, writer)
				want := map[string]int{leases.EventExpired: 1, leases.EventAcked: 1, leases.EventRenewed: 1}
				for typ, n := range c.events {
					want[typ] += n
				}
				w.appended(before, want)
				l := w.leaseByRef(w.leases["aa-1"])
				if l.State != domain.LeaseExpired || l.AckedAt == nil || !l.AckedAt.Equal(leaseFree) {
					t.Errorf("the lease on aa-1: %s, acknowledged at %v, want expired and acknowledged at %v", l.State, l.AckedAt, leaseFree)
				}
			})
		})
	}
}

// TestTwoWritesMadeOnEachOthersBehalfBothCommitOnPostgres: a write made on another actor's behalf takes two actor
// rows. One made by alpha for beta is paused before beta's row, holding alpha's; one made by beta for alpha then
// starts. Took in caller order, the second held beta's row and waited for alpha's, and the first then waited for
// beta's: a lock cycle. Both writes take the two rows in handle order, so the second queues on alpha's row holding
// nothing, and both commit.
func TestTwoWritesMadeOnEachOthersBehalfBothCommitOnPostgres(t *testing.T) {
	alpha := audit.Actor{Handle: "alpha@host", OnBehalfOf: "beta@host"}
	beta := audit.Actor{Handle: "beta@host", OnBehalfOf: "alpha@host"}
	closeAs := func(w *leaseWorld, a audit.Actor, at time.Time, ref string) error {
		_, err := (tasks.Store{Store: w.st, Now: func() time.Time { return at }}).Close(context.Background(), a, "key:"+a.Handle, ref, "dropped")
		return err
	}
	for _, c := range []struct {
		name   string
		events map[string]int
		first  func(w *leaseWorld, ask string) error
	}{
		{"a close for beta beside a close for alpha", map[string]int{tasks.EventClosed: 2}, func(w *leaseWorld, _ string) error {
			return closeAs(w, alpha, leasePaused, "aa-1")
		}},
		{"a relayed answer for beta beside a close for alpha", map[string]int{tasks.EventClosed: 1, asks.EventAnswered: 1}, func(w *leaseWorld, ask string) error {
			_, err := (asks.Store{Store: w.st, Now: func() time.Time { return leasePaused }}).Answer(context.Background(), audit.Actor{Handle: alpha.Handle}, "key:a", ask,
				asks.Reply{Answer: "left", Channel: domain.ChannelRelay, OnBehalfOf: beta.Handle})
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			withPostgresOn(t, func(t *testing.T) {
				w := newLeaseWorld(t)
				ctx := context.Background()
				ask, err := (asks.Store{Store: w.st, Now: func() time.Time { return leaseT0 }}).Raise(ctx, leaseShared, "key:x", asks.New{Task: "aa-3", Question: "which way?"})
				mustOK(t, err)
				for _, h := range []string{alpha.Handle, beta.Handle} {
					_, err = w.st.Writer().ExecContext(ctx, `INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ($1, $1, 'agent', 0, 0)`, h)
					mustOK(t, err)
				}
				for _, q := range []string{`DROP TRIGGER vh_pause ON actors`, fmt.Sprintf(`CREATE TRIGGER vh_pause_beta BEFORE INSERT ON actors FOR EACH ROW
					WHEN (NEW.last_seen_at = %d AND NEW.handle = 'beta@host') EXECUTE FUNCTION vh_pause()`, store.EncodeTime(leasePaused))} {
					_, err = w.st.Writer().ExecContext(ctx, q)
					mustOK(t, err)
				}
				before := w.events()
				release := w.holdGate()
				first := goRun(func() error { return c.first(w, ask.Ref) })
				w.waitFor(1, "the write for beta")
				second := goRun(func() error { return closeAs(w, beta, leaseFree, "aa-2") })
				w.waitFor(2, "the close for alpha")
				release()
				awaitDone(t, "the write for beta", first)
				awaitDone(t, "the close for alpha", second)
				w.appended(before, c.events)
				var behalf int
				mustOK(t, w.st.Reader().QueryRowContext(ctx, `SELECT count(*) FROM events WHERE on_behalf_of IS NOT NULL`).Scan(&behalf))
				if behalf != 2 {
					t.Errorf("%d events record whom they were made for, want 2", behalf)
				}
			})
		})
	}
}
