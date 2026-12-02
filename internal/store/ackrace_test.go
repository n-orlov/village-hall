package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/initiatives"
	"github.com/n-orlov/village-hall/internal/leases"
	"github.com/n-orlov/village-hall/internal/store"
	"github.com/n-orlov/village-hall/internal/store/storetest"
	"github.com/n-orlov/village-hall/internal/tasks"
)

// ackClock is a settable clock shared by the two servers of a race.
type ackClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *ackClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *ackClock) add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// ackRace is one Postgres database with two servers on it (a and b, each with its own pools) and aa-1 with
// `leases` expired, unacknowledged leases. a's statements are recorded, so a test can run b to completion just
// before a's statement that acknowledges: a has read the leases expired and unacknowledged, b acknowledges, a writes.
type ackRace struct {
	t     *testing.T
	clock *ackClock
	rec   *storetest.Recorder
	a, b  *store.Store
	refs  []string
}

var (
	ackOp    = audit.Actor{Handle: "op@host", Operator: true}
	ackOther = audit.Actor{Handle: "codex@host"}
)

func newAckRace(t *testing.T, expired int) *ackRace {
	t.Helper()
	url := newPostgresDatabase(t)
	a, rec, err := storetest.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	b, err := store.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	r := &ackRace{t: t, clock: &ackClock{now: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)}, rec: rec, a: a, b: b}
	ctx := context.Background()
	if _, err := (initiatives.Store{Store: b, Now: r.clock.Now}).Create(ctx, ackOp, "key:x", initiatives.New{Slug: "aa", Title: "I"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.tasks(b).Create(ctx, ackOp, "key:x", tasks.New{Initiative: "aa", Title: "t"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < expired; i++ {
		r.clock.add(time.Second)
		// one actor per lease: the same actor's second start on a task renews its live lease
		res, err := r.leases(b).Start(ctx, audit.Actor{Handle: fmt.Sprintf("agent%d@host", i)}, "key:x", leases.Start{Task: "aa-1", Intent: "work", TTL: ttl60()})
		if err != nil {
			t.Fatal(err)
		}
		r.refs = append(r.refs, res.Lease.Ref)
	}
	r.clock.add(2 * time.Minute)
	if _, err := r.leases(b).ExpireDue(ctx); err != nil {
		t.Fatal(err)
	}
	return r
}

func ttl60() *int64 { v := int64(60); return &v }

func (r *ackRace) tasks(s *store.Store) tasks.Store { return tasks.Store{Store: s, Now: r.clock.Now} }
func (r *ackRace) leases(s *store.Store) leases.Store {
	return leases.Store{Store: s, Now: r.clock.Now}
}

// beforeFirstAck runs rival on b to completion, a minute later, just before the first statement a makes that
// acknowledges a lease; the winner's commit has landed when that statement runs.
func (r *ackRace) beforeFirstAck(rival func()) {
	r.t.Helper()
	var once sync.Once
	r.rec.OnStatement(func(s storetest.Statement) {
		if s.Kind != storetest.Exec || !strings.Contains(s.SQL, "UPDATE leases SET acked_at") {
			return
		}
		once.Do(func() {
			r.clock.add(time.Minute)
			done := make(chan struct{})
			go func() { defer close(done); rival() }()
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				r.t.Error("the rival acknowledgement did not complete: it waits on the writer it races")
			}
		})
	})
	r.t.Cleanup(func() { r.rec.OnStatement(nil) })
}

func (r *ackRace) lease(ref string) leases.Lease {
	r.t.Helper()
	l, err := r.leases(r.b).Get(context.Background(), ref)
	if err != nil {
		r.t.Fatal(err)
	}
	return l
}

type ackEvent struct {
	Actor   string
	RefID   string
	OnClose bool
}

func (r *ackRace) ackEvents() []ackEvent {
	r.t.Helper()
	rows, err := r.b.Reader().QueryContext(context.Background(), `SELECT a.handle, COALESCE(e.ref_id, ''), e.data FROM events e JOIN actors a ON a.id = e.actor_id WHERE e.type = 'lease_acked' ORDER BY e.n`)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []ackEvent
	for rows.Next() {
		var ev ackEvent
		var raw string
		if err := rows.Scan(&ev.Actor, &ev.RefID, &raw); err != nil {
			r.t.Fatal(err)
		}
		var data map[string]any
		if err := json.Unmarshal([]byte(raw), &data); err != nil {
			r.t.Fatal(err)
		}
		ev.OnClose = data["on_close"] == true
		out = append(out, ev)
	}
	return out
}

// wantWinner asserts the lease kept the acknowledgement of by, made at at, and that exactly its event was written.
func (r *ackRace) wantAcked(ref, by string, at time.Time) leases.Lease {
	r.t.Helper()
	l := r.lease(ref)
	if l.State != "expired" || l.AckedBy != by || l.AckedAt == nil || !l.AckedAt.Equal(at) {
		r.t.Errorf("%s = state %s acked_by %q acked_at %v, want expired, acknowledged by %q at %v", ref, l.State, l.AckedBy, l.AckedAt, by, at)
	}
	return l
}

func eventsOf(evs []ackEvent, id string) []ackEvent {
	var out []ackEvent
	for _, e := range evs {
		if e.RefID == id {
			out = append(out, e)
		}
	}
	return out
}

// withPostgresOn runs fn as the "postgres" subtest with the container started, and runs nothing on
// BOARD_DB_LEG=sqlite: a race of two writers has no SQLite case, since SQLite has one writer.
func withPostgresOn(t *testing.T, fn func(t *testing.T)) {
	t.Helper()
	if legs := legsOf(t); len(legs) == 1 && legs[0] == "sqlite" {
		return
	}
	withPostgres(t, func() { t.Run("postgres", fn) })
}

func mustOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// TestAConcurrentManualAcknowledgementThatWonKeepsItsTimestampAndActorOnPostgres: a task close, and a forced
// initiative close, have read the lease expired and unacknowledged when a manual acknowledgement commits; the close's
// own acknowledgement then changes nothing, so the winner keeps its acked_at and acked_by and is the one lease_acked
// event, without on_close.
func TestAConcurrentManualAcknowledgementThatWonKeepsItsTimestampAndActorOnPostgres(t *testing.T) {
	closes := map[string]func(r *ackRace) error{
		"task close": func(r *ackRace) error {
			_, err := r.tasks(r.a).Close(context.Background(), ackOp, "key:op", "aa-1", "dropped")
			return err
		},
		"forced initiative close": func(r *ackRace) error {
			_, err := r.tasks(r.a).CloseInitiative(context.Background(), ackOp, "key:op", "aa", true)
			return err
		},
	}
	withPostgresOn(t, func(t *testing.T) {
		for name, closeIt := range closes {
			t.Run(name, func(t *testing.T) {
				r := newAckRace(t, 1)
				var winnerAt time.Time
				r.beforeFirstAck(func() {
					got, err := r.leases(r.b).Ack(context.Background(), ackOther, "key:bob", r.refs[0])
					mustOK(t, err)
					winnerAt = *got.AckedAt
				})
				mustOK(t, closeIt(r))
				r.wantAcked(r.refs[0], "codex@host", winnerAt)
				evs := r.ackEvents()
				if len(evs) != 1 || evs[0].Actor != "codex@host" || evs[0].OnClose || evs[0].RefID != r.lease(r.refs[0]).ID {
					t.Errorf("lease_acked events = %+v, want exactly the manual winner's", evs)
				}
			})
		}
	})
}

// TestAConcurrentCloseAcknowledgementThatWonIsKeptByTheManualAcknowledgementOnPostgres: the reverse, and the same
// rule on a second lease. A manual acknowledgement has read the lease expired and unacknowledged when a task close
// commits; the manual write changes nothing, answers the lease as the close left it, and the close is the one event.
func TestAConcurrentCloseAcknowledgementThatWonIsKeptByTheManualAcknowledgementOnPostgres(t *testing.T) {
	withPostgresOn(t, func(t *testing.T) {
		r := newAckRace(t, 1)
		var closeAt time.Time
		r.beforeFirstAck(func() {
			_, err := r.tasks(r.b).Close(context.Background(), ackOp, "key:op", "aa-1", "dropped")
			mustOK(t, err)
			closeAt = r.clock.Now()
		})
		got, err := r.leases(r.a).Ack(context.Background(), ackOther, "key:bob", r.refs[0])
		mustOK(t, err)
		if got.AckedBy != "op@host" || got.AckedAt == nil || !got.AckedAt.Equal(closeAt) {
			t.Errorf("answer = acked_by %q at %v, want the close's op@host at %v", got.AckedBy, got.AckedAt, closeAt)
		}
		r.wantAcked(r.refs[0], "op@host", closeAt)
		evs := r.ackEvents()
		if len(evs) != 1 || evs[0].Actor != "op@host" || !evs[0].OnClose {
			t.Errorf("lease_acked events = %+v, want exactly the close's, with on_close", evs)
		}
	})
}

// TestACloseAcknowledgesOnlyTheLeasesStillUnacknowledgedOnPostgres: of two expired leases a task close has read, a
// manual acknowledgement takes the second before the close's first write. The close acknowledges the first alone
// (on_close, its own actor), the second keeps the manual timestamp and actor, and each lease has exactly one event.
func TestACloseAcknowledgesOnlyTheLeasesStillUnacknowledgedOnPostgres(t *testing.T) {
	withPostgresOn(t, func(t *testing.T) {
		r := newAckRace(t, 2)
		var winnerAt time.Time
		r.beforeFirstAck(func() {
			got, err := r.leases(r.b).Ack(context.Background(), ackOther, "key:bob", r.refs[1])
			mustOK(t, err)
			winnerAt = *got.AckedAt
		})
		closeAt := r.clock.Now() // the instant the close runs at, before the rival's minute
		_, err := r.tasks(r.a).Close(context.Background(), ackOp, "key:op", "aa-1", "dropped")
		mustOK(t, err)
		first := r.wantAcked(r.refs[0], "op@host", closeAt)
		second := r.wantAcked(r.refs[1], "codex@host", winnerAt)
		evs := r.ackEvents()
		if len(evs) != 2 {
			t.Fatalf("lease_acked events = %+v, want one per lease", evs)
		}
		if e := eventsOf(evs, first.ID); len(e) != 1 || e[0].Actor != "op@host" || !e[0].OnClose {
			t.Errorf("events of %s = %+v, want one by the close", r.refs[0], e)
		}
		if e := eventsOf(evs, second.ID); len(e) != 1 || e[0].Actor != "codex@host" || e[0].OnClose {
			t.Errorf("events of %s = %+v, want one, the manual winner's", r.refs[1], e)
		}
	})
}

// actorRows is the stored kind and last_seen_at of the actor with the handle, "" for none.
func (r *ackRace) actorRow(handle string) string {
	r.t.Helper()
	var kind, seen string
	err := r.b.Reader().QueryRowContext(context.Background(), `SELECT kind, last_seen_at FROM actors WHERE handle = $1`, handle).Scan(&kind, &seen)
	if err != nil && !strings.Contains(err.Error(), "no rows") {
		r.t.Fatal(err)
	}
	if err != nil {
		return ""
	}
	return kind + "@" + seen
}

// TestAManualAcknowledgementThatLostTheRaceRetainsNoActorMutationOnPostgres: a manual acknowledgement has read the
// lease expired and unacknowledged, and has recorded its actor, when another acknowledgement commits first (a manual
// one, or a task close). Its transaction then retains no actor mutation (an actor never seen before gets no row,
// whether agent or operator, and one already seen keeps its last_seen_at), appends no event, and answers the winner's
// acknowledgement unchanged. The winners' own assertions are those of the two tests above.
func TestAManualAcknowledgementThatLostTheRaceRetainsNoActorMutationOnPostgres(t *testing.T) {
	newcomer := audit.Actor{Handle: "late@host"}
	newcomerOp := audit.Actor{Handle: "lateop@host", Operator: true}
	rivals := map[string]func(r *ackRace) (by string, onClose bool){
		"manual winner": func(r *ackRace) (string, bool) {
			_, err := r.leases(r.b).Ack(context.Background(), ackOther, "key:bob", r.refs[0])
			mustOK(r.t, err)
			return "codex@host", false
		},
		"close winner": func(r *ackRace) (string, bool) {
			_, err := r.tasks(r.b).Close(context.Background(), ackOp, "key:op", "aa-1", "dropped")
			mustOK(r.t, err)
			return "op@host", true
		},
	}
	// agent0@host holds the lease newAckRace started, so its row exists before the race
	seen := audit.Actor{Handle: "agent0@host"}
	losers := map[string]audit.Actor{"new agent": newcomer, "new operator": newcomerOp, "seen actor": seen}
	withPostgresOn(t, func(t *testing.T) {
		for rname, rival := range rivals {
			for lname, loser := range losers {
				t.Run(rname+"/"+lname, func(t *testing.T) {
					r := newAckRace(t, 1)
					seenBefore := r.actorRow(loser.Handle)
					var by string
					var onClose bool
					var winnerAt time.Time
					r.beforeFirstAck(func() {
						by, onClose = rival(r)
						winnerAt = r.clock.Now()
					})
					got, err := r.leases(r.a).Ack(context.Background(), loser, "key:late", r.refs[0])
					mustOK(t, err)
					if got.AckedBy != by {
						t.Errorf("answer acknowledged by %q, want the winner's %q", got.AckedBy, by)
					}
					if after := r.actorRow(loser.Handle); after != seenBefore {
						t.Errorf("actor %s = %q after losing, want %q: the loser retains no actor mutation", loser.Handle, after, seenBefore)
					}
					l := r.lease(r.refs[0])
					if l.AckedBy != by || l.AckedAt == nil || !l.AckedAt.Equal(winnerAt) {
						t.Errorf("lease acknowledged by %q at %v, want the winner's %q at %v", l.AckedBy, l.AckedAt, by, winnerAt)
					}
					evs := eventsOf(r.ackEvents(), l.ID)
					if len(evs) != 1 || evs[0].OnClose != onClose {
						t.Errorf("lease_acked events of the lease = %+v, want the winner's one (on_close %v)", evs, onClose)
					}
				})
			}
		}
	})
}
