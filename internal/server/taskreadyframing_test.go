package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/store/storetest"
)

// stagedChange opens a transaction on the second connection, runs query in it and leaves it uncommitted: the
// write is counted (the counter is a sequence) but no reader sees it until the commit that is returned.
func (b sweepBoard) stagedChange(t *testing.T, query string) func(context.Context) error {
	t.Helper()
	ctx, u, err := b.sweeper.Store.BeginUnit(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = u.Rollback() })
	if _, err := b.sweeper.Store.WriterFor(ctx).ExecContext(ctx, b.sweeper.Store.Dialect().Rebind(query)); err != nil {
		t.Fatalf("stage the change: %v", err)
	}
	return func(context.Context) error { return u.Commit() }
}

// commitBeforeStatement runs do with commit called just before the first store statement after the first read of
// the task's inputs (from, counted as commitsAt counts) whose SQL satisfies match, and answers whether it ran.
func (b sweepBoard) commitBeforeStatement(commit func(context.Context) error, from int, match func(storetest.Statement) bool, do func()) bool {
	var n atomic.Int32
	var ran atomic.Bool
	b.rec.OnStatement(func(s storetest.Statement) {
		if s.Kind != storetest.Query && s.Kind != storetest.Exec {
			return
		}
		if int(n.Add(1))-1 >= from && !ran.Load() && match(s) {
			ran.Store(true)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = commit(ctx)
		}
	})
	do()
	b.rec.OnStatement(nil)
	return ran.Load()
}

// TestAKeyedTaskDocumentIsOfOneStateWhenAnAskIsRewrittenToTheSameDelimitedText: on PostgreSQL, a transaction that
// has already rewritten the only open ask of aa-1 (so its write is counted before the keyed milestone reads the
// count for the first time) commits while the document is read, between its task-row read and the attention read
// (and, of the same rule, before the reads of the ask rows that follow). The rewrite moves text across the
// boundary of two adjacent columns, or turns one into the empty string from NULL, so a row text that joined the
// columns with a delimiter, or took NULL for empty, is the same before and after it. The inputs must still read as
// changed: the answer, and its byte-identical replay, show the committed ask in open_asks and in attention, as a
// GET after the commit does, never the old ask in one and the new in the other.
func TestAKeyedTaskDocumentIsOfOneStateWhenAnAskIsRewrittenToTheSameDelimitedText(t *testing.T) {
	forEachLeg(t, func(t *testing.T, leg string, dbs databases) {
		if leg != "postgres" {
			return
		}
		cases := []struct{ name, before, after string }{
			{"text moved across a delimiter between question and details (the finding)",
				`question = 'x|vy', details = 'z'`, `question = 'x', details = 'y|vz'`},
			{"two delimiters moved from the question into the details", // of the same rule
				`question = 'a|vb|vc', details = 'd'`, `question = 'a', details = 'b|vc|vd'`},
			{"an answer NULL made the empty string",
				`answer = NULL`, `answer = ''`},
			{"details with a row separator in it", `details = 'a'`, `details = 'a;lease l 0:'`},
		}
		b := newSweepBoard(t, dbs) // one board for all the cases: a database per case would cost the package its test-time budget
		for i, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				if err := b.sql(`INSERT INTO asks (id, task_id, actor_id, question, blocking, state, created_at)
					VALUES ('ask-frame', (SELECT id FROM tasks WHERE seq = 1), (SELECT id FROM actors LIMIT 1), 'which?', TRUE, 'open', 1)`)(t.Context()); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = b.sql(`DELETE FROM asks WHERE id = 'ask-frame'`)(context.Background()) })
				if err := b.sql(`UPDATE asks SET ` + c.before + ` WHERE id = 'ask-frame'`)(t.Context()); err != nil {
					t.Fatal(err)
				}
				write := func(key string) string {
					return b.must(t, http.MethodPost, "/api/v1/tasks/aa-1/milestones", `{"summary":"step"}`, http.StatusOK, key)
				}
				b.rec.Reset()
				write(fmt.Sprintf("dry-%d", i))
				all := b.rec.All()
				from, _ := documentWindow(all)
				asksRead := func(s storetest.Statement) bool {
					return s.Kind == storetest.Query && !inputsStatement(s) && strings.Contains(s.SQL, "FROM asks k")
				}
				var positions int
				for _, s := range all[from:] {
					if asksRead(s) {
						positions++
					}
				}
				if positions < 2 {
					t.Fatalf("the document reads asks in %d statements after the inputs: too few to commit between them", positions)
				}
				for skip := range 2 { // before the first ask read, and before the second
					key := fmt.Sprintf("key-%d-%d", i, skip)
					seen := 0
					commit := b.stagedChange(t, `UPDATE asks SET `+c.after+` WHERE id = 'ask-frame'`)
					var body string
					b.rec.Reset()
					ran := b.commitBeforeStatement(commit, from, func(s storetest.Statement) bool {
						if !asksRead(s) {
							return false
						}
						seen++
						return seen == skip+1
					}, func() { body = write(key) })
					if !ran {
						t.Fatalf("skip %d: the change never committed during the document", skip)
					}
					reads := 0
					for _, st := range b.rec.All() {
						if inputsStatement(st) {
							reads++
						}
					}
					if reads != 4 {
						t.Errorf("skip %d: the inputs were read %d times, want 4: the first read of the document (two reads of the inputs "+
							"around it) found them changed and is discarded, and the second is the answer", skip, reads)
					}
					got := decodeBody(t, body)
					fresh := decodeBody(t, b.must(t, http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK, ""))
					for _, field := range []string{"ready", "open_asks", "attention"} {
						if g, f := mustJSON(t, got[field]), mustJSON(t, fresh[field]); g != f {
							t.Errorf("skip %d: the answer's %s is %s, but the database after the commit says %s", skip, field, g, f)
						}
					}
					if again := write(key); again != body {
						t.Errorf("skip %d: the replay answered %s, want %s", skip, again, body)
					}
					if err := b.sql(`UPDATE asks SET ` + c.before + ` WHERE id = 'ask-frame'`)(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	})
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}
