package store_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/asks"
	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/checkin"
	"github.com/n-orlov/village-hall/internal/domain"
	"github.com/n-orlov/village-hall/internal/initiatives"
	"github.com/n-orlov/village-hall/internal/leases"
	"github.com/n-orlov/village-hall/internal/store/storetest"
	"github.com/n-orlov/village-hall/internal/tasks"
)

// Overlapping lease-touching writes, in the instants a lease falls due between. Task aa-1 holds the 60 s lease of h1,
// aa-2 the 120 s lease of h2, and aa-3 and aa-4 the hour-long leases of h3; aa-5 holds none. The first write of a pair
// runs at overlapT1, a second after the lease on aa-1 ran out, and is held by a seam (a recorder hook that waits) just
// before its first write to a lease of a task it holds, or, when it writes none, just before it commits. The second
// write starts at overlapT2, after the lease on aa-2 ran out as well, and the seam is released once the second write
// has finished or waits for a lock. Both must commit within 10 s with no error (a lock cycle is 40P01), and right after
// them, with nothing else run, the database must be as the two writes run one after the other leave it: that is each
// row's outcome. A due lease of a task neither write holds is left to the expiry, so it is still stored live then.

var (
	overlapT1 = leaseT0.Add(61 * time.Second)
	overlapT2 = leaseT0.Add(121 * time.Second)
)

// overlapWorld is a leaseWorld whose store is recorded.
type overlapWorld struct {
	*leaseWorld
	rec *storetest.Recorder
	ids map[string]string // task ref -> lease row id
}

func newOverlapWorld(t *testing.T) *overlapWorld {
	t.Helper()
	st, rec, err := storetest.Open(newPostgresDatabase(t))
	mustOK(t, err)
	t.Cleanup(func() { _ = st.Close() })
	w := &overlapWorld{leaseWorld: &leaseWorld{t: t, st: st, leases: map[string]string{}}, rec: rec, ids: map[string]string{}}
	ctx := context.Background()
	at := func() time.Time { return leaseT0 }
	_, err = (initiatives.Store{Store: st, Now: at}).Create(ctx, leaseShared, "key:x", initiatives.New{Slug: "aa", Title: "I"})
	mustOK(t, err)
	for i := 0; i < 5; i++ {
		_, err = (tasks.Store{Store: st, Now: at}).Create(ctx, leaseShared, "key:x", tasks.New{Initiative: "aa", Title: "t"})
		mustOK(t, err)
	}
	_, err = st.Writer().ExecContext(ctx, `UPDATE tasks SET backlog_rank = seq`)
	mustOK(t, err)
	for _, l := range []struct {
		task, holder string
		ttl          int64
	}{{"aa-1", "h1", 60}, {"aa-2", "h2", 120}, {"aa-3", "h3", 3600}, {"aa-4", "h3", 3600}} {
		ttl := l.ttl
		res, err := (leases.Store{Store: st, Now: at}).Start(ctx, overlapHolder(l.holder), "key:x", leases.Start{Task: l.task, Intent: "work", TTL: &ttl})
		mustOK(t, err)
		w.leases[l.task], w.ids[l.task] = res.Lease.Ref, res.Lease.ID
	}
	return w
}

func overlapHolder(h string) audit.Actor { return audit.Actor{Handle: h + "@host"} }

func (w *overlapWorld) tasksAt(at time.Time) tasks.Store {
	return tasks.Store{Store: w.st, Now: func() time.Time { return at }}
}

func (w *overlapWorld) leasesAt(at time.Time) leases.Store {
	return leases.Store{Store: w.st, Now: func() time.Time { return at }}
}

// outcome is the state a pair leaves: the status of every task, the stored state of each lease by task, and the
// events of each type the pair appended.
type outcome struct {
	statuses                         map[string]string
	leases                           map[string]string
	expired, acked, ended, taskClose int
}

// statusesOf names the status of aa-1 to aa-5, in that order.
func statusesOf(s ...string) map[string]string {
	out := map[string]string{}
	for i, st := range s {
		out[fmt.Sprintf("aa-%d", i+1)] = st
	}
	return out
}

