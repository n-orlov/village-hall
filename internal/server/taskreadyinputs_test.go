package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/store/storetest"
)

// commitDuring runs do with exec committed from a second connection just before the store's statement numbered k
// (from 0) of the request, and answers whether it ran.
func (b sweepBoard) commitDuring(t *testing.T, k int, exec func(ctx context.Context) error, do func()) bool {
	t.Helper()
	var n atomic.Int32
	var ran atomic.Bool
	b.rec.OnStatement(func(s storetest.Statement) {
		if (s.Kind != storetest.Query && s.Kind != storetest.Exec) || int(n.Add(1))-1 != k {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := exec(ctx); err != nil {
			t.Errorf("commit another writer's change: %v", err)
		}
		ran.Store(true)
	})
	do()
	b.rec.OnStatement(nil)
	return ran.Load()
}

// sql runs the statement on the second connection, as another process's transaction that commits at once.
func (b sweepBoard) sql(query string) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		_, err := b.sweeper.Store.WriterFor(ctx).ExecContext(ctx, b.sweeper.Store.Dialect().Rebind(query))
		return err
	}
}

// inputsStatement reports whether s is the read of the readiness inputs of a task (tasks.Store.InputsOf), which
// settled issues before and after each read of the task document.
func inputsStatement(s storetest.Statement) bool {
	return s.Kind == storetest.Query && strings.Contains(s.SQL, "UNION ALL SELECT 'ask'")
}

// documentWindow is the numbers, among the statements of the request that the hook of commitDuring counts, of the
// first read of the readiness inputs and the second: a change committed before a statement after the first and up
// to the second lands in the middle of the first read of the document, between its statements.
func documentWindow(all []storetest.Statement) (from, to int) {
	n, seen := 0, 0
	for _, s := range all {
		if s.Kind != storetest.Query && s.Kind != storetest.Exec {
			continue
		}
		if inputsStatement(s) {
			if seen++; seen == 1 {
				from = n + 1
			} else if seen == 2 {
				return from, n
			}
		}
		n++
	}
	return from, n
}

// readiness is what a document of aa-1, a task with no lease, says about its non-lease readiness inputs.
type readiness struct {
	ready    bool
	asks     int
	asking   bool
	depState string
}

func readinessOf(doc map[string]any) readiness {
	r := readiness{}
	r.ready, _ = doc["ready"].(bool)
	asks, _ := doc["open_asks"].([]any)
	r.asks = len(asks)
	att, _ := doc["attention"].([]any)
	for _, a := range att {
		if m, _ := a.(map[string]any); m["reason"] == "asking" {
			r.asking = true
		}
	}
	if deps, _ := doc["deps"].([]any); len(deps) == 1 {
		r.depState, _ = deps[0].(map[string]any)["status"].(string)
	}
	return r
}

