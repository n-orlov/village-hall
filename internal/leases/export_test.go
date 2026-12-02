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
		id, err := audit.UpsertActor(ctx, tx, s.Store.Dialect(), actor, now)
		if err != nil {
			return err
		}
		won, err = s.writeAck(ctx, tx, id, principal, stale, now, map[string]any{"ref": stale.Ref, "task": stale.Task})
		return err
	})
	return won, err
}
