package leases_test

import (
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/leases"
)

// expiredRead starts a lease on task, lets it run out, and returns the lease as a
// writer that has not yet acknowledged it reads it: expired, unacknowledged.
func expiredRead(t *testing.T, e env, task string) leases.Lease {
	t.Helper()
	l := e.start(t, me, task, secs(60)).Lease
	e.Clock.add(2 * time.Minute)
	if _, err := e.S.ExpireDue(ctx); err != nil {
		t.Fatal(err)
	}
	read := mustGet(t, e, l.Ref)
	if read.State != "expired" || read.AckedAt != nil {
		t.Fatalf("lease read = %+v, want expired and unacknowledged", read)
	}
	return read
}

// TestAnAcknowledgementThatLostTheRaceChangesNothingAndWritesNoEvent: a writer read the lease expired and
// unacknowledged, another acknowledged it first (a manual acknowledgement), and the first one writes late. Its write
// takes no effect: the winner keeps its acked_at and acked_by, and there is exactly one lease_acked event.
func TestAnAcknowledgementThatLostTheRaceChangesNothingAndWritesNoEvent(t *testing.T) {
	e := newEnv(t)
	stale := expiredRead(t, e, "aa-1")
	won, err := e.S.Ack(ctx, bob, "key:bob", stale.Ref)
	if err != nil || won.AckedBy != "codex@host" {
		t.Fatalf("first acknowledgement = %+v, %v", won, err)
	}
	e.Clock.add(time.Minute)
	took, err := e.S.AckStale(ctx, closer, "key:op", stale, e.Clock.now)
	if err != nil || took {
		t.Fatalf("late write took effect = %v, err %v, want no effect", took, err)
	}
	got := mustGet(t, e, stale.Ref)
	if got.AckedBy != "codex@host" || got.AckedAt == nil || !got.AckedAt.Equal(won.AckedAt.UTC()) {
		t.Errorf("lease = %+v, want acknowledged by codex@host at %v", got, won.AckedAt)
	}
	if evs := e.events(t, leases.EventAcked); len(evs) != 1 || evs[0].Actor != "codex@host" {
		t.Errorf("lease_acked events = %+v, want only the winner's", evs)
	}
}

// TestAnAcknowledgementOfALeaseThatIsStillUnacknowledgedTakesEffectOnce: the same write on a lease nobody has
// acknowledged takes effect and writes its event, and the same write again, being late, does not.
func TestAnAcknowledgementOfALeaseThatIsStillUnacknowledgedTakesEffectOnce(t *testing.T) {
	e := newEnv(t)
	stale := expiredRead(t, e, "aa-1")
	for i, want := range []bool{true, false} {
		e.Clock.add(time.Minute)
		took, err := e.S.AckStale(ctx, closer, "key:op", stale, e.Clock.now)
		if err != nil || took != want {
			t.Fatalf("write %d took effect = %v, err %v, want %v", i, took, err, want)
		}
	}
	if evs := e.events(t, leases.EventAcked); len(evs) != 1 || evs[0].Actor != "op@host" {
		t.Errorf("lease_acked events = %+v, want one, by op@host", evs)
	}
}

// TestAnAcknowledgementNeverTakesEffectOnARowThatIsNotExpired: a write that read the lease expired cannot acknowledge a row that is not
// expired (here an ended one), the same rule on another state.
func TestAnAcknowledgementNeverTakesEffectOnARowThatIsNotExpired(t *testing.T) {
	e := newEnv(t)
	l := e.start(t, me, "aa-1", secs(600)).Lease
	stale := l
	stale.State = "expired" // the writer's stale read of a row that is in fact live
	took, err := e.S.AckStale(ctx, closer, "key:op", stale, e.Clock.now)
	if err != nil || took {
		t.Fatalf("write on a live row took effect = %v, err %v, want no effect", took, err)
	}
	if got := mustGet(t, e, l.Ref); got.AckedAt != nil || got.AckedBy != "" {
		t.Errorf("lease = %+v, want unacknowledged", got)
	}
	if evs := e.events(t, leases.EventAcked); len(evs) != 0 {
		t.Errorf("lease_acked events = %+v, want none", evs)
	}
}
