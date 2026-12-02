package tasks

import (
	"context"
	"fmt"
	"strings"
)

// inputsSQL reads, in one statement, everything besides the task's leases that its
// document judges ready, blocked and attention by (SPEC 5.3, 6.4): the task's own
// row (status, kind, resolution, update time), every task it depends on and every
// task that depends on it (status, update time), and each of its asks (state). The
// four parts are rows of one result, so they are one state of the database even
// where the statement runs inside a unit of work that is not a snapshot.
const inputsSQL = `SELECT 'task', t.id, t.status || ' ' || t.kind || ' ' || COALESCE(t.resolution, ''),
		CAST(t.updated_at AS TEXT) FROM tasks t WHERE t.id = ?
	UNION ALL SELECT 'dep', o.id, o.status, CAST(o.updated_at AS TEXT)
		FROM task_deps td JOIN tasks o ON o.id = td.blocked_by_task_id WHERE td.task_id = ?
	UNION ALL SELECT 'blocking', o.id, o.status, CAST(o.updated_at AS TEXT)
		FROM task_deps td JOIN tasks o ON o.id = td.task_id WHERE td.blocked_by_task_id = ?
	UNION ALL SELECT 'ask', k.id, k.state, CAST(k.blocking AS TEXT) FROM asks k WHERE k.task_id = ?
	ORDER BY 1, 2`

// InputsOf is the stored state of the task whose id is taskID apart from its
// leases (leases.Store.StateOf), as one comparable string: the task's own status,
// its dependencies and dependents with theirs, and its asks with theirs, read in
// one statement. Two equal InputsOf reads mean none of them changed between the
// reads, so a document built between them judged one state of them.
func (s Store) InputsOf(ctx context.Context, taskID string) (string, error) {
	rows, err := s.Store.ReaderFor(ctx).QueryContext(ctx, s.Store.Dialect().Rebind(inputsSQL), taskID, taskID, taskID, taskID)
	if err != nil {
		return "", fmt.Errorf("read the readiness inputs of a task: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var b strings.Builder
	for rows.Next() {
		var kind, id, state, at string
		if err := rows.Scan(&kind, &id, &state, &at); err != nil {
			return "", fmt.Errorf("read the readiness inputs of a task: %w", err)
		}
		fmt.Fprintf(&b, "%s %s %s %s;", kind, id, state, at)
	}
	return b.String(), rows.Err()
}
