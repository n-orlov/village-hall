package store_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/n-orlov/village-hall/internal/store"
)

// inputTables are the tables a task document is built from (tasks.Store.InputsOf reads exactly these, which
// internal/tasks TestInputsOfReadsTheTablesWhoseWritesAreCounted holds), sorted.
var inputTables = []string{"actors", "asks", "initiative_tags", "lease_resources", "leases", "task_deps", "task_tags", "tasks"}

// TestMigration00020CountsEveryWriteToATaskDocumentsInputsByAnyOtherTransaction: on Postgres, migration 00020 puts
// the write count on exactly the tables a task document is built from, and ForeignInputWrites, read inside a unit of
// work, advances by one for each statement another transaction writes to any of them: an insert, an update, a
// delete, a write that matches no row, and a write not yet committed (counted when made, so a change made and undone
// by others while a unit reads is never missed), and a write rolled back. It does not advance for the unit's own
// writes, nor for a write to a table that is none of them (events, initiatives). Migration 00021 adds
// lease_resources, every statement of which counts, and actors, an update of which counts once per row whose columns
// other than last_seen_at change (a way back, a kind), so the last_seen_at every request moves, or a way back sent
// again unchanged, is no write to any document's inputs. Rolling back to 19 removes the
// count, its function and its triggers, and migrating again restores them. On SQLite, where a unit holds the one
// write lock, it is 0 whatever is written.
func TestMigration00020CountsEveryWriteToATaskDocumentsInputsByAnyOtherTransaction(t *testing.T) {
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
		w, d := s.Writer(), s.Dialect()
		exec := func(q string) {
			t.Helper()
			if _, err := w.ExecContext(ctx, d.Rebind(q)); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		exec(`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ('A1', 'a@h', 'agent', 1, 1)`)
		exec(`INSERT INTO initiatives (id, slug, title, created_by, created_at) VALUES ('I1', 'aa', 'I', 'A1', 1)`)
		exec(`INSERT INTO tasks (id, initiative_id, seq, title, created_by, created_at, updated_at) VALUES ('T1', 'I1', 1, 't', 'A1', 1, 1)`)
		exec(`INSERT INTO tasks (id, initiative_id, seq, title, created_by, created_at, updated_at) VALUES ('T2', 'I1', 2, 't', 'A1', 1, 1)`)
		exec(`INSERT INTO actors (id, handle, kind, way_back, first_seen_at, last_seen_at) VALUES ('A2', 'b@h', 'agent', 'old', 1, 1)`)
		exec(`INSERT INTO leases (id, task_id, actor_id, intent, ttl_seconds, started_at, renewed_at, expires_at, state)
			VALUES ('L1', 'T2', 'A2', 'w', 60, 1, 1, 61, 'live')`)

		unitCtx, unit, err := s.BeginUnit(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = unit.Rollback() }()
		count := func() int64 {
			t.Helper()
			n, err := s.ForeignInputWrites(unitCtx)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		if leg != "postgres" {
			// the unit holds the one write lock, so no other connection can write while it is open
			if _, err := s.WriterFor(unitCtx).ExecContext(unitCtx, `UPDATE tasks SET title = 'mine' WHERE id = 'T1'`); err != nil {
				t.Fatal(err)
			}
			if got := count(); got != 0 {
				t.Errorf("on SQLite the count is %d, want 0", got)
			}
			return
		}
		// the unit's own writes, to a table counted and to one not
		ownWrite := func() {
			for _, q := range []string{`UPDATE tasks SET title = 'mine' WHERE id = 'T1'`, `INSERT INTO task_tags (task_id, tag) VALUES ('T1', 'own')`,
				`UPDATE actors SET way_back = 'mine' WHERE id = 'A1'`} {
				if _, err := s.WriterFor(unitCtx).ExecContext(unitCtx, d.Rebind(q)); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
		}
		cases := []struct {
			name    string
			write   func()
			counted bool
		}{
			{"an insert into task_deps", func() { exec(`INSERT INTO task_deps (task_id, blocked_by_task_id) VALUES ('T1', 'T2')`) }, true},
			{"a delete from task_deps", func() { exec(`DELETE FROM task_deps WHERE task_id = 'T1'`) }, true},
			{"an update of a task", func() { exec(`UPDATE tasks SET title = 'x' WHERE id = 'T2'`) }, true},
			{"an update of leases that matches no row", func() { exec(`UPDATE leases SET intent = 'x' WHERE task_id = 'none'`) }, true},
			{"an insert into asks", func() {
				exec(`INSERT INTO asks (id, task_id, actor_id, question, blocking, state, created_at) VALUES ('K1', 'T2', 'A1', 'q', FALSE, 'open', 1)`)
			}, true},
			{"an insert into initiative_tags", func() { exec(`INSERT INTO initiative_tags (initiative_id, tag) VALUES ('I1', 'home')`) }, true},
			{"a delete from task_tags", func() { exec(`DELETE FROM task_tags WHERE task_id = 'T2'`) }, true},
			{"an insert into lease_resources", func() { exec(`INSERT INTO lease_resources (lease_id, resource) VALUES ('L1', 'repo:a')`) }, true},
			{"a delete from lease_resources", func() { exec(`DELETE FROM lease_resources WHERE lease_id = 'L1'`) }, true},
			{"an actor's way back changed", func() { exec(`UPDATE actors SET way_back = 'new', last_seen_at = 2 WHERE id = 'A2'`) }, true},
			{"an actor's kind changed", func() { exec(`UPDATE actors SET kind = 'operator' WHERE id = 'A2'`) }, true},
			{"an actor's last_seen_at alone moved, and its way back sent again unchanged", func() {
				exec(`UPDATE actors SET last_seen_at = 3 WHERE id = 'A2'`)
				exec(`UPDATE actors SET last_seen_at = 4, way_back = 'new' WHERE id = 'A2'`)
				exec(`UPDATE actors SET way_back = 'x' WHERE id = 'none'`)
			}, false},
			{"the unit's own writes", ownWrite, false},
			{"a write to events and initiatives", func() {
				exec(`UPDATE initiatives SET title = 'J' WHERE id = 'I1'`)
				exec(`DELETE FROM events WHERE n < 0`)
			}, false},
		}
		last := count()
		for _, c := range cases {
			c.write()
			want := last
			if c.counted {
				want = last + 1
			}
			if got := count(); got != want {
				t.Errorf("after %s the count is %d, want %d", c.name, got, want)
			}
			last = count()
		}
		// a write another transaction has made but not committed, and then rolls back, counts once, when made
		tx, err := w.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, d.Rebind(`UPDATE asks SET mode = mode WHERE task_id = 'T2'`)); err != nil {
			t.Fatal(err)
		}
		want := last + 1
		if got := count(); got != want {
			t.Errorf("after a write not yet committed the count is %d, want %d", got, want)
		}
		_ = tx.Rollback()
		if got := count(); got != want {
			t.Errorf("after that write rolled back the count is %d, want %d", got, want)
		}
		_ = unit.Rollback()

		triggered := func() []string {
			t.Helper()
			rows, err := s.Reader().QueryContext(ctx, `SELECT c.relname FROM pg_trigger g JOIN pg_class c ON c.oid = g.tgrelid
				WHERE g.tgname = 'count_input_write' ORDER BY c.relname`)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			var names []string
			for rows.Next() {
				var n string
				if err := rows.Scan(&n); err != nil {
					t.Fatal(err)
				}
				names = append(names, n)
			}
			return names
		}
		if got := triggered(); !reflect.DeepEqual(got, inputTables) {
			t.Errorf("the write count is on %v, want exactly the tables a task document is built from, %v", got, inputTables)
		}
		if err := s.DownTo(ctx, 19); err != nil {
			t.Fatalf("rolling back to 19: %v", err)
		}
		var objects int
		if err := s.Reader().QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM pg_trigger WHERE tgname = 'count_input_write')
			+ (SELECT COUNT(*) FROM pg_proc WHERE proname = 'count_input_write')
			+ (SELECT COUNT(*) FROM pg_class WHERE relname = 'input_writes')`).Scan(&objects); err != nil || objects != 0 {
			t.Errorf("after rolling back to 19, %d of the count's objects remain (%v)", objects, err)
		}
		exec(`UPDATE tasks SET title = 'y' WHERE id = 'T2'`)
		if err := s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		if got := triggered(); !reflect.DeepEqual(got, inputTables) {
			t.Errorf("migrated again, the write count is on %v, want %v", got, inputTables)
		}
	})
}