func (w *overlapWorld) outcomeSince(before leaseEvents) outcome {
	w.t.Helper()
	ctx := context.Background()
	out := outcome{statuses: map[string]string{}, leases: map[string]string{}}
	rows, err := w.st.Reader().QueryContext(ctx, `SELECT seq, status FROM tasks ORDER BY seq`)
	mustOK(w.t, err)
	for rows.Next() {
		var seq int
		var status string
		mustOK(w.t, rows.Scan(&seq, &status))
		out.statuses[fmt.Sprintf("aa-%d", seq)] = status
	}
	mustOK(w.t, rows.Err())
	mustOK(w.t, rows.Close())
	rows, err = w.st.Reader().QueryContext(ctx, `SELECT t.seq, l.state FROM leases l JOIN tasks t ON t.id = l.task_id ORDER BY t.seq`)
	mustOK(w.t, err)
	for rows.Next() {
		var seq int
		var state string
		mustOK(w.t, rows.Scan(&seq, &state))
		ref := fmt.Sprintf("aa-%d", seq)
		if _, twice := out.leases[ref]; twice {
			w.t.Fatalf("task %s holds a second lease", ref)
		}
		out.leases[ref] = state
	}
	mustOK(w.t, rows.Err())
	mustOK(w.t, rows.Close())
	got := leaseEventCounts(w.t, w.st)
	delta := func(typ string) int { return got.byType[typ] - before.byType[typ] }
	out.expired, out.acked, out.ended, out.taskClose = delta(leases.EventExpired), delta(leases.EventAcked), delta(leases.EventEnded), delta(tasks.EventClosed)
	return out
}

// overlapPair is one ordered pair of writes. seam is where the first is held: "own lease" is just before its write
// that ends the lease on aa-2, "commit" just before it commits. wantOrder is the order of the tasks by rank, when
// the pair moves one.
type overlapPair struct {
	name      string
	seam      string
	first     func(w *overlapWorld) error
	second    func(w *overlapWorld) error
	want      outcome
	wantOrder string
	// holdsExpiry is set for the pair whose first write is the background expiry, held after it marked a lease expired.
	holdsExpiry bool
}

func closeAA2(w *overlapWorld) error {
	_, err := w.tasksAt(overlapT1).Close(context.Background(), audit.Actor{Handle: "first@host"}, "key:first", "aa-2", "dropped")
	return err
}

