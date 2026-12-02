package leases_test

import (
	"database/sql"
	"errors"

	"github.com/n-orlov/village-hall/internal/audit"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/leases"
)

// expiredRead starts a lease on aa-1, lets it run out, and returns the lease as a
// writer that has not yet acknowledged it reads it: expired, unacknowledged.
func expiredRead(t *testing.T, e env) leases.Lease {
	t.Helper()
	l := e.start(t, me, "aa-1", secs(60)).Lease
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
	stale := expiredRead(t, e)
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
	stale := expiredRead(t, e)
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

// actorRow is an actor's stored handle, kind and last_seen_at, "" for an actor with no row.
func actorRow(t *testing.T, e env, handle string) string {
	t.Helper()
	var kind, seen string
	err := e.S.Store.Reader().QueryRow(`SELECT kind, last_seen_at FROM actors WHERE handle = ?`, handle).Scan(&kind, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return kind + "@" + seen
}

// TestAnAcknowledgementThatLostTheRaceLeavesNoActorRow: the loser's transaction retains no actor mutation. An actor
// that was never seen before gets no row, whether it acts as an agent or as the operator; an actor that was seen keeps
// its last_seen_at. The same loser, were it to win, would be recorded.
func TestAnAcknowledgementThatLostTheRaceLeavesNoActorRow(t *testing.T) {
	late := audit.Actor{Handle: "late@host"}
	lateOp := audit.Actor{Handle: "lateop@host", Operator: true}
	e := newEnv(t)
	stale := expiredRead(t, e)
	if _, err := e.S.Ack(ctx, bob, "key:bob", stale.Ref); err != nil {
		t.Fatal(err)
	}
	seenBefore := actorRow(t, e, bob.Handle)
	if seenBefore == "" {
		t.Fatal("the winner has no actor row")
	}
	for _, loser := range []audit.Actor{late, lateOp, bob} {
		e.Clock.add(time.Minute)
		took, err := e.S.AckStale(ctx, loser, "key:x", stale, e.Clock.now)
		if err != nil || took {
			t.Fatalf("%s: late write took effect = %v, err %v, want no effect", loser.Handle, took, err)
		}
	}
	for _, h := range []string{late.Handle, lateOp.Handle} {
		if got := actorRow(t, e, h); got != "" {
			t.Errorf("actor %s = %q after a lost acknowledgement, want no row", h, got)
		}
	}
	if got := actorRow(t, e, bob.Handle); got != seenBefore {
		t.Errorf("actor %s = %q, want %q: a lost acknowledgement moves nothing", bob.Handle, got, seenBefore)
	}
	if evs := e.events(t, leases.EventAcked); len(evs) != 1 {
		t.Errorf("lease_acked events = %+v, want only the winner's", evs)
	}
}

// TestAManualAcknowledgementOfAnAcknowledgedLeaseLeavesTheActorAlone: Ack answers the winner's acknowledgement
// unchanged for a late actor, and records neither the actor nor an event.
func TestAManualAcknowledgementOfAnAcknowledgedLeaseLeavesTheActorAlone(t *testing.T) {
	late := audit.Actor{Handle: "late@host"}
	e := newEnv(t)
	stale := expiredRead(t, e)
	won, err := e.S.Ack(ctx, bob, "key:bob", stale.Ref)
	if err != nil {
		t.Fatal(err)
	}
	e.Clock.add(time.Minute)
	got, err := e.S.Ack(ctx, late, "key:late", stale.Ref)
	if err != nil || got.AckedBy != "codex@host" || got.AckedAt == nil || !got.AckedAt.Equal(*won.AckedAt) {
		t.Fatalf("second acknowledgement = %+v, %v, want the winner's unchanged", got, err)
	}
	if row := actorRow(t, e, late.Handle); row != "" {
		t.Errorf("actor late@host = %q, want no row", row)
	}
}

// TestAnAcknowledgementThatWinsRecordsItsActor: the winner's actor row and event stand, and the savepoint is released.
func TestAnAcknowledgementThatWinsRecordsItsActor(t *testing.T) {
	e := newEnv(t)
	stale := expiredRead(t, e)
	e.Clock.add(time.Minute)
	if took, err := e.S.AckStale(ctx, bob, "key:bob", stale, e.Clock.now); err != nil || !took {
		t.Fatalf("write took effect = %v, err %v, want true", took, err)
	}
	if row := actorRow(t, e, bob.Handle); row == "" {
		t.Error("the winner has no actor row")
	}
	// a savepoint left open would make this second acknowledgement of another lease fail or leak
	if _, err := e.S.Ack(ctx, bob, "key:bob", stale.Ref); err != nil {
		t.Errorf("acknowledgement after the win: %v", err)
	}
}
