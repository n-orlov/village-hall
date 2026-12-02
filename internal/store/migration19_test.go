package store_test

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"testing"

	"github.com/n-orlov/village-hall/internal/store"
)

// TestMigration00019TaskBacklogRank: version 18 has no tasks.backlog_rank,
// migrating to 19 adds it with every existing task at seq * 1024, and rolling
// back to 18 drops it with the other task columns intact. It runs on every
// database leg. The largest seq is the largest a 32-bit seq column holds, so the
// backfill must multiply in 64 bits (its rank is past 2^31) on both dialects.
func TestMigration00019TaskBacklogRank(t *testing.T) {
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
		w, d := s.Writer(), s.Dialect()
		hasRank := func() bool {
			rows, err := s.Reader().Query(`SELECT backlog_rank FROM tasks LIMIT 1`)
			if err == nil {
				_ = rows.Close()
			}
			return err == nil
		}
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := w.ExecContext(ctx, d.Rebind(q), args...); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}

		if err := s.MigrateTo(ctx, 18); err != nil {
			t.Fatal(err)
		}
		if hasRank() {
			t.Fatal("tasks.backlog_rank exists at version 18")
		}
		exec(`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES (?, ?, 'agent', 1, 1)`, "A1", "a@h")
		exec(`INSERT INTO initiatives (id, slug, title, created_by, created_at) VALUES (?, 'aa', 'I', 'A1', 1)`, "I1")
		for _, seq := range []int64{1, 2, math.MaxInt32} {
			exec(`INSERT INTO tasks (id, initiative_id, seq, title, created_by, created_at, updated_at) VALUES (?, 'I1', ?, ?, 'A1', 1, 1)`,
				fmt.Sprintf("T%d", seq), seq, "title")
		}

		if err := s.MigrateTo(ctx, 19); err != nil {
			t.Fatal(err)
		}
		if !hasRank() {
			t.Fatal("migrating to 19 did not add tasks.backlog_rank")
		}
		rows, err := s.Reader().Query(`SELECT seq, backlog_rank FROM tasks ORDER BY seq`)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for rows.Next() {
			var seq, rank int64
			if err := rows.Scan(&seq, &rank); err != nil {
				t.Fatal(err)
			}
			if rank != seq*1024 {
				t.Errorf("task seq %d has backlog_rank %d, want %d", seq, rank, seq*1024)
			}
			n++
		}
		_ = rows.Close()
		if n != 3 {
			t.Fatalf("read %d tasks after the migration, want 3", n)
		}

		if err := s.DownTo(ctx, 18); err != nil {
			t.Fatalf("rolling back to 18: %v", err)
		}
		if hasRank() {
			t.Fatal("tasks.backlog_rank still exists after the roll back")
		}
		var count int
		var title string
		if err := s.Reader().QueryRow(`SELECT COUNT(*), MIN(title) FROM tasks WHERE initiative_id = 'I1' AND created_by = 'A1' AND created_at = 1 AND updated_at = 1`).Scan(&count, &title); err != nil || count != 3 || title != "title" {
			t.Fatalf("tasks after the roll back = %d, %q, %v; want 3 with their columns intact", count, title, err)
		}
		if err := s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		if v, err := s.SchemaVersion(ctx); err != nil || v != 21 {
			t.Fatalf("latest version = %d, %v; want 21", v, err)
		}
	})
}