func overlapPairs() []overlapPair {
	hour := int64(3600)
	ctx := context.Background()
	second := audit.Actor{Handle: "second@host"}
	h3 := overlapHolder("h3")
	live, expired, ended := domain.LeaseLive, domain.LeaseExpired, domain.LeaseEnded
	open, closed := "open", "closed"
	return []overlapPair{
		{name: "close and close", seam: "own lease", first: closeAA2,
			second: func(w *overlapWorld) error {
				_, err := w.tasksAt(overlapT2).Close(ctx, second, "key:second", "aa-1", "dropped")
				return err
			},
			want: outcome{statuses: statusesOf(closed, closed, open, open, open), leases: map[string]string{"aa-1": expired, "aa-2": ended, "aa-3": live, "aa-4": live},
				expired: 1, acked: 1, ended: 1, taskClose: 2}},
		{name: "close and forced initiative close", seam: "own lease", first: closeAA2,
			second: func(w *overlapWorld) error {
				_, err := w.tasksAt(overlapT2).CloseInitiative(ctx, second, "key:second", "aa", true)
				return err
			},
			want: outcome{statuses: statusesOf(closed, closed, closed, closed, closed), leases: map[string]string{"aa-1": expired, "aa-2": ended, "aa-3": ended, "aa-4": ended},
				expired: 1, acked: 1, ended: 3, taskClose: 5}},
		{name: "close and manual ack", seam: "own lease", first: closeAA2,
			second: func(w *overlapWorld) error {
				_, err := w.leasesAt(overlapT2).Ack(ctx, second, "key:second", w.leases["aa-1"])
				return err
			},
			want: outcome{statuses: statusesOf(open, closed, open, open, open), leases: map[string]string{"aa-1": expired, "aa-2": ended, "aa-3": live, "aa-4": live},
				expired: 1, acked: 1, ended: 1, taskClose: 1}},
		{name: "close and lease end", seam: "own lease", first: closeAA2,
			second: func(w *overlapWorld) error {
				_, err := w.leasesAt(overlapT2).End(ctx, h3, "key:second", w.leases["aa-3"], "")
				return err
			},
			want: outcome{statuses: statusesOf(open, closed, open, open, open), leases: map[string]string{"aa-1": live, "aa-2": ended, "aa-3": ended, "aa-4": live},
				ended: 2, taskClose: 1}},
		{name: "close and lease renew", seam: "own lease", first: closeAA2,
			second: func(w *overlapWorld) error {
				_, err := w.leasesAt(overlapT2).Renew(ctx, h3, "key:second", w.leases["aa-3"], leases.Renew{})
				return err
			},
			want: outcome{statuses: statusesOf(open, closed, open, open, open), leases: map[string]string{"aa-1": live, "aa-2": ended, "aa-3": live, "aa-4": live},
				ended: 1, taskClose: 1}},
		{name: "close and progress ping over two leases", seam: "own lease", first: closeAA2,
			second: func(w *overlapWorld) error {
				_, err := w.checkinAt(overlapT2).Ping(ctx, h3, "key:second", checkin.PingRequest{Progress: progress("halfway")})
				return err
			},
			want: outcome{statuses: statusesOf(open, closed, open, open, open), leases: map[string]string{"aa-1": live, "aa-2": ended, "aa-3": live, "aa-4": live},
				ended: 1, taskClose: 1}},
		{name: "close and block", seam: "own lease", first: closeAA2,
			second: func(w *overlapWorld) error {
				_, err := w.checkinAt(overlapT2).Block(ctx, h3, "key:second", asks.New{Task: "aa-3", Question: "which way?", LeaseAction: domain.LeaseActionStop})
				return err
			},
			want: outcome{statuses: statusesOf(open, closed, open, open, open), leases: map[string]string{"aa-1": live, "aa-2": ended, "aa-3": ended, "aa-4": live},
				ended: 2, taskClose: 1}},
		{name: "close and a lease start on another task", seam: "own lease", first: closeAA2,
			second: func(w *overlapWorld) error {
				_, err := w.leasesAt(overlapT2).Start(ctx, overlapHolder("h5"), "key:second", leases.Start{Task: "aa-5", Intent: "work", TTL: &hour})
				return err
			},
			want: outcome{statuses: statusesOf(open, closed, open, open, open), leases: map[string]string{"aa-1": live, "aa-2": ended, "aa-3": live, "aa-4": live, "aa-5": live},
				ended: 1, taskClose: 1}},
		{name: "renumbering move and close", seam: "commit",
			first: func(w *overlapWorld) error {
				_, err := w.tasksAt(overlapT1).Move(ctx, audit.Actor{Handle: "first@host"}, "key:first", "aa-3", tasks.Move{Position: tasks.PositionAfter, Anchor: "aa-1"})
				return err
			},
			second: func(w *overlapWorld) error {
				_, err := w.tasksAt(overlapT2).Close(ctx, second, "key:second", "aa-1", "dropped")
				return err
			},
			want: outcome{statuses: statusesOf(closed, open, open, open, open), leases: map[string]string{"aa-1": expired, "aa-2": live, "aa-3": live, "aa-4": live},
				expired: 1, acked: 1, taskClose: 1},
			wantOrder: "aa-1 aa-3 aa-2 aa-4 aa-5"},
		{name: "background ExpireDue and close", seam: "commit", holdsExpiry: true,
			first: func(w *overlapWorld) error {
				_, err := w.leasesAt(overlapT1).ExpireDue(ctx)
				return err
			},
			second: func(w *overlapWorld) error {
				_, err := w.tasksAt(overlapT2).Close(ctx, second, "key:second", "aa-1", "dropped")
				return err
			},
			want: outcome{statuses: statusesOf(closed, open, open, open, open), leases: map[string]string{"aa-1": expired, "aa-2": live, "aa-3": live, "aa-4": live},
				expired: 1, acked: 1, taskClose: 1}},
	}
}

