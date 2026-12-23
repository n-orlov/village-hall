package server

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/leases"
	"github.com/n-orlov/village-hall/internal/store"
)

// dumpEveryRow is every column of every row of every table of st, as text under
// a heading per table: raw row equality, nothing summarised.
func dumpEveryRow(t *testing.T, st *store.Store, leg string) string {
	t.Helper()
	ctx := context.Background()
	q := `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`
	if leg == "postgres" {
		q = `SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_type = 'BASE TABLE' ORDER BY table_name`
	}
	var tables []string
	rows, err := st.Reader().QueryContext(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	_ = rows.Close()
	var out strings.Builder
	for _, table := range tables {
		lines := tableRows(t, st.Reader(), table)
		fmt.Fprintf(&out, "== %s (%d rows)\n%s", table, len(lines), strings.Join(lines, ""))
	}
	return out.String()
}

func tableRows(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `SELECT * FROM `+table) //nolint:gosec // table is a name read from the database catalog, never input
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, fmt.Sprintf("%q\n", fmt.Sprintf("%v", vals)))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return lines
}

// quietBoard is a board with no sweeper (the handler under test starts none, so
// nothing writes between the requests): initiatives aa (tasks aa-1 to aa-4) and
// bb (bb-1), one lease on aa-2 that was already expired and marked so (its task
// is stranded), and live leases on aa-1 and bb-1 that ran out a minute ago but
// are not marked expired yet.
func quietBoard(t *testing.T, dbs databases, leg string) (*keyServer, func() string) {
	t.Helper()
	s := newKeyServerOn(t, dbs.New(t), keyServerBuild)
	s.create("aa", "")
	s.create("bb", "")
	for _, title := range []string{"one", "two", "three", "four"} {
		s.task(fmt.Sprintf(`{"initiative":"aa","title":%q}`, title))
	}
	s.task(`{"initiative":"bb","title":"other"}`)
	ls := &leases.Store{Store: s.st}
	backdate := func(n int) {
		t.Helper()
		if _, err := s.st.Writer().ExecContext(context.Background(), s.st.Dialect().Rebind(`UPDATE leases SET expires_at = ? WHERE n = ?`),
			store.EncodeTime(time.Now().Add(-time.Minute)), n); err != nil {
			t.Fatal(err)
		}
	}
	start := func(task string) {
		t.Helper()
		if rec := s.send(http.MethodPost, "/api/v1/leases", fmt.Sprintf(`{"task":%q,"intent":"work"}`, task), "codex@host"); rec.Code != http.StatusCreated {
			t.Fatalf("lease on %s = %d %s", task, rec.Code, rec.Body)
		}
	}
	start("aa-2")
	backdate(1)
	if n, err := ls.ExpireDue(context.Background()); err != nil || n != 1 {
		t.Fatalf("ExpireDue = %d, %v; want the one stranded lease", n, err)
	}
	// a lease start expires the due ones, so both start before either runs out
	start("aa-1")
	start("bb-1")
	backdate(2)
	backdate(3)
	return s, func() string { return dumpEveryRow(t, s.st, leg) }
}

