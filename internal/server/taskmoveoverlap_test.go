package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

type overlapMove struct{ ref, body string }

// adjacentBoard is initiative aa with n tasks whose ranks are 1, 2, ... n, so a
// move between two of them renumbers the whole initiative.
func adjacentBoard(t *testing.T, dbs databases, n int) *keyServer {
	t.Helper()
	s := newKeyServerOn(t, dbs.New(t), keyServerBuild)
	s.create("aa", "")
	for i := 1; i <= n; i++ {
		s.task(fmt.Sprintf(`{"initiative":"aa","title":"task %d"}`, i))
	}
	if _, err := s.st.Writer().ExecContext(context.Background(), s.st.Dialect().Rebind(`UPDATE tasks SET backlog_rank = seq`)); err != nil {
		t.Fatal(err)
	}
	return s
}

// backlogState is every task's rank and every task_moved event (summary and
// data) in the order the events were written.
func backlogState(t *testing.T, s *keyServer) string {
	t.Helper()
	var b strings.Builder
	rows, err := s.st.Reader().QueryContext(context.Background(), `SELECT seq, backlog_rank FROM tasks ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var seq, rank int64
		if err := rows.Scan(&seq, &rank); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "aa-%d rank %d\n", seq, rank)
	}
	_ = rows.Close()
	ev, err := s.st.Reader().QueryContext(context.Background(), `SELECT summary, data FROM events WHERE type = 'task_moved' ORDER BY n`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ev.Close() }()
	for ev.Next() {
		var summary, data string
		if err := ev.Scan(&summary, &data); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "event %s %s\n", summary, data)
	}
	return b.String()
}

// waitingLocks is how many lock requests wait on Postgres right now.
func waitingLocks(t *testing.T, s *keyServer) int {
	t.Helper()
	var n int
	if err := s.st.Reader().QueryRowContext(context.Background(), `SELECT count(*) FROM pg_locks WHERE NOT granted`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// overlapOn sends the moves in order while the initiative's row is held by
// another transaction, so on Postgres every move is waiting for it, each with
// whatever it locked first, before the holder commits and the moves proceed in
// the order they queued. It answers each move's status.
func overlapOn(t *testing.T, s *keyServer, leg string, moves []overlapMove) []int {
	t.Helper()
	ctx := context.Background()
	codes := make([]int, len(moves))
	done := make(chan int, len(moves))
	send := func(i int) {
		go func() {
			rec := s.send(http.MethodPost, "/api/v1/tasks/"+moves[i].ref+"/move", moves[i].body, "mover@laptop")
			codes[i] = rec.Code
			done <- i
		}()
	}
	if leg != "postgres" {
		for i := range moves {
			send(i)
			<-done
		}
		return codes
	}
	holder, err := s.st.Writer().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback() }()
	if _, err := holder.ExecContext(ctx, `SELECT 1 FROM initiatives WHERE slug = 'aa' FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	for i := range moves {
		send(i)
		// one more waiter per move: each is queued behind the holder (and the moves
		// before it) before the next is sent, which fixes the serial order
		deadline := time.Now().Add(5 * time.Second)
		for waitingLocks(t, s) < i+1 {
			if time.Now().After(deadline) {
				t.Fatalf("move %d never waited for the initiative's row", i+1)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if err := holder.Commit(); err != nil {
		t.Fatal(err)
	}
	for range moves {
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Fatal("overlapping moves did not finish: they wait on each other")
		}
	}
	return codes
}

// TestOverlappingMovesOfOneInitiativeSerializeWithoutALockCycleOnEveryLeg: moves
// of one initiative that queue together, one of which renumbers the whole
// initiative (which writes every task row, including the row another queued
// move already holds), all succeed, and the ranks and the one event per actual
// move are exactly what the same moves leave when sent one after the other in
// the order they queued.
func TestOverlappingMovesOfOneInitiativeSerializeWithoutALockCycleOnEveryLeg(t *testing.T) {
	forEachLeg(t, func(t *testing.T, leg string, dbs databases) {
		cases := []struct {
			name  string
			tasks int
			moves []overlapMove
		}{
			{"two moves after each other, the second one a no-op", 4, []overlapMove{{"aa-1", `{"after":"aa-2"}`}, {"aa-2", `{"after":"aa-1"}`}}},
			{"the same two moves the other way round", 4, []overlapMove{{"aa-2", `{"after":"aa-1"}`}, {"aa-1", `{"after":"aa-2"}`}}},
			// cases of the same rule the finding did not list
			{"a renumbering move and a move to the bottom", 4, []overlapMove{{"aa-3", `{"after":"aa-1"}`}, {"aa-4", `{"bottom":true}`}}},
			{"a move to the bottom and then a renumbering move", 4, []overlapMove{{"aa-4", `{"bottom":true}`}, {"aa-3", `{"after":"aa-1"}`}}},
			{"three moves, two of which renumber", 5, []overlapMove{{"aa-1", `{"bottom":true}`}, {"aa-2", `{"before":"aa-4"}`}, {"aa-3", `{"top":true}`}, {"aa-5", `{"after":"aa-3"}`}}},
			{"a move that changes nothing between two that do", 4, []overlapMove{{"aa-3", `{"before":"aa-1"}`}, {"aa-3", `{"top":true}`}, {"aa-4", `{"before":"aa-2"}`}}},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				s := adjacentBoard(t, dbs, c.tasks)
				for i, code := range overlapOn(t, s, leg, c.moves) {
					if code != http.StatusOK {
						t.Errorf("move %d (%s %s) answered %d, want 200", i+1, c.moves[i].ref, c.moves[i].body, code)
					}
				}
				got := backlogState(t, s)
				serial := adjacentBoard(t, dbs, c.tasks)
				for _, m := range c.moves {
					if rec := serial.send(http.MethodPost, "/api/v1/tasks/"+m.ref+"/move", m.body, "mover@laptop"); rec.Code != http.StatusOK {
						t.Fatalf("serial move %s %s = %d %s", m.ref, m.body, rec.Code, rec.Body)
					}
				}
				if want := backlogState(t, serial); got != want {
					t.Errorf("overlapping moves left\n%s\nwant what the same moves leave one after the other\n%s", got, want)
				}
			})
		}
	})
}
