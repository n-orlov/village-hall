package store_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/initiatives"
	"github.com/n-orlov/village-hall/internal/leases"
	"github.com/n-orlov/village-hall/internal/store"
	"github.com/n-orlov/village-hall/internal/store/storetest"
	"github.com/n-orlov/village-hall/internal/tasks"
)

// TestClosesAcrossTwoExpiryDeadlinesBothCommit: task aa-1 holds the 60 s lease L1 and aa-2 the 120 s lease L2. The
// close of aa-2, a second after L1 ran out and before L2 does, is held just before its first write to its own lease
// L2 (the statement that ends it). The close of aa-1 starts after both deadlines and the hold is released once it
// has finished or is waiting on a lock. A close that expired every due lease of the board, L1 included, held L1's row
// at the hold, while the close of aa-1 skipped L1, locked the newly due L2 and then waited on L1 to acknowledge it:
// the two waited on each other, and PostgreSQL ends such a cycle (40P01) by failing one of them. Both commit, with
// one lease_acked, one lease_ended, two task_closed and at most one lease_expired per lease.
func TestClosesAcrossTwoExpiryDeadlinesBothCommit(t *testing.T) {
	withPostgresOn(t, func(t *testing.T) {
		url := newPostgresDatabase(t)
		st, rec, err := storetest.Open(url)
		mustOK(t, err)
		t.Cleanup(func() { _ = st.Close() })
		clock := &ackClock{now: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ts := tasks.Store{Store: st, Now: clock.Now}
		ls := leases.Store{Store: st, Now: clock.Now}
		op := audit.Actor{Handle: "op@host", Operator: true}
		_, err = (initiatives.Store{Store: st, Now: clock.Now}).Create(ctx, op, "key:x", initiatives.New{Slug: "aa", Title: "I"})
		mustOK(t, err)
		refs := map[string]string{}
		for i, ttl := range []int64{60, 120} {
			task := fmt.Sprintf("aa-%d", i+1)
			_, err = ts.Create(ctx, op, "key:x", tasks.New{Initiative: "aa", Title: task})
			mustOK(t, err)
			res, err := ls.Start(ctx, audit.Actor{Handle: fmt.Sprintf("holder%d@host", i+1)}, "key:x", leases.Start{Task: task, Intent: "work", TTL: &ttl})
			mustOK(t, err)
			refs[task] = res.Lease.ID
		}
		before := leaseEventCounts(t, st)

		paused, release := make(chan struct{}), make(chan struct{})
		var once, unblock sync.Once
		releaseHold := func() { unblock.Do(func() { close(release) }) }
		defer releaseHold()
		rec.OnStatement(func(s storetest.Statement) {
			if s.Kind != storetest.Exec || !strings.Contains(s.SQL, "UPDATE leases SET state = 'ended'") || !strings.Contains(fmt.Sprint(s.Args), refs["aa-2"]) {
				return
			}
			once.Do(func() {
				close(paused)
				<-release
			})
		})
		defer rec.OnStatement(nil)

		clock.add(61 * time.Second)
		first := goRun(func() error {
			_, err := ts.Close(ctx, audit.Actor{Handle: "first@host"}, "key:first", "aa-2", "dropped")
			return err
		})
		select {
		case <-paused:
		case err := <-first:
			t.Fatalf("the close of aa-2 ended before it wrote its lease: %v", err)
		case <-ctx.Done():
			t.Fatal("the close of aa-2 never reached its write to its lease")
		}
		clock.add(60 * time.Second)
		second := goRun(func() error {
			_, err := ts.Close(ctx, audit.Actor{Handle: "second@host"}, "key:second", "aa-1", "dropped")
			return err
		})
		var secondErr error
		secondFinished := false
	wait:
		for ctx.Err() == nil {
			select {
			case secondErr = <-second:
				secondFinished = true
				break wait
			default:
			}
			var waiting int
			mustOK(t, st.Reader().QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting))
			if waiting > 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		releaseHold()
		if !secondFinished {
			secondErr = awaitErr(ctx, second)
		}
		if secondErr != nil {
			t.Errorf("the close of aa-1: %v", secondErr)
		}
		if err := awaitErr(ctx, first); err != nil {
			t.Errorf("the close of aa-2: %v", err)
		}
		got := leaseEventCounts(t, st)
		for typ, want := range map[string]int{leases.EventAcked: 1, leases.EventEnded: 1, tasks.EventClosed: 2} {
			if d := got.byType[typ] - before.byType[typ]; d != want {
				t.Errorf("%s events appended: %d, want %d", typ, d, want)
			}
		}
		for ref, n := range got.expiredBy {
			if n > 1 {
				t.Errorf("lease %s has %d lease_expired events, want at most 1", ref, n)
			}
		}
	})
}

// awaitErr is the write's error, or the context's when it has not ended by its deadline.
func awaitErr(ctx context.Context, done <-chan error) error {
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

type leaseEvents struct {
	byType    map[string]int
	expiredBy map[string]int
}

// leaseEventCounts counts the events by type, and the lease_expired events by lease.
func leaseEventCounts(t *testing.T, st *store.Store) leaseEvents {
	t.Helper()
	out := leaseEvents{byType: map[string]int{}, expiredBy: map[string]int{}}
	rows, err := st.Reader().QueryContext(context.Background(), `SELECT type, COALESCE(ref_id, '') FROM events`)
	mustOK(t, err)
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var typ, ref string
		mustOK(t, rows.Scan(&typ, &ref))
		out.byType[typ]++
		if typ == leases.EventExpired {
			out.expiredBy[ref]++
		}
	}
	mustOK(t, rows.Err())
	return out
}
