package store_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/store"
)

// TestAUnitReadsOneStateOnSQLiteAndTheLatestCommitOnPostgres: a unit has read the table probe empty when another
// connection writes a row to it. On SQLite the unit holds the database's one write lock from its start, so that write
// cannot commit while the unit is open and the unit reads probe empty again: UnitReadsOneState is true. On Postgres it
// commits, and the unit's next statement reads its row: UnitReadsOneState is false. Either way what the unit reads
// again is what UnitReadsOneState says it will read.
func TestAUnitReadsOneStateOnSQLiteAndTheLatestCommitOnPostgres(t *testing.T) {
	eachLeg(t, func(t *testing.T, leg string) {
		url := "sqlite://" + filepath.Join(t.TempDir(), "board.db")
		if leg == "postgres" {
			url = testPostgres.Load().create(t, "")
		}
		s, other := openStoreAt(t, url), openStoreAt(t, url)
		if _, err := s.Writer().Exec(`CREATE TABLE probe (x INTEGER)`); err != nil {
			t.Fatal(err)
		}
		ctx, u, err := s.BeginUnit(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = u.Rollback() }()
		count := func() int {
			t.Helper()
			var n int
			if err := s.ReaderFor(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM probe`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		if n := count(); n != 0 {
			t.Fatalf("the unit's first read = %d rows, want 0", n)
		}
		short, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		_, err = other.WriterFor(short).ExecContext(short, `INSERT INTO probe (x) VALUES (1)`)
		if committed := err == nil; committed == (leg == "sqlite") {
			t.Fatalf("on %s another connection's write while the unit is open = %v", leg, err)
		}
		again := count()
		if want := leg == "sqlite"; s.UnitReadsOneState() != want || (again == 0) != want {
			t.Errorf("on %s UnitReadsOneState = %v and the unit's second read = %d rows, want %v, and the first read's 0 again only when it is true",
				leg, s.UnitReadsOneState(), again, want)
		}
	})
}

// openStoreAt opens the store at url, closed when t ends.
func openStoreAt(t *testing.T, url string) *store.Store {
	t.Helper()
	s, err := store.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
