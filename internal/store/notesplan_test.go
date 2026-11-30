package store_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/n-orlov/village-hall/internal/notes"
	"github.com/n-orlov/village-hall/internal/store"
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
