package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/store/storetest"
)

// statusOf sends one request with the board's key and answers its status, safe to call off the test goroutine.
func (b sweepBoard) statusOf(method, path, body string) int {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+b.token)
	r.Header.Set(ActorHeader, "codex@host")
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	b.h.ServeHTTP(rec, r)
	return rec.Code
}

// movesBoard is initiative aa with n tasks ranked 1, 2, ... n, so a move between two of them renumbers the whole
// initiative.
func movesBoard(t *testing.T, dbs databases, n int) sweepBoard {
	t.Helper()
	b := newSweepBoard(t, dbs)
	for i := 2; i <= n; i++ {
		b.must(t, http.MethodPost, "/api/v1/tasks", fmt.Sprintf(`{"initiative":"aa","title":"task %d"}`, i), http.StatusCreated, "")
	}
	if _, err := b.st.Writer().ExecContext(context.Background(), b.st.Dialect().Rebind(`UPDATE tasks SET backlog_rank = seq`)); err != nil {
		t.Fatal(err)
	}
	return b
}

// writeThenMove sends the write and, from the write's own goroutine, right before the write inserts its event (when
// it holds every row it locked), sends the move and waits until it is queued behind the write (on Postgres: until a
// lock request waits). It answers the status of each once both have finished, and fails when they wait on each other.
func (b sweepBoard) writeThenMove(t *testing.T, postgres bool, write [3]string, move [2]string) (writeCode, moveCode int) {
	t.Helper()
	moved := make(chan int, 1)
	var once sync.Once
	fired := false
	b.rec.OnStatement(func(s storetest.Statement) {
		if s.Kind != storetest.Exec || !strings.Contains(s.SQL, "INSERT INTO events") {
			return
		}
		once.Do(func() {
			fired = true
			go func() { moved <- b.statusOf(http.MethodPost, move[0], move[1]) }()
			if !postgres {
				return
			}
			deadline := time.Now().Add(5 * time.Second)
			for n := 0; n == 0; {
				if err := b.st.Reader().QueryRowContext(context.Background(), `SELECT count(*) FROM pg_locks WHERE NOT granted`).Scan(&n); err != nil {
					t.Error(err)
					return
				}
				if n == 0 && time.Now().After(deadline) {
					t.Error("the move never queued behind the write")
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	})
	defer b.rec.OnStatement(nil)
	done := make(chan int, 1)
	go func() { done <- b.statusOf(write[0], write[1], write[2]) }()
	select {
	case writeCode = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the write did not finish: it waits on the move it overlaps")
	}
	if !fired {
		t.Fatalf("the write answered %d without inserting an event, so the move was never sent", writeCode)
	}
	select {
	case moveCode = <-moved:
	case <-time.After(30 * time.Second):
		t.Fatal("the move did not finish: it waits on the write it overlaps")
	}
	return writeCode, moveCode
}

// rankedOrder is the tasks' seqs lowest rank first, with their ranks.
func (b sweepBoard) rankedOrder(t *testing.T) string {
	t.Helper()
	rows, err := b.st.Reader().QueryContext(context.Background(), `SELECT seq, backlog_rank FROM tasks ORDER BY backlog_rank, seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var parts []string
	for rows.Next() {
		var seq, rank int64
		if err := rows.Scan(&seq, &rank); err != nil {
			t.Fatal(err)
		}
		parts = append(parts, fmt.Sprintf("%d@%d", seq, rank))
	}
	return strings.Join(parts, " ")
}

func (b sweepBoard) events(t *testing.T, typ string) int {
	t.Helper()
	return b.count(t, fmt.Sprintf(`SELECT count(*) FROM events WHERE type = '%s'`, typ))
}

// TestAMoveAndAConcurrentTaskWriteBothCommitWithoutALockCycleOnEveryLeg: a task write that holds its task row and
// then inserts its event (whose foreign key to the initiative takes a share of the initiative's row) overlaps a move
// of the same initiative that renumbers it (which locks the initiative and then waits for the task row the write
// holds). The write must not wait for the move's initiative lock, so both answer 200, and the backlog and the events
// are what the two leave one after the other in the order they queued: the write first, one event of its kind and
// one task_moved event (renumbered). The finding's case is a patch of the task the move moves; of the same rule the
// write is a close of another task of the renumbered initiative, a dependency of the moved task on another
// task, a task done, and a create (which locks the initiative itself, so the move queues behind it).
func TestAMoveAndAConcurrentTaskWriteBothCommitWithoutALockCycleOnEveryLeg(t *testing.T) {
	forEachLeg(t, func(t *testing.T, leg string, dbs databases) {
		const api = "/api/v1/tasks/"
		cases := []struct {
			name      string
			write     [3]string
			move      [2]string
			event     string
			wantOrder string
		}{
			{"a patch of the moved task", [3]string{http.MethodPatch, api + "aa-3", `{"title":"renamed"}`}, [2]string{api + "aa-3/move", `{"after":"aa-1"}`},
				"task_updated", "1@1024 3@1536 2@2048"},
			{"a close of another task of the initiative", [3]string{http.MethodPost, api + "aa-3/close", `{"resolution":"dropped"}`}, [2]string{api + "aa-1/move", `{"after":"aa-2"}`},
				"task_closed", "2@2048 1@2560 3@3072"},
			{"a dependency of the moved task on another task", [3]string{http.MethodPost, api + "aa-3/deps/aa-1", ""}, [2]string{api + "aa-1/move", `{"after":"aa-2"}`},
				"dep_added", "2@2048 1@2560 3@3072"},
			{"a task done", [3]string{http.MethodPost, api + "aa-2/done", `{}`}, [2]string{api + "aa-3/move", `{"before":"aa-2"}`},
				"task_done", "1@1024 3@1536 2@2048"},
			{"a create, which the move queues behind", [3]string{http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"new"}`}, [2]string{api + "aa-3/move", `{"after":"aa-1"}`},
				"task_created", "1@1024 3@1536 2@2048 4@4096"},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				b := movesBoard(t, dbs, 3)
				before := b.events(t, c.event)
				w, m := b.writeThenMove(t, leg == "postgres", c.write, c.move)
				if w/100 != 2 || m != http.StatusOK {
					t.Fatalf("the write answered %d and the move %d, want both to succeed", w, m)
				}
				if got := b.rankedOrder(t); got != c.wantOrder {
					t.Errorf("order and ranks = %s, want %s", got, c.wantOrder)
				}
				if got := b.events(t, c.event) - before; got != 1 {
					t.Errorf("the write appended %d %s events, want 1", got, c.event)
				}
				if got := b.events(t, "task_moved"); got != 1 {
					t.Errorf("%d task_moved events, want 1", got)
				}
			})
		}
	})
}
