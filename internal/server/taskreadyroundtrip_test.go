package server

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/store/storetest"
)

// commitsAt runs do with each change of at committed from a second connection just before the store's statement
// numbered by its key (from 0, counted as commitDuring counts them) of the request, and answers how many ran.
func (b sweepBoard) commitsAt(t *testing.T, at map[int]func(ctx context.Context) error, do func()) int {
	t.Helper()
	var n, ran atomic.Int32
	b.rec.OnStatement(func(s storetest.Statement) {
		if s.Kind != storetest.Query && s.Kind != storetest.Exec {
			return
		}
		exec, ok := at[int(n.Add(1))-1]
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := exec(ctx); err != nil {
			t.Errorf("commit another writer's change: %v", err)
		}
		ran.Add(1)
	})
	do()
	b.rec.OnStatement(nil)
	return int(ran.Load())
}

// roundTrips are the pairs of statement numbers, within the first read of the document from..to, before which one
// transaction commits a change and another undoes it. With every, it is each statement p of the read twice over: the
// undo before the very next statement (so exactly p sees the change) and before the last statement of the window,
// the second read of the inputs (so the change is undone before the inputs are read again, and every statement from
// p on sees it). Without, it is every other statement, alternately the one shape and the other, which keeps the
// package within its test-time budget.
func roundTrips(from, to int, every bool) [][2]int {
	var pairs [][2]int
	for p := from; p < to; p++ {
		switch {
		case every:
			pairs = append(pairs, [2]int{p, p + 1})
			if p+1 != to {
				pairs = append(pairs, [2]int{p, to})
			}
		case (p-from)%4 == 0:
			pairs = append(pairs, [2]int{p, p + 1})
		case (p-from)%4 == 2:
			pairs = append(pairs, [2]int{p, to})
		}
	}
	return pairs
}

// TestAKeyedTaskDocumentNeverShowsAChangeThatAnotherTransactionMadeAndUndidMidRequest: on PostgreSQL, where a unit
// of work is not a snapshot, one transaction changes an input of aa-1's readiness that is no lease and another undoes
// it, both while the document of a keyed write is read: the change before one statement of the document and the
// undo before a later one. Every committed state, before the change and after the undo, is the same, so the only
// answer of one state is that state: ready, the blocked flag, open_asks, attention, deps and the initiative tag
// marks are exactly what the document said before the walk, never the change seen by some statements and not
// others (a dependency in deps beside ready, or ready false with no dependency at all), and the same key sent again
// replays that answer byte for byte and writes nothing. The change is a dependency added and removed again during a
// keyed move (the case review found), around every statement of the document, and, of the same rule, an ask opened
// and deleted again, a blocker closed and reopened, and a tag put on its initiative and taken off again, each during
// a keyed milestone and around every other statement of its document (roundTrips).
func TestAKeyedTaskDocumentNeverShowsAChangeThatAnotherTransactionMadeAndUndidMidRequest(t *testing.T) {
	forEachLeg(t, func(t *testing.T, leg string, dbs databases) {
		if leg != "postgres" {
			return
		}
		const aa1, aa2 = `(SELECT id FROM tasks WHERE seq = 1)`, `(SELECT id FROM tasks WHERE seq = 2)`
		task2 := func(t *testing.T, b sweepBoard) {
			b.must(t, http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"task 2"}`, http.StatusCreated, "")
		}
		dependOn := func(t *testing.T, b sweepBoard) {
			task2(t, b)
			b.must(t, http.MethodPost, "/api/v1/tasks/aa-1/deps/aa-2", "", http.StatusOK, "")
		}
		addDep := `INSERT INTO task_deps (task_id, blocked_by_task_id) VALUES (` + aa1 + `, ` + aa2 + `)`
		dropDep := `DELETE FROM task_deps WHERE task_id = ` + aa1
		milestone := struct{ path, body string }{"/api/v1/tasks/aa-1/milestones", `{"summary":"step"}`}
		move := struct{ path, body string }{"/api/v1/tasks/aa-1/move", `{"top":true}`}
		cases := []struct {
			name     string
			setup    func(*testing.T, sweepBoard)
			do, undo string
			write    struct{ path, body string }
			every    bool
		}{
			{"a dependency added and removed again during a keyed move", task2, addDep, dropDep, move, true},
			// cases of the same rule the finding did not list
			{"an ask opened and deleted again during a keyed milestone", task2,
				`INSERT INTO asks (id, task_id, actor_id, question, blocking, state, created_at)
					VALUES ('ask-round', ` + aa1 + `, (SELECT id FROM actors LIMIT 1), 'which?', TRUE, 'open', 1)`,
				`DELETE FROM asks WHERE id = 'ask-round'`, milestone, false},
			{"its blocker closed and reopened during a keyed milestone", dependOn,
				`UPDATE tasks SET status = 'closed', resolution = 'dropped', closed_at = 5 WHERE id = ` + aa2,
				`UPDATE tasks SET status = 'open', resolution = NULL, closed_at = NULL WHERE id = ` + aa2, milestone, false},
			{"a tag put on its initiative and taken off again during a keyed milestone", dependOn,
				`INSERT INTO initiative_tags (initiative_id, tag) VALUES ((SELECT id FROM initiatives WHERE slug = 'aa'), 'home')`,
				`DELETE FROM initiative_tags`, milestone, false},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				b := newSweepBoard(t, dbs)
				c.setup(t, b)
				shown := func(doc map[string]any) string {
					return fmt.Sprintf("%+v blocked=%v deps=%v", readinessOf(doc), doc["blocked"], doc["deps"])
				}
				b.rec.Reset()
				want := shown(decodeBody(t, b.must(t, http.MethodPost, c.write.path, c.write.body, http.StatusOK, "dry")))
				from, to := documentWindow(b.rec.All())
				if to-from < 8 {
					t.Fatalf("the first read of the document is %d statements: too few to change an input between", to-from)
				}
				answers := map[string]string{}
				for _, pair := range roundTrips(from, to, c.every) {
					key := fmt.Sprintf("key-%d-%d", pair[0], pair[1])
					var body string
					ran := b.commitsAt(t, map[int]func(context.Context) error{pair[0]: b.sql(c.do), pair[1]: b.sql(c.undo)}, func() {
						body = b.must(t, http.MethodPost, c.write.path, c.write.body, http.StatusOK, key)
					})
					if ran != 2 {
						t.Fatalf("positions %v of %d..%d: %d of the change and its undo committed, want both", pair, from, to, ran)
					}
					if got := shown(decodeBody(t, body)); got != want {
						t.Errorf("positions %v of %d..%d: the answer says %s, but every committed state says %s", pair, from, to, got, want)
					}
					answers[key] = body
				}
				const events = `SELECT COUNT(*) FROM events`
				written := b.count(t, events)
				for key, body := range answers {
					if again := b.must(t, http.MethodPost, c.write.path, c.write.body, http.StatusOK, key); again != body {
						t.Errorf("%s: the replay answered %s, want %s", key, again, body)
					}
				}
				if e := b.count(t, events); e != written {
					t.Errorf("the replays wrote %d events", e-written)
				}
			})
		}
	})
}
