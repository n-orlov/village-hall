package store_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/notes"
	"github.com/n-orlov/village-hall/internal/store"
	"github.com/n-orlov/village-hall/internal/store/storetest"
)

// planOf is the plan the database gives for query with args, one line per step.
func planOf(t *testing.T, s *store.Store, query string, args ...any) []string {
	t.Helper()
	explain := `EXPLAIN QUERY PLAN `
	if s.Dialect().Name() == "postgres" {
		explain = `EXPLAIN `
	}
	rows, err := s.Reader().Query(s.Dialect().Rebind(explain+query), args...)
	if err != nil {
		t.Fatalf("explain %s: %v", query, err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var line string
		if s.Dialect().Name() == "postgres" {
			err = rows.Scan(&line)
		} else {
			var id, parent, unused int
			err = rows.Scan(&id, &parent, &unused, &line)
		}
		if err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return plan
}

// TestTheNoCursorWindowReadsPlanWithoutAScanOfTheNotes is the R9 regression test
// of the `GET /now` read: the two reads that decide where a no-cursor read of
// notes starts (notes.WindowSQL and notes.FromFirstSQL, the ones Store.notBefore
// issues) must each plan as a search of an index, on every database leg, never as
// a scan of the notes table. Without migration 00018's notes(created_at, id) the
// first scans every note, which `now` paid on each request. Run one leg with:
// BOARD_DB_LEG=sqlite|postgres ci/run.sh go test -count=1 -run TestTheNoCursorWindowReads ./internal/store/
func TestTheNoCursorWindowReadsPlanWithoutAScanOfTheNotes(t *testing.T) {
	ctx := context.Background()
	eachLeg(t, func(t *testing.T, leg string) {
		url := "sqlite://" + filepath.Join(t.TempDir(), "board.db")
		if leg == "postgres" {
			url = testPostgres.Load().create(t, "")
		}
		s, err := store.Open(url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		if err := s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := s.Writer().ExecContext(ctx, s.Dialect().Rebind(q), args...); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		exec(`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES (?, ?, 'agent', 1, 1)`, "A1", "a@h")
		// Many notes below the window and a few in it, as a board that has run a while holds.
		const old, inWindow = 6000, 30
		for i := 0; i < old+inWindow; i++ {
			at := int64(1_000 + i)
			if i >= old {
				at = int64(1_000_000 + i)
			}
			exec(`INSERT INTO notes (id, actor_id, summary, created_at) VALUES (?, 'A1', 'n', ?)`, fmt.Sprintf("N%08d", i), at)
		}
		if leg == "postgres" {
			exec(`ANALYZE notes`)
		} else {
			exec(`ANALYZE`)
		}
		reads := map[string][]any{
			notes.WindowSQL:    {int64(1_000_000)},
			notes.FromFirstSQL: {fmt.Sprintf("N%08d", old)},
		}
		for query, args := range reads {
			plan := planOf(t, s, query, args...)
			text := strings.Join(plan, "\n")
			for _, line := range plan {
				if strings.HasPrefix(line, "SCAN notes") || strings.Contains(line, "Seq Scan on notes") {
					t.Errorf("%s plans as a scan of notes:\n%s", query, text)
				}
			}
			if !strings.Contains(text, "SEARCH notes") && !strings.Contains(text, "Index") {
				t.Errorf("%s does not plan as an index search:\n%s", query, text)
			}
		}
		if text := strings.Join(planOf(t, s, notes.WindowSQL, int64(1_000_000)), "\n"); !strings.Contains(text, "notes_created_at") {
			t.Errorf("the window read does not use notes_created_at:\n%s", text)
		}
	})
}

// TestMigration00018NotesCreatedAtIndex: version 17 has no notes_created_at,
// migrating to 18 creates it on (created_at, id), rolling back to 17 drops it and
// migrating again recreates it, on every database leg.
func TestMigration00018NotesCreatedAtIndex(t *testing.T) {
	ctx := context.Background()
	eachLeg(t, func(t *testing.T, leg string) {
		url := "sqlite://" + filepath.Join(t.TempDir(), "board.db")
		if leg == "postgres" {
			url = testPostgres.Load().create(t, "")
		}
		s, err := store.Open(url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		cols := func() string { return strings.Join(indexColumns(t, s, "notes", "notes_created_at"), ",") }
		if err := s.MigrateTo(ctx, 17); err != nil {
			t.Fatal(err)
		}
		if got := cols(); got != "" {
			t.Fatalf("at version 17 notes_created_at has columns %q", got)
		}
		if err := s.MigrateTo(ctx, 18); err != nil {
			t.Fatal(err)
		}
		if got := cols(); got != "created_at,id" {
			t.Errorf("after Up to 18 the index has columns %q, want created_at,id", got)
		}
		if err := s.DownTo(ctx, 17); err != nil {
			t.Fatal(err)
		}
		if got := cols(); got != "" {
			t.Errorf("after Down to 17 the index still has columns %q", got)
		}
		if err := s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		if got := cols(); got != "created_at,id" {
			t.Errorf("after Up again the index has columns %q, want created_at,id", got)
		}
		if v, err := s.SchemaVersion(ctx); err != nil || v != 18 {
			t.Errorf("latest version = %d, %v; want 18", v, err)
		}
	})
}

// notesAccessOK says whether the plan of a statement on the notes table reads
// them only through covering indexes or a range of the id, never through a scan or
// a filter on created_at: on SQLite no `SCAN k`/`SCAN notes`, every search of
// notes a covering index or the id; on Postgres no `Seq Scan on notes`, every
// read of notes index-only or an Index Cond on the id.
func notesAccessOK(leg string, plan []string) []string {
	var bad []string
	for i, line := range plan {
		l := strings.TrimSpace(line)
		if leg == "sqlite" {
			if !strings.Contains(l, " k ") && !strings.Contains(l, " notes ") && !strings.HasSuffix(l, " k") && !strings.HasSuffix(l, " notes") {
				continue
			}
			covered := strings.Contains(l, "COVERING INDEX") || strings.Contains(l, "(id>?") || strings.Contains(l, "(id=?") ||
				strings.Contains(l, "AND id>?") || strings.Contains(l, "AND id>=?")
			if strings.HasPrefix(l, "SCAN") || !covered || strings.Contains(l, "created_at") && !strings.Contains(l, "COVERING INDEX") {
				bad = append(bad, line)
			}
			continue
		}
		if !strings.Contains(l, " on notes") {
			continue
		}
		ok := strings.Contains(l, "Index Only Scan")
		if strings.Contains(l, "Index Scan using") {
			for _, next := range plan[i+1 : min(i+3, len(plan))] {
				if strings.Contains(next, "Index Cond:") && (strings.Contains(next, "(id >") || strings.Contains(next, "(id =")) {
					ok = true
				}
			}
		}
		if !ok {
			bad = append(bad, line)
		}
	}
	return bad
}

// TestTheWholeConcernReadOfAWindowPlansWithoutAScanOfTheNotes is the R9 test of
// the concern read behind `GET /now` and a catch-up with no cursor: every
// statement on notes that Store.Concerning and Store.After issue for a window
// that starts at a bound, as the store ran them (the statements are recorded off
// the database, not copied here), must plan on every database leg without a scan
// of the notes table and without a filter on created_at: the concern counts and
// the count of firstRows through covering indexes or a range of the id, the notes
// query by a range of the id. It does so for a window that holds no note, as an
// idle board has, and for one that holds some, with many notes below the bound.
// Run one leg with: BOARD_DB_LEG=sqlite|postgres ci/run.sh go test -count=1 -run TestTheWholeConcernRead ./internal/store/
func TestTheWholeConcernReadOfAWindowPlansWithoutAScanOfTheNotes(t *testing.T) {
	ctx := context.Background()
	eachLeg(t, func(t *testing.T, leg string) {
		url := "sqlite://" + filepath.Join(t.TempDir(), "board.db")
		if leg == "postgres" {
			url = testPostgres.Load().create(t, "")
		}
		s, rec, err := storetest.Open(url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		if err := s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := s.Writer().ExecContext(ctx, s.Dialect().Rebind(q), args...); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		analyze := func() {
			if leg == "postgres" {
				exec(`VACUUM ANALYZE notes`)
			} else {
				exec(`ANALYZE`)
			}
		}
		exec(`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES (?, ?, 'agent', 1, 1)`, "A1", "a@h")
		const old, inWindow = 6000, 30
		bound := time.UnixMilli(1_000_000)
		post := func(from, to int, at int64) {
			for i := from; i < to; i++ {
				exec(`INSERT INTO notes (id, actor_id, summary, created_at) VALUES (?, 'A1', 'n', ?)`, fmt.Sprintf("N%08d", i), at+int64(i))
			}
		}
		post(0, old, 1_000)
		analyze()
		ns := notes.Store{Store: s}
		concern := notes.Concern{Handle: "a@h", TaskIDs: []string{"T1"}, Resources: []string{"r"}, NotBefore: bound}
		check := func(t *testing.T, window string) {
			t.Helper()
			rec.Reset()
			if _, _, err := ns.Concerning(ctx, concern, 20); err != nil {
				t.Fatal(err)
			}
			if _, _, err := ns.After(ctx, "", bound, 20); err != nil {
				t.Fatal(err)
			}
			seen := map[string]int{}
			for _, st := range rec.All() {
				if st.Kind != storetest.Query || !strings.Contains(st.SQL, "notes") {
					continue
				}
				kind := "other"
				switch {
				case st.SQL == s.Dialect().Rebind(notes.WindowSQL):
					kind = "window"
				case st.SQL == s.Dialect().Rebind(notes.FromFirstSQL):
					kind = "from-first"
				case strings.HasPrefix(st.SQL, "SELECT COUNT(*) FROM (SELECT k.id FROM notes k"):
					kind = "concern-count"
				case strings.HasPrefix(st.SQL, "SELECT COUNT(*) FROM notes k WHERE"):
					kind = "window-count"
				case strings.Contains(st.SQL, "ORDER BY k.id LIMIT"):
					kind = "notes"
				case st.SQL == "SELECT MAX(id) FROM notes":
					kind = "newest"
				}
				seen[kind]++
				args := make([]any, len(st.Args))
				for i, a := range st.Args {
					args[i] = a
				}
				plan := planOf(t, s, st.SQL, args...)
				if kind == "window" {
					continue
				}
				for _, line := range notesAccessOK(leg, plan) {
					t.Errorf("%s window, %s read reads notes through %q:\n%s\n%s", window, kind, line, st.SQL, strings.Join(plan, "\n"))
				}
			}
			for _, kind := range []string{"window", "concern-count", "window-count", "notes"} {
				if seen[kind] == 0 {
					t.Errorf("%s window: the read issued no %s statement on notes (saw %v)", window, kind, seen)
				}
			}
			if want := map[string]string{"empty": "newest", "non-empty": "from-first"}[window]; seen[want] == 0 {
				t.Errorf("%s window: the read issued no %s statement on notes (saw %v)", window, want, seen)
			}
			if seen["other"] != 0 {
				t.Errorf("%s window: statements on notes this test does not know: %v", window, seen)
			}
		}
		t.Run("empty", func(t *testing.T) { check(t, "empty") })
		post(old, old+inWindow, 2_000_000)
		analyze()
		t.Run("non-empty", func(t *testing.T) { check(t, "non-empty") })
	})
}
