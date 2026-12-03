package tasks

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/store"
)

// The lock-order tests run two real task writes that share one actor row (and one initiative) against a Postgres
// database, and pause one of them at a fixed point: just before its actor upsert. A trigger on actors, armed for the
// instant the paused writer's clock reads, takes a transaction-level advisory lock that the test holds, so the paused
// write has taken every row it takes before the actor and none after. The other write then runs to the point where it
// waits, and the test releases the advisory lock. A write that took the actor row before a task row it still needed
// (or the other way round against a write that did the opposite) would now wait on a row the paused one holds while
// the paused one waits on the actor: a lock cycle, which Postgres ends by failing one of them.

const lockGate = 4242

var (
	pausedAt = t0.Add(48 * time.Hour)
	freeAt   = t0.Add(72 * time.Hour)
	sharedBy = audit.Actor{Handle: "shared@host"}
)

// fixedClock is a Store over st whose clock always reads at.
func fixedClock(s Store, at time.Time) Store {
	return Store{Store: s.Store, Now: func() time.Time { return at }}
}

// onPostgres runs fn as the subtest "postgres" when BOARD_DB_LEG allows that leg (legsOf), and not at all on a
// SQLite-only run: these tests are about Postgres row locks, and SQLite has one writer at a time.
func onPostgres(t *testing.T, fn func(t *testing.T)) {
	t.Helper()
	for _, leg := range legsOf(t) {
		if leg == "postgres" {
			t.Run(leg, fn)
		}
	}
}

// lockWorld is initiative aa with tasks aa-1 to aa-4 ranked 1 to 4 (so a move between two renumbers all of them),
// the actor sharedBy known, and the pause trigger armed for pausedAt.
func lockWorld(t *testing.T) Store {
	t.Helper()
	s := newStoreOn(t, "postgres")
	backlog(t, s, "aa", 4)
	initiative(t, s, "bb")
	if _, err := s.Store.Writer().ExecContext(ctx, `UPDATE tasks SET backlog_rank = seq`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, sharedBy, "key:caller", New{Initiative: "bb", Title: "seed"}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		fmt.Sprintf(`CREATE FUNCTION vh_pause() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_advisory_xact_lock(%d); RETURN NEW; END $$`, lockGate),
		fmt.Sprintf(`CREATE TRIGGER vh_pause BEFORE INSERT ON actors FOR EACH ROW WHEN (NEW.last_seen_at = %d) EXECUTE FUNCTION vh_pause()`, store.EncodeTime(pausedAt)),
	} {
		if _, err := s.Store.Writer().ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// holdGate takes the advisory lock the trigger waits on, in a transaction the returned release commits.
func holdGate(t *testing.T, s Store) (release func()) {
	t.Helper()
	tx, err := s.Store.Writer().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`SELECT pg_advisory_xact_lock(%d)`, lockGate)); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
}

// waiting is how many lock requests wait right now.
func waiting(t *testing.T, s Store) int {
	t.Helper()
	var n int
	if err := s.Store.Reader().QueryRowContext(ctx, `SELECT count(*) FROM pg_locks WHERE NOT granted`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// waitFor polls until waiting() reaches n.
func waitFor(t *testing.T, s Store, n int, what string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); waiting(t, s) < n; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s never waited (%d lock requests waiting, want %d)", what, waiting(t, s), n)
		}
	}
}

// run starts f and returns the channel that answers its error.
func run(f func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- f() }()
	return done
}

