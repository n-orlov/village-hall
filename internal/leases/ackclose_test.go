package leases_test

import (
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/leases"
	"github.com/n-orlov/village-hall/internal/tasks"
)

var closer = audit.Actor{Handle: "op@host", Operator: true}

func TestClosingATaskAcknowledgesItsExpiredUnacknowledgedLeasesAsTheCloser(t *testing.T) {
	e := newEnv(t)
	first := e.start(t, me, "aa-1", secs(60)).Lease
	second := e.start(t, bob, "aa-1", secs(60)).Lease
	e.Clock.add(2 * time.Minute)
	// no read has swept them: the close itself must expire and acknowledge them.
	if _, err := e.Tasks.Close(ctx, closer, "oidc:op@example.com", "aa-1", "dropped"); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{first.Ref, second.Ref} {
		got := mustGet(t, e, ref)
		if got.State != "expired" || got.AckedBy != "op@host" || got.AckedAt == nil || !got.AckedAt.Equal(e.Clock.now) {
			t.Errorf("%s = %+v, want expired and acknowledged by op@host now", ref, got)
		}
	}
	evs := e.events(t, leases.EventAcked)
	if len(evs) != 2 {
		t.Fatalf("%d lease_acked events, want 2: %+v", len(evs), evs)
	}
	for i, l := range []leases.Lease{first, second} {
		if evs[i].RefID != l.ID || evs[i].Data["ref"] != l.Ref || evs[i].Data["task"] != "aa-1" || evs[i].Data["on_close"] != true || evs[i].Actor != "op@host" {
			t.Errorf("event %d = %+v, want ref %s, task aa-1, on_close true, actor op@host", i, evs[i], l.Ref)
		}
	}
	if len(e.events(t, "task_closed")) != 1 {
		t.Errorf("task_closed events = %d, want 1", len(e.events(t, "task_closed")))
	}
}

func TestClosingKeepsAnAcknowledgementAndTouchesNeitherOtherTasksNorEndedLeases(t *testing.T) {
	e := newEnv(t)
	acked := e.start(t, me, "aa-1", secs(60)).Lease
	ended := e.start(t, bob, "aa-1", secs(600)).Lease
	other := e.start(t, bob, "aa-2", secs(60)).Lease
	e.Clock.add(2 * time.Minute)
	if _, err := e.S.Ack(ctx, bob, "key:b", acked.Ref); err != nil {
		t.Fatal(err)
	}
	e.Clock.add(time.Minute)
	if _, err := e.Tasks.Close(ctx, closer, "key:op", "aa-1", "completed"); err != nil {
		t.Fatal(err)
	}
	got := mustGet(t, e, acked.Ref)
	if got.AckedBy != "codex@host" || got.AckedAt == nil || got.AckedAt.Equal(e.Clock.now) {
		t.Errorf("already acknowledged lease = %+v, want its first acknowledger and time", got)
	}
	if g := mustGet(t, e, ended.Ref); g.State != "ended" || g.AckedAt != nil {
		t.Errorf("a lease that was live at the close = %+v, want ended and unacknowledged", g)
	}
	if g := mustGet(t, e, other.Ref); g.AckedAt != nil || g.AckedBy != "" {
		t.Errorf("a lease on another task = %+v, want unacknowledged", g)
	}
	if evs := e.events(t, leases.EventAcked); len(evs) != 1 || evs[0].Data["on_close"] != nil {
		t.Errorf("events = %+v, want only the explicit acknowledgement", evs)
	}
}

func TestClosingATaskWithNoExpiredLeaseWritesNoAcknowledgement(t *testing.T) {
	e := newEnv(t)
	e.start(t, me, "aa-1", secs(600))
	if _, err := e.Tasks.Close(ctx, closer, "key:op", "aa-1", "dropped"); err != nil {
		t.Fatal(err)
	}
	if evs := e.events(t, leases.EventAcked); len(evs) != 0 {
		t.Errorf("lease_acked events = %+v, want none", evs)
	}
}

func TestADoneLeavesExpiredLeasesUnacknowledgedAndARefusedCloseAcknowledgesNothing(t *testing.T) {
	e := newEnv(t)
	l := e.start(t, me, "aa-1", secs(60)).Lease
	e.Clock.add(2 * time.Minute)
	if _, err := e.Tasks.Done(ctx, closer, "key:op", "aa-1", tasks.DoneOptions{}); err != nil {
		t.Fatal(err)
	}
	if g := mustGet(t, e, l.Ref); g.AckedAt != nil || g.AckedBy != "" {
		t.Errorf("after done = %+v, want unacknowledged", g)
	}
	if _, err := e.Tasks.Close(ctx, closer, "key:op", "aa-1", "bogus"); err == nil {
		t.Fatal("close with a bogus resolution succeeded")
	}
	if _, err := e.Tasks.Close(ctx, closer, "key:op", "aa-2", "dropped"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Tasks.Close(ctx, closer, "key:op", "aa-2", "dropped"); err == nil {
		t.Fatal("a second close succeeded")
	}
	if g := mustGet(t, e, l.Ref); g.AckedAt != nil || len(e.events(t, leases.EventAcked)) != 0 {
		t.Errorf("after refused closes = %+v, want unacknowledged and no event", g)
	}
}