// TestAMoveThatKeepsTheOrderWritesNothingEvenWithDueLeasesOnEveryLeg: the request
// has no sweeper beside it, leases are due for expiry (on the moved task, on its
// neighbour's initiative and stranded), and the answer needs the derived
// fields; it is 200 with the task document, and every row of every table is
// as it was, on both database legs.
func TestAMoveThatKeepsTheOrderWritesNothingEvenWithDueLeasesOnEveryLeg(t *testing.T) {
	t.Parallel()
	forEachLeg(t, func(t *testing.T, leg string, dbs databases) {
		cases := []struct{ name, ref, body string }{
			{"top of the first task", "aa-1", `{"top":true}`},
			{"bottom of the last task", "aa-4", `{"bottom":true}`},
			{"before the next task", "aa-2", `{"before":"aa-3"}`},
			{"after the previous task", "aa-3", `{"after":"aa-2"}`},
			// cases of the same rule the finding did not list
			{"before the next task, on the first", "aa-1", `{"before":"aa-2"}`},
			{"after the previous task, on the last", "aa-4", `{"after":"aa-3"}`},
			{"the stranded task, in place", "aa-2", `{"after":"aa-1"}`},
			{"the only task of its initiative, to the top", "bb-1", `{"top":true}`},
			{"the only task of its initiative, to the bottom", "bb-1", `{"bottom":true}`},
			{"a key written in capitals", "aa-1", `{"TOP":true}`},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel() // each case has a board of its own
				s, dump := quietBoard(t, dbs, leg)
				before := dump()
				rec := s.send(http.MethodPost, "/api/v1/tasks/"+c.ref+"/move", c.body, "mover@laptop")
				if rec.Code != http.StatusOK {
					t.Fatalf("move %s %s = %d %s, want 200", c.ref, c.body, rec.Code, rec.Body)
				}
				doc := decode(t, rec)
				if doc["ref"] != c.ref {
					t.Errorf("document ref = %v, want %s", doc["ref"], c.ref)
				}
				if live, ok := doc["live_leases"].([]any); !ok || len(live) != 0 {
					t.Errorf("live_leases = %#v, want an empty list (the leases ran out)", doc["live_leases"])
				}
				// a lease past its deadline is expired in effect, written or not: aa-1 and bb-1 (due, not marked) are
				// stranded as aa-2 is (marked), and none of the three is ready, as the next ordinary read says
				strandedRef := c.ref == "aa-1" || c.ref == "aa-2" || c.ref == "bb-1"
				if _, stranded := doc["stranded_lease"]; stranded != strandedRef {
					t.Errorf("stranded_lease present = %v for %s, want %v", stranded, c.ref, strandedRef)
				}
				if doc["ready"] != !strandedRef {
					t.Errorf("ready = %v for %s, want %v", doc["ready"], c.ref, !strandedRef)
				}
				if after := dump(); after != before {
					t.Errorf("the move wrote rows\nbefore:\n%s\nafter:\n%s", before, after)
				}
				// the leases were due all along: an ordinary read expires them
				if rec := s.send(http.MethodGet, "/api/v1/tasks/aa-3", "", "claude@host"); rec.Code != http.StatusOK {
					t.Fatalf("GET aa-3 = %d", rec.Code)
				}
				if got := s.eventCount("lease_expired"); got != 3 {
					t.Errorf("%d lease_expired events after an ordinary read, want 3: the leases were due", got)
				}
			})
		}
	})
}

// TestAMoveThatChangesTheOrderStillAnswersWithoutExpiringLeasesOnEveryLeg: the
// move writes its rank and its one task_moved event and nothing else, so a due
// lease stays as it was and is left out of live_leases.
func TestAMoveThatChangesTheOrderStillAnswersWithoutExpiringLeasesOnEveryLeg(t *testing.T) {
	t.Parallel()
	forEachLeg(t, func(t *testing.T, leg string, dbs databases) {
		s, _ := quietBoard(t, dbs, leg)
		rec := s.send(http.MethodPost, "/api/v1/tasks/aa-1/move", `{"bottom":true}`, "mover@laptop")
		if rec.Code != http.StatusOK {
			t.Fatalf("move = %d %s", rec.Code, rec.Body)
		}
		if live, ok := decode(t, rec)["live_leases"].([]any); !ok || len(live) != 0 {
			t.Errorf("live_leases = %v, want none", live)
		}
		if got := s.eventCount("task_moved"); got != 1 {
			t.Errorf("%d task_moved events, want 1", got)
		}
		if got := s.eventCount("lease_expired"); got != 1 {
			t.Errorf("%d lease_expired events after a move, want only the one written before it", got)
		}
	})
}

// eventCount counts the events of a type.
func (s *keyServer) eventCount(typ string) int {
	s.t.Helper()
	var n int
	if err := s.st.Reader().QueryRowContext(context.Background(),
		s.st.Dialect().Rebind(`SELECT count(*) FROM events WHERE type = ?`), typ).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}