// finish waits for the write to end and fails the test on an error, a lock cycle among them.
func finish(t *testing.T, name string, done <-chan error) {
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

// eventCounts is the number of events of each type.
func eventCounts(t *testing.T, s Store) map[string]int {
	t.Helper()
	rows, err := s.Store.Reader().QueryContext(ctx, `SELECT type, count(*) FROM events GROUP BY type`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var typ string
		var n int
		if err := rows.Scan(&typ, &n); err != nil {
			t.Fatal(err)
		}
		out[typ] = n
	}
	return out
}

// taskWrite is one real write of the task package on the shared actor, and the one event type it appends.
type taskWrite struct {
	name  string
	event string
	// holds is whether the write takes a task or initiative row another write of the initiative needs; a dependency
	// takes none (its foreign keys only share the rows), so nothing waits for it and it waits for nothing.
	holds bool
	do    func(s Store) error
}

func discard(_ Task, err error) error { return err }

func taskWrites() []taskWrite {
	return []taskWrite{
		{"patch a task", EventUpdated, true, func(s Store) error {
			return discard(s.Patch(ctx, sharedBy, "key:w", "aa-2", Patch{Title: Field[string]{Set: true, Value: "renamed"}}))
		}},
		{"mark a task done", EventDone, true, func(s Store) error {
			return discard(s.Done(ctx, sharedBy, "key:w", "aa-2", DoneOptions{Outcome: "finished"}))
		}},
		{"close a task", EventClosed, true, func(s Store) error { return discard(s.Close(ctx, sharedBy, "key:w", "aa-2", "dropped")) }},
		{"tag a task", EventUpdated, true, func(s Store) error { return discard(s.AddTag(ctx, sharedBy, "key:w", "aa-2", "later")) }},
		{"block a task", EventDepAdded, false, func(s Store) error { return discard(s.AddDep(ctx, sharedBy, "key:w", "aa-2", "aa-4")) }},
		{"create a task", EventCreated, true, func(s Store) error {
			return discard(s.Create(ctx, sharedBy, "key:w", New{Initiative: "aa", Title: "extra"}))
		}},
	}
}

func moveThree(s Store) error {
	return discard(s.Move(ctx, sharedBy, "key:m", "aa-3", Move{Position: PositionAfter, Anchor: "aa-1"}))
}

// assertOutcome: the four first tasks' final order is the move's, and exactly one task_moved event and one event of the
// write's own type were appended since before.
func assertOutcome(t *testing.T, s Store, before map[string]int, w taskWrite) {
	t.Helper()
	got := eventCounts(t, s)
	want := map[string]int{EventMoved: 1, w.event: 1}
	for typ := range got {
		if d := got[typ] - before[typ]; d != want[typ] {
			t.Errorf("events of type %s: %d appended, want %d", typ, d, want[typ])
		}
	}
	var ours []string
	for _, ref := range order(t, s) {
		if ref != "aa-5" {
			ours = append(ours, ref)
		}
	}
	if joined := strings.Join(ours, " "); joined != "aa-1 aa-3 aa-2 aa-4" {
		t.Errorf("final order %q, want aa-1 aa-3 aa-2 aa-4", joined)
	}
}

// TestAWriteHoldingATaskRowAndAMoveSharingItsActorDoNotDeadlock: the write holds the row of aa-2 and waits to take the
// actor, and the move, which renumbers every task of aa and so needs aa-2's row, takes the actor only after every task
// row. A move that took the actor before the task rows would hold it while waiting for the write's task row.
func TestAWriteHoldingATaskRowAndAMoveSharingItsActorDoNotDeadlock(t *testing.T) {
	onPostgres(t, func(t *testing.T) {
		for _, w := range taskWrites() {
			t.Run(w.name, func(t *testing.T) {
				s := lockWorld(t)
				before := eventCounts(t, s)
				release := holdGate(t, s)
				writer := run(func() error { return w.do(fixedClock(s, pausedAt)) })
				waitFor(t, s, 1, "the write")
				mover := run(func() error { return moveThree(fixedClock(s, freeAt)) })
				// the move waits for aa-2 (or, for a create, for the initiative's number) the write holds
				if w.holds {
					waitFor(t, s, 2, "the move")
				}
				release()
				finish(t, "the write", writer)
				finish(t, "the move", mover)
				assertOutcome(t, s, before, w)
			})
		}
	})
}

// TestAMoveHoldingEveryTaskRowAndAWriteSharingItsActorDoNotDeadlock is the other order: the move holds the initiative
// and every task row and waits to take the actor, and the write (which takes the actor after its own task row, or after
// the initiative's number for a create) must queue on those rows without having taken the actor itself.
func TestAMoveHoldingEveryTaskRowAndAWriteSharingItsActorDoNotDeadlock(t *testing.T) {
	onPostgres(t, func(t *testing.T) {
		for _, w := range taskWrites() {
			t.Run(w.name, func(t *testing.T) {
				s := lockWorld(t)
				before := eventCounts(t, s)
				release := holdGate(t, s)
				mover := run(func() error { return moveThree(fixedClock(s, pausedAt)) })
				waitFor(t, s, 1, "the move")
				writer := run(func() error { return w.do(fixedClock(s, freeAt)) })
				if w.holds {
					waitFor(t, s, 2, "the write")
				}
				release()
				finish(t, "the move", mover)
				finish(t, "the write", writer)
				assertOutcome(t, s, before, w)
			})
		}
	})
}

// TestACloseOfTheInitiativeAndAMoveSharingItsActorDoNotDeadlock: closing the initiative with force takes its row and
// every open task before the actor, as a move does, whichever of them reaches the actor first. The move that lost the
// race is refused (the initiative is closed) or ran first and was closed over; neither leaves a lock cycle.
func TestACloseOfTheInitiativeAndAMoveSharingItsActorDoNotDeadlock(t *testing.T) {
	onPostgres(t, func(t *testing.T) {
		for _, movePaused := range []bool{false, true} {
			t.Run(fmt.Sprintf("move paused %v", movePaused), func(t *testing.T) {
				s := lockWorld(t)
				release := holdGate(t, s)
				closeAs, moveAs := freeAt, pausedAt
				if !movePaused {
					closeAs, moveAs = pausedAt, freeAt
				}
				var closer, mover <-chan error
				start := func(first bool) {
					if first == movePaused {
						mover = run(func() error { return moveThree(fixedClock(s, moveAs)) })
						return
					}
					closer = run(func() error {
						_, err := fixedClock(s, closeAs).CloseInitiative(ctx, sharedBy, "key:c", "aa", true)
						return err
					})
				}
				start(true)
				waitFor(t, s, 1, "the first write")
				start(false)
				waitFor(t, s, 2, "the second write")
				release()
				finish(t, "the close", closer)
				select {
				case err := <-mover:
					if err != nil && !isClosedRefusal(err) {
						t.Errorf("the move: %v", err)
					}
				case <-time.After(20 * time.Second):
					t.Fatal("the move did not finish: it waits on the close")
				}
			})
		}
	})
}

func isClosedRefusal(err error) bool {
	return err != nil && (strings.Contains(err.Error(), ErrInitiativeClosed.Error()) || strings.Contains(err.Error(), "closed"))
}

// TestTwoMovesOfDifferentInitiativesSharingAnActorDoNotDeadlock: each move holds every task row of its own initiative
// and waits for the actor in turn; neither can wait for the other's rows.
func TestTwoMovesOfDifferentInitiativesSharingAnActorDoNotDeadlock(t *testing.T) {
	onPostgres(t, func(t *testing.T) {
		s := lockWorld(t)
		for i := 0; i < 3; i++ {
			if _, err := s.Create(ctx, sharedBy, "key:caller", New{Initiative: "bb", Title: "b"}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Store.Writer().ExecContext(ctx, `UPDATE tasks SET backlog_rank = seq`); err != nil {
			t.Fatal(err)
		}
		release := holdGate(t, s)
		first := run(func() error { return moveThree(fixedClock(s, pausedAt)) })
		waitFor(t, s, 1, "the first move")
		second := run(func() error {
			return discard(fixedClock(s, freeAt).Move(ctx, sharedBy, "key:m", "bb-3", Move{Position: PositionAfter, Anchor: "bb-1"}))
		})
		finish(t, "the move of bb", second)
		release()
		finish(t, "the move of aa", first)
		if got := eventCounts(t, s)[EventMoved]; got != 2 {
			t.Errorf("%d task_moved events, want 2", got)
		}
	})
}