// TestAKeyedTaskDocumentIsBuiltOnOneStateOfItsReadinessInputsWhenAnotherTransactionCommitsMidRequest: on PostgreSQL,
// where a unit of work is not a snapshot, another transaction changes an input of aa-1's readiness that is no lease
// (an ask opened, an ask answered, its blocker closed, its dependency removed) before each statement of a keyed
// milestone in turn, so between every two statements that build the document. Wherever it lands, the answer is
// either entirely the state before the change or entirely the state after it: ready, open_asks, attention (the
// asking reason) and deps agree with each other (SPEC 5.3), never the row's ready of one state beside the asks or
// dependencies of the other. The same key sent again replays that very answer and writes nothing. Of the same
// rule, the answer of a keyed move and of a keyed dependency (both in a unit) is judged the same way.
func TestAKeyedTaskDocumentIsBuiltOnOneStateOfItsReadinessInputsWhenAnotherTransactionCommitsMidRequest(t *testing.T) {
	forEachLeg(t, func(t *testing.T, leg string, dbs databases) {
		if leg != "postgres" {
			return
		}
		const aa1 = `(SELECT id FROM tasks WHERE seq = 1)`
		const aa2 = `(SELECT id FROM tasks WHERE seq = 2)`
		actor := `(SELECT id FROM actors LIMIT 1)`
		type change struct {
			name string
			// setup puts aa-1 in the state before the change; before and after are what the document must say
			setup         func(t *testing.T, b sweepBoard)
			do, undo      func(b sweepBoard, k int) func(ctx context.Context) error
			before, after readiness
		}
		openAsk := func(b sweepBoard, k int) func(context.Context) error {
			return b.sql(fmt.Sprintf(`INSERT INTO asks (id, task_id, actor_id, question, blocking, state, created_at)
				VALUES ('ask-%d', %s, %s, 'which?', FALSE, 'open', 1)`, k, aa1, actor))
		}
		dependOn := func(t *testing.T, b sweepBoard) {
			b.must(t, http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"task 2"}`, http.StatusCreated, "")
			b.must(t, http.MethodPost, "/api/v1/tasks/aa-1/deps/aa-2", "", http.StatusOK, "")
		}
		cases := []change{
			{name: "an ask opened", setup: func(*testing.T, sweepBoard) {},
				do: openAsk, undo: func(b sweepBoard, _ int) func(context.Context) error {
					return b.sql(`DELETE FROM asks WHERE task_id = ` + aa1)
				},
				before: readiness{ready: true}, after: readiness{asks: 1, asking: true}},
			{name: "its dependency's task closed", setup: dependOn,
				do: func(b sweepBoard, _ int) func(context.Context) error {
					return b.sql(`UPDATE tasks SET status = 'closed', resolution = 'dropped', closed_at = 5, updated_at = updated_at + 1 WHERE id = ` + aa2)
				},
				undo: func(b sweepBoard, _ int) func(context.Context) error {
					return b.sql(`UPDATE tasks SET status = 'open', resolution = NULL, closed_at = NULL, updated_at = updated_at + 1 WHERE id = ` + aa2)
				},
				before: readiness{depState: "open"}, after: readiness{ready: true, depState: "closed"}},
			{name: "its dependency removed", setup: dependOn,
				do: func(b sweepBoard, _ int) func(context.Context) error {
					return b.sql(`DELETE FROM task_deps WHERE task_id = ` + aa1)
				},
				undo: func(b sweepBoard, _ int) func(context.Context) error {
					return b.sql(`INSERT INTO task_deps (task_id, blocked_by_task_id) VALUES (` + aa1 + `, ` + aa2 + `)`)
				},
				before: readiness{depState: "open"}, after: readiness{ready: true}},
		}
		milestone := struct{ name, path, body string }{"milestone", "/api/v1/tasks/aa-1/milestones", `{"summary":"step"}`}
		move := struct{ name, path, body string }{"move", "/api/v1/tasks/aa-1/move", `{"top":true}`}
		for i, c := range cases {
			writes := []struct{ name, path, body string }{milestone}
			if i == 0 {
				writes = append(writes, move)
			}
			for _, k := range writes {
				t.Run(c.name+" during a keyed "+k.name, func(t *testing.T) {
					t.Parallel()
					b := newSweepBoard(t, dbs)
					c.setup(t, b)
					if got := readinessOf(decodeBody(t, b.must(t, http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK, ""))); got != c.before {
						t.Fatalf("before the change the document says %+v, want %+v", got, c.before)
					}
					b.rec.Reset()
					b.must(t, http.MethodPost, k.path, k.body, http.StatusOK, "dry")
					from, to := documentWindow(b.rec.All())
					if to-from < 8 {
						t.Fatalf("the first read of the document is %d statements: too few to change an input between", to-from)
					}
					const events = `SELECT COUNT(*) FROM events`
					for pos := from; pos <= to; pos++ {
						key := fmt.Sprintf("key-%d", pos)
						var body string
						ran := b.commitDuring(t, pos, c.do(b, pos), func() {
							body = b.must(t, http.MethodPost, k.path, k.body, http.StatusOK, key)
						})
						if !ran {
							t.Fatalf("position %d of %d: the change never committed", pos, to)
						}
						doc := decodeBody(t, body)
						if got := readinessOf(doc); got != c.before && got != c.after {
							t.Errorf("position %d of %d: the answer is %+v, neither the state before the change (%+v) nor after it (%+v): %v",
								pos, to, got, c.before, c.after, doc)
						}
						written := b.count(t, events)
						if again := decodeBody(t, b.must(t, http.MethodPost, k.path, k.body, http.StatusOK, key)); fmt.Sprint(again) != fmt.Sprint(doc) {
							t.Errorf("position %d: the replay answered %v, want %v", pos, again, doc)
						}
						if e := b.count(t, events); e != written {
							t.Errorf("position %d: the replay wrote %d events", pos, e-written)
						}
						if err := c.undo(b, pos)(t.Context()); err != nil {
							t.Fatal(err)
						}
					}
				})
			}
		}
	})
}

// TestAKeyedWriteWhoseReadinessInputsNeverSettleIsRolledBackAnd503ThenRetriedOnce: on PostgreSQL, another transaction
// opens an ask on aa-1 (an input of its readiness that is no lease) during every one of the settleReads reads of the
// task document a keyed write answers with. No read is of one state, so the answer is none: the write answers a 503
// whose next says to send the same request with the same Idempotency-Key again, writes no event and stores no key.
// The same request with the same key then runs once and answers a document in which the open asks, the asking
// attention and ready agree (all the asks the other transaction opened are there, the task is not ready), and a third
// send replays it and writes nothing. The writes are a milestone and, of the same rule, a dependency and a move.
func TestAKeyedWriteWhoseReadinessInputsNeverSettleIsRolledBackAnd503ThenRetriedOnce(t *testing.T) {
	forEachLeg(t, func(t *testing.T, leg string, dbs databases) {
		if leg != "postgres" {
			return
		}
		cases := []struct{ name, path, body string }{
			{"a milestone", "/api/v1/tasks/aa-1/milestones", `{"summary":"step"}`},
			{"a dependency", "/api/v1/tasks/aa-1/deps/aa-2", ""},
			{"a move", "/api/v1/tasks/aa-1/move", `{"top":true}`},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				b := newSweepBoard(t, dbs)
				b.must(t, http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"task 2"}`, http.StatusCreated, "")
				const events, keys = `SELECT COUNT(*) FROM events`, `SELECT COUNT(*) FROM idempotency_keys`
				e0, k0 := b.count(t, events), b.count(t, keys)

				var inputs, opened atomic.Int32
				b.rec.OnStatement(func(s storetest.Statement) {
					if s.Kind != storetest.Query || !strings.Contains(s.SQL, "UNION ALL SELECT 'ask'") || inputs.Add(1)%2 != 0 {
						return
					}
					if err := b.sql(fmt.Sprintf(`INSERT INTO asks (id, task_id, actor_id, question, blocking, state, created_at)
						VALUES ('ask-%d', (SELECT id FROM tasks WHERE seq = 1), (SELECT id FROM actors LIMIT 1), 'which?', FALSE, 'open', 1)`,
						opened.Add(1)))(t.Context()); err != nil {
						t.Errorf("open an ask: %v", err)
					}
				})
				refused := b.must(t, http.MethodPost, c.path, c.body, http.StatusServiceUnavailable, "key-1")
				b.rec.OnStatement(nil)
				if int(opened.Load()) != settleReads {
					t.Fatalf("an ask was opened in %d reads, want all %d", opened.Load(), settleReads)
				}
				if next := decodeBody(t, refused)["next"]; !strings.Contains(fmt.Sprint(next), "same Idempotency-Key") {
					t.Errorf("the 503's next = %v, want guidance to send the same request with the same Idempotency-Key: %s", next, refused)
				}
				if e, k := b.count(t, events), b.count(t, keys); e != e0 || k != k0 {
					t.Errorf("after the refused write: %d events, %d keys, want the %d and %d before it", e, k, e0, k0)
				}

				doc := decodeBody(t, b.must(t, http.MethodPost, c.path, c.body, http.StatusOK, "key-1"))
				if got := readinessOf(doc); got.ready || got.asks != settleReads || !got.asking {
					t.Errorf("the retry says %+v, want %d open asks, asking and not ready: %v", got, settleReads, doc)
				}
				written := b.count(t, events)
				if again := decodeBody(t, b.must(t, http.MethodPost, c.path, c.body, http.StatusOK, "key-1")); fmt.Sprint(again) != fmt.Sprint(doc) {
					t.Errorf("the replay answered %v, want %v", again, doc)
				}
				if e := b.count(t, events); e != written {
					t.Errorf("the replay wrote %d more events", e-written)
				}
			})
		}
	})
}
