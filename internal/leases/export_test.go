package leases

import (
	"context"
	"database/sql"
	"time"

	"github.com/n-orlov/village-hall/internal/audit"
)

// AckStale acknowledges the lease stale, as read earlier by a writer that has
// not yet written, as actor at now with the event data of a manual
// acknowledgement. It reports whether that write took effect.
func (s Store) AckStale(ctx context.Context, actor audit.Actor, principal string, stale Lease, now time.Time) (bool, error) {
	var won bool
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		won, err = s.ackAs(ctx, tx, actor, principal, stale, now, map[string]any{"ref": stale.Ref, "task": stale.Task})
		return err
	})
	return won, err
}

// ListAt is List judged at now without expiring the due leases first, so it reads
// a lease whose expiry has not been recorded.
func (s Store) ListAt(ctx context.Context, q Query, now time.Time) (Page, error) {
	return s.listAt(ctx, q, now)
}

// CurrentAt is Current judged at now without expiring the due leases first.
func (s Store) CurrentAt(ctx context.Context, ref string, now time.Time) (Lease, error) {
	return s.currentAt(ctx, ref, now)
}