// holdFirst arms the seam on the recorder: the first statement that is the pair's seam waits until release is closed
// (paused is closed when it waits). It reports, through the returned func, whether a lease was marked expired before
// the seam, for the pair that holds an expiry.
func (w *overlapWorld) holdFirst(seam string) (paused, release chan struct{}, markedExpired func() bool) {
	paused, release = make(chan struct{}), make(chan struct{})
	var once sync.Once
	var mu sync.Mutex
	expiredFirst := false
	own := w.ids["aa-2"]
	w.rec.OnStatement(func(s storetest.Statement) {
		switch {
		case s.Kind == storetest.Exec && strings.Contains(s.SQL, "UPDATE leases SET state = 'expired'"):
			mu.Lock()
			expiredFirst = true
			mu.Unlock()
		case seam == "own lease" && s.Kind == storetest.Exec && strings.Contains(s.SQL, "UPDATE leases SET state = 'ended'") && strings.Contains(fmt.Sprint(s.Args), own),
			seam == "commit" && s.Kind == storetest.Commit:
			once.Do(func() {
				close(paused)
				<-release
			})
		}
	})
	return paused, release, func() bool { mu.Lock(); defer mu.Unlock(); return expiredFirst }
}

// TestOverlappingLeaseWritesAcrossExpiryDeadlinesCommit runs the ten ordered pairs of overlapPairs, each on a fresh
// PostgreSQL database.
func TestOverlappingLeaseWritesAcrossExpiryDeadlinesCommit(t *testing.T) {
	withPostgresOn(t, func(t *testing.T) {
		for _, p := range overlapPairs() {
			t.Run(p.name, func(t *testing.T) {
				w := newOverlapWorld(t)
				before := leaseEventCounts(t, w.st)
				paused, release, markedExpired := w.holdFirst(p.seam)
				var unblock sync.Once
				releaseHold := func() { unblock.Do(func() { close(release) }) }
				defer releaseHold()
				defer w.rec.OnStatement(nil)
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()

				first := goRun(func() error { return p.first(w) })
				select {
				case <-paused:
				case err := <-first:
					t.Fatalf("the first write ended before its seam: %v", err)
				case <-ctx.Done():
					t.Fatal("the first write never reached its seam")
				}
				if p.holdsExpiry && !markedExpired() {
					t.Fatal("the expiry reached its commit without marking a lease expired")
				}
				second := goRun(func() error { return p.second(w) })
				var secondErr error
				secondDone := false
			wait:
				for ctx.Err() == nil {
					select {
					case secondErr = <-second:
						secondDone = true
						break wait
					default:
					}
					var waiting int
					mustOK(t, w.st.Reader().QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity
						WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting))
					if waiting > 0 {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				releaseHold()
				if !secondDone {
					secondErr = awaitErr(ctx, second)
				}
				if secondErr != nil {
					t.Errorf("the second write: %v", secondErr)
				}
				if err := awaitErr(ctx, first); err != nil {
					t.Errorf("the first write: %v", err)
				}
				if ctx.Err() != nil {
					t.Fatalf("the two writes did not both finish within 10 s: %v", ctx.Err())
				}
				got := w.outcomeSince(before)
				if !reflect.DeepEqual(got, p.want) {
					t.Errorf("outcome %+v, want %+v", got, p.want)
				}
				if p.wantOrder != "" {
					if o := w.order(); o != p.wantOrder {
						t.Errorf("order %q, want %q", o, p.wantOrder)
					}
				}

				// The row is the serial outcome: the same two writes, one after the other on a fresh database, leave it.
				serial := newOverlapWorld(t)
				serialBefore := leaseEventCounts(t, serial.st)
				mustOK(t, p.first(serial))
				mustOK(t, p.second(serial))
				if got := serial.outcomeSince(serialBefore); !reflect.DeepEqual(got, p.want) {
					t.Errorf("serial outcome %+v, want %+v", got, p.want)
				}
			})
		}
	})
}
