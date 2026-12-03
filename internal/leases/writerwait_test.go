package leases_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/leases"
)

// holdWriter takes the one SQLite writer connection, as another transaction
// would, and returns the function that gives it back.
func holdWriter(t *testing.T, e env) func() {
	t.Helper()
	held, err := e.S.Store.Writer().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var once bool
	release := func() {
		if !once {
			once = true
			_ = held.Close()
		}
	}
	t.Cleanup(release)
	return release
}

// leaseReads are the three reads that return leases (SPEC 5.1): the detail, the
// list under a state filter and a task's live leases.
func leaseReads(e env, ref, state, taskID string) map[string]func(context.Context) error {
	return map[string]func(context.Context) error{
		"detail": func(c context.Context) error { _, err := e.S.Current(c, ref); return err },
		"list":   func(c context.Context) error { _, err := e.S.List(c, leases.Query{State: state}); return err },
		"live of task": func(c context.Context) error {
			_, err := e.S.LiveOf(c, taskID)
			return err
		},
	}
}

func taskIDOf(t *testing.T, e env, ref string) string {
	t.Helper()
	task, err := e.Tasks.Get(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	return task.ID
}

// An expiry already recorded is not due: with the writer held and the only
// lease past its time stored expired, every read answers at once (SPEC 5.1).
func TestSQLiteLeaseReadsWithOnlyRecordedExpiriesDoNotWaitForTheWriter(t *testing.T) {
	e := newEnv(t)
	l := e.start(t, me, "aa-1", secs(60), "r").Lease
	e.Clock.add(61 * time.Second)
	if n, err := e.S.ExpireDue(ctx); err != nil || n != 1 {
		t.Fatalf("ExpireDue = %d, %v; want 1", n, err)
	}
	holdWriter(t, e)
	for name, read := range leaseReads(e, l.Ref, leases.StateExpired, taskIDOf(t, e, "aa-1")) {
		short, cancel := context.WithTimeout(ctx, 2*time.Second)
		if err := read(short); err != nil {
			t.Errorf("%s with the writer held and nothing due: %v, want an answer", name, err)
		}
		cancel()
	}
	short, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	got, err := e.S.Current(short, l.Ref)
	if err != nil || got.State != leases.StateExpired {
		t.Errorf("detail with the writer held = %q, %v; want expired at once", got.State, err)
	}
}

// The wait is for any due lease the read finds, not only the one it asks
// about: with another task's lease due, a read of a live lease waits for the
// writer, and once the writer is free it records that expiry and answers.
func TestSQLiteLeaseReadOfALiveLeaseWaitsWhenAnotherLeaseIsDue(t *testing.T) {
	e := newEnv(t)
	due := e.start(t, bob, "aa-2", secs(60), "r").Lease
	live := e.start(t, me, "aa-1", secs(600), "r").Lease
	e.Clock.add(61 * time.Second)
	release := holdWriter(t, e)
	for name, read := range leaseReads(e, live.Ref, leases.StateLive, taskIDOf(t, e, "aa-1")) {
		short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		if err := read(short); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s with the writer held and %s due: %v, want it to wait for the writer", name, due.Ref, err)
		}
		cancel()
	}
	release()
	got, err := e.S.Current(ctx, live.Ref)
	if err != nil || got.State != leases.StateLive {
		t.Fatalf("detail of %s after release = %q, %v; want live", live.Ref, got.State, err)
	}
	if evs := e.events(t, leases.EventExpired); len(evs) != 1 {
		t.Errorf("%d lease_expired events once the writer was free, want 1 (for %s)", len(evs), due.Ref)
	}
}
