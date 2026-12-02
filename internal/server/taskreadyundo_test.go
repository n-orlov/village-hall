package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/store/storetest"
)

// countStatement reports whether s is the read of the count of the writes to a task document's inputs
// (store.ForeignInputWrites), which settled issues beside each read of the inputs.
func countStatement(s storetest.Statement) bool {
	return s.Kind == storetest.Query && strings.Contains(s.SQL, "FROM input_writes")
}

// taskRowStatement reports whether s reads a task's row (tasks.Get), the first statement of a read of the document.
func taskRowStatement(s storetest.Statement) bool {
	return s.Kind == storetest.Query && strings.Contains(s.SQL, "t.backlog_rank, t.planned_start")
}

// undoAt names where, in the closing reads of the first read of the document, another transaction undoes the change
// the staged transaction committed during it: just before the closing read of the inputs, or just before the
// closing read of the count.
type undoAt int

const (
	undoBeforeClosingInputs undoAt = iota
	undoBeforeClosingCount
)

// commitThenUndo runs do with commit called just after the first read of the task's row that follows the first
// read of its inputs (so the task row is read before the change and the attention after it), and undo, from another
// connection that commits at once, just before the closing statement at names. It answers whether both ran, and
// how many times the inputs were read.
func (b sweepBoard) commitThenUndo(t *testing.T, commit, undo func(context.Context) error, at undoAt, do func()) (bool, int) {
	t.Helper()
	inputs, counts := 0, 0
	rowRead, committed, undone := false, false, false
	run := func(f func(context.Context) error, what string) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := f(ctx); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	b.rec.OnStatement(func(s storetest.Statement) {
		if s.Kind != storetest.Query && s.Kind != storetest.Exec {
			return
		}
		if rowRead && !committed {
			run(commit, "commit the staged change")
			committed = true
		}
		if inputsStatement(s) {
			inputs++
		}
		if countStatement(s) {
			counts++
		}
		closing := (at == undoBeforeClosingInputs && inputsStatement(s) && inputs == 2) ||
			(at == undoBeforeClosingCount && countStatement(s) && counts == 2)
		if closing && committed && !undone {
			run(undo, "undo the change")
			undone = true
		}
		if inputs == 1 && !rowRead && taskRowStatement(s) {
			rowRead = true
		}
	})
	do()
	b.rec.OnStatement(nil)
	return committed && undone, inputs
}

// TestAKeyedTaskDocumentIsOfOneStateWhenAChangeIsUndoneAtEitherEndOfTheClosingReads: on PostgreSQL, a transaction
// that has already made a change to an input of aa-1's readiness (so its write is counted before the keyed
// milestone reads the count for the first time) commits while the document is read, after its task-row read and
// before its attention reads, and a third transaction undoes the change just before the closing read of the inputs
// or just before the closing read of the count. The inputs are then as they were before the read, so only the count
// can see the round trip, and it must: the first read is discarded (four reads of the inputs), and the answer and
// its byte-identical replay show the state the undo left, as a GET after it does, never ready from the task row
// beside an open ask or a blocker from the attention. The finding's case is an answered ask reopened and answered
// again; of the same rule a blocker done and reopened, and a dependency removed and added again.
func TestAKeyedTaskDocumentIsOfOneStateWhenAChangeIsUndoneAtEitherEndOfTheClosingReads(t *testing.T) {
	forEachLeg(t, func(t *testing.T, leg string, dbs databases) {
		if leg != "postgres" {
			return
		}
		b := newSweepBoard(t, dbs) // one board for all the cases: a database per case would cost the package its test-time budget
		b.must(t, http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"task 2"}`, http.StatusCreated, "")
		const aa1, aa2 = `(SELECT id FROM tasks WHERE seq = 1)`, `(SELECT id FROM tasks WHERE seq = 2)`
		answered := `state = 'answered', answer = 'yes', answered_by = actor_id, ended_at = 5`
		cases := []struct{ name, setup, teardown, change, undo string }{
			{"an answered ask reopened and answered again (the finding)",
				`INSERT INTO asks (id, task_id, actor_id, question, blocking, state, created_at)
					VALUES ('ask-undo', ` + aa1 + `, (SELECT id FROM actors LIMIT 1), 'which?', TRUE, 'open', 1)`,
				`DELETE FROM asks WHERE id = 'ask-undo'`,
				`UPDATE asks SET state = 'open', answer = NULL, answered_by = NULL, ended_at = NULL WHERE id = 'ask-undo'`,
				`UPDATE asks SET ` + answered + ` WHERE id = 'ask-undo'`},
			{"a blocker marked done and reopened", // of the same rule
				`INSERT INTO task_deps (task_id, blocked_by_task_id) VALUES (` + aa1 + `, ` + aa2 + `)`,
				`DELETE FROM task_deps`,
				`UPDATE tasks SET status = 'done' WHERE seq = 2`,
				`UPDATE tasks SET status = 'open' WHERE seq = 2`},
			{"a dependency removed and added again", // of the same rule
				`INSERT INTO task_deps (task_id, blocked_by_task_id) VALUES (` + aa1 + `, ` + aa2 + `)`,
				`DELETE FROM task_deps`,
				`DELETE FROM task_deps`,
				`INSERT INTO task_deps (task_id, blocked_by_task_id) VALUES (` + aa1 + `, ` + aa2 + `)`},
		}
		write := func(key string) string {
			return b.must(t, http.MethodPost, "/api/v1/tasks/aa-1/milestones", `{"summary":"step"}`, http.StatusOK, key)
		}
		for i, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				if err := b.sql(c.setup)(t.Context()); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = b.sql(c.teardown)(context.Background()) })
				if i == 0 {
					if err := b.sql(`UPDATE asks SET ` + answered + ` WHERE id = 'ask-undo'`)(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				before := decodeBody(t, b.must(t, http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK, ""))
				for _, at := range []undoAt{undoBeforeClosingInputs, undoBeforeClosingCount} {
					key := fmt.Sprintf("undo-%d-%d", i, at)
					commit := b.stagedChange(t, c.change)
					var body string
					ran, reads := b.commitThenUndo(t, commit, b.sql(c.undo), at, func() { body = write(key) })
					if !ran {
						t.Fatalf("undo %d: the change was not committed and undone during the document", at)
					}
					if reads != 4 {
						t.Errorf("undo %d: the inputs were read %d times, want 4: the first read of the document saw the change "+
							"made and undone and is discarded, and the second is the answer", at, reads)
					}
					got := decodeBody(t, body)
					fresh := decodeBody(t, b.must(t, http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK, ""))
					for _, field := range []string{"ready", "open_asks", "attention", "blocked"} {
						g, f, was := mustJSON(t, got[field]), mustJSON(t, fresh[field]), mustJSON(t, before[field])
						if g != f || f != was {
							t.Errorf("undo %d: the answer's %s is %s, but the database after the undo says %s (and %s before the change)",
								at, field, g, f, was)
						}
					}
					if again := write(key); again != body {
						t.Errorf("undo %d: the replay answered %s, want %s", at, again, body)
					}
				}
			})
		}
	})
}
