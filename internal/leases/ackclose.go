package leases

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// AckExpiredOnTaskIn acknowledges, inside the transaction tx, every expired
// lease on the task taskID that nobody has acknowledged: acked_at now and
// acked_by the actor row actorID, with one lease_acked event per lease whose
// data is {ref, task, on_close: true}. It is the task close's rule, so a task
// that is closed leaves no unacknowledged lease behind. It first expires the
// leases that are due, so one that ran out a moment ago is acknowledged too.
// It touches no other task's lease and no lease that is already acknowledged,
// including one a concurrent writer acknowledged after the read: that lease
// keeps its acknowledger and time, gets no second event, and is not counted.
// It returns how many it acknowledged.
func (s Store) AckExpiredOnTaskIn(ctx context.Context, tx *sql.Tx, actorID, principal, taskID string, now time.Time) (int, error) {
	if _, err := s.expireDueOn(ctx, tx, now, "l.task_id", taskID); err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, s.Store.Dialect().Rebind(selectLease+` WHERE l.task_id = ? AND l.state = 'expired' AND l.acked_at IS NULL ORDER BY l.n`), taskID)
	if err != nil {
		return 0, fmt.Errorf("read expired leases: %w", err)
	}
	expired, err := scanAll(rows)
	if err != nil {
		return 0, err
	}
	acked := 0
	for _, l := range expired {
		data := map[string]any{"ref": l.Ref, "task": l.Task, "on_close": true}
		won, err := s.writeAck(ctx, tx, actorID, principal, l, now, data)
		if err != nil {
			return 0, err
		}
		if won {
			acked++
		}
	}
	return acked, nil
}
