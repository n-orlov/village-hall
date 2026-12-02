package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/n-orlov/village-hall/internal/store"
)

// snapshotBoard is a database on one leg with the table probe, and the count of its rows as one read sees it.
type snapshotBoard struct {
	t *testing.T
	s *store.Store
}

func newSnapshotBoard(t *testing.T, leg string) snapshotBoard {
	t.Helper()
	url := "sqlite://" + filepath.Join(t.TempDir(), "board.db")
	if leg == "postgres" {
		url = testPostgres.Load().create(t, "")
	}
	s, err := store.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	b := snapshotBoard{t: t, s: s}
	b.insert(context.Background())
	return b
}

// insert adds one probe row through the writer ctx names, committed at once outside a unit.
func (b snapshotBoard) insert(ctx context.Context) {
	b.t.Helper()
	if _, err := b.s.WriterFor(ctx).ExecContext(ctx, `CREATE TABLE IF NOT EXISTS probe (x INTEGER)`); err != nil {
		b.t.Fatal(err)
	}
	if _, err := b.s.WriterFor(ctx).ExecContext(ctx, `INSERT INTO probe (x) VALUES (1)`); err != nil {
		b.t.Fatal(err)
	}
}

// rows is the number of probe rows a read made under ctx sees.
func (b snapshotBoard) rows(ctx context.Context) int {
	b.t.Helper()
	var n int
	if err := b.s.ReaderFor(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM probe`).Scan(&n); err != nil {
		b.t.Fatal(err)
	}
	return n
}

// TestASnapshotReadsOneStateOfTheDatabaseOnEveryLeg: every read under a Snapshot sees what was committed at its
// first read and nothing committed after it, while a read outside sees the commit; a Snapshot inside it is the
// same snapshot; a Snapshot under a unit of work reads in the unit; the context a Snapshot handed out reads from
// the pool once it has returned; f's error is Snapshot's; and a snapshot that cannot begin says so.
func TestASnapshotReadsOneStateOfTheDatabaseOnEveryLeg(t *testing.T) {
	eachLeg(t, func(t *testing.T, leg string) {
		bg := context.Background()

		t.Run("a commit after the first read is in no read of the snapshot", func(t *testing.T) {
			b := newSnapshotBoard(t, leg)
			var kept context.Context
			err := b.s.Snapshot(bg, func(ctx context.Context) error {
				kept = ctx
				if n := b.rows(ctx); n != 1 {
					t.Errorf("first read = %d rows, want 1", n)
				}
				b.insert(bg)
				if n := b.rows(bg); n != 2 {
					t.Errorf("a read outside the snapshot = %d rows, want 2: the commit is there", n)
				}
				if n := b.rows(ctx); n != 1 {
					t.Errorf("second read in the snapshot = %d rows, want 1: it must not see a later commit", n)
				}
				return b.s.Snapshot(ctx, func(inner context.Context) error {
					if n := b.rows(inner); n != 1 {
						t.Errorf("a snapshot inside the snapshot = %d rows, want 1: it is the same snapshot", n)
					}
					return nil
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			if n := b.rows(kept); n != 2 {
				t.Errorf("the snapshot's context after Snapshot returned = %d rows, want 2: it reads from the pool again", n)
			}
		})

		t.Run("under a unit of work the snapshot reads in the unit", func(t *testing.T) {
			b := newSnapshotBoard(t, leg)
			uctx, unit, err := b.s.BeginUnit(bg)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = unit.Rollback() }()
			if !b.s.InUnit(uctx) || b.s.InUnit(bg) {
				t.Errorf("InUnit = %v under the unit and %v outside, want true and false", b.s.InUnit(uctx), b.s.InUnit(bg))
			}
			b.insert(uctx)
			err = b.s.Snapshot(uctx, func(ctx context.Context) error {
				if n := b.rows(ctx); n != 2 {
					t.Errorf("a snapshot under the unit = %d rows, want 2: it sees the unit's own write", n)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := unit.Rollback(); err != nil {
				t.Fatal(err)
			}
			if b.s.InUnit(uctx) {
				t.Error("InUnit = true once the unit has rolled back")
			}
			if n := b.rows(bg); n != 1 {
				t.Errorf("after the unit rolled back = %d rows, want 1", n)
			}
		})

		t.Run("f's error is Snapshot's, and a snapshot that cannot begin says so", func(t *testing.T) {
			b := newSnapshotBoard(t, leg)
			sentinel := errors.New("refused")
			if err := b.s.Snapshot(bg, func(context.Context) error { return sentinel }); !errors.Is(err, sentinel) {
				t.Errorf("Snapshot = %v, want f's error", err)
			}
			cancelled, cancel := context.WithCancel(bg)
			cancel()
			ran := false
			err := b.s.Snapshot(cancelled, func(context.Context) error { ran = true; return nil })
			if err == nil || !strings.Contains(err.Error(), "begin a read snapshot") || ran {
				t.Errorf("Snapshot on a cancelled context = %v (f ran = %v), want the begin refused and f not run", err, ran)
			}
		})
	})
}
