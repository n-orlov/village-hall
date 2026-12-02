package tasks

import (
	"context"
	"fmt"
	"strings"
)

// The columns of the rows a task document is built from, each table's every
// column (a test holds the lists against the schema): a change to any of them is a change InputsOf sees, so
// no column the document shows or judges by (an ask's poll_seen_at behind
// asker_waiting, a lease's intent, a dependency's title) is left out by name.
var (
	taskInputColumns = []string{"n", "id", "initiative_id", "seq", "title", "description", "kind", "status", "resolution",
		"planned_start", "planned_end", "cadence_seconds", "next_check_at", "external_refs", "created_by", "created_at",
		"updated_at", "done_at", "done_by", "closed_at", "closed_by", "backlog_rank"}
	askInputColumns = []string{"n", "id", "task_id", "initiative_id", "actor_id", "question", "details", "options", "mode",
		"blocking", "state", "answer", "answered_by", "on_behalf_of", "channel", "created_at", "answered_at", "withdrawn_at",
		"withdraw_reason", "poll_seen_at", "ended_at", "end_commit_ns"}
	leaseInputColumns = []string{"n", "id", "task_id", "actor_id", "intent", "ttl_seconds", "started_at", "renewed_at",
		"expires_at", "state", "ended_at", "ended_by", "outcome", "acked_at", "acked_by", "notice"}
	// actorInputColumns are every column of an actor but last_seen_at, the stamp every write of the actor
	// moves and no document shows: a holder's way back (a lease's or the stranded lease's) and an actor's kind
	// (behind the tag marks) are read from an actor row, so a change to either is a change InputsOf sees.
	// Migration 00021_actor_input_writes counts a write to an actor exactly when one of these columns changes.
	actorInputColumns = []string{"n", "id", "handle", "kind", "display_name", "host", "way_back", "meta", "first_seen_at",
		"protocol_seen", "origin"}
)

// framed is the SQL text of one value expr, framed so that no two different
// values, and no two different sequences of values, have the same text: its
// length in characters, a colon and the text itself (so a delimiter inside the
// text is only text), or a single '-' for NULL (so a NULL and an empty string
// differ: the empty string is '0:').
func framed(expr string) string {
	return fmt.Sprintf("COALESCE(LENGTH(CAST(%[1]s AS TEXT)) || ':' || CAST(%[1]s AS TEXT), '-')", expr)
}

// rowText is the SQL text of every column of the row alias a, in order, as one
// value: each column framed (framed), so the row's text reads back as exactly
// its columns and no other row has it.
func rowText(a string, cols []string) string {
	parts := make([]string, len(cols))
	for i, c := range cols {
		parts[i] = framed(a + "." + c)
	}
	return strings.Join(parts, " || ")
}

// inputsSQL reads, in one statement, every row a document of the task (the
// one parameter, bound once through the CTE) is built from besides what is
// fixed once written (initiative slugs): the task's own row, its asks and its
// leases with every column, and the resources of those leases; each task it
// depends on or that depends on it (as a 'dep' or a 'blocking' row, so a
// dependency added, removed or turned round is seen) with every column; the own
// tags of the task and those tasks, their initiatives' tags, and the holder of
// every lease of the linked tasks (their tag marks); and every actor any of those
// task, ask and lease rows names (actorInputColumns: the holders' way backs and
// kinds, the handles of the creator, the closer and the answerer). The parts are
// rows of one result, so they are one state of the database even where the
// statement runs inside a unit of work that is not a snapshot.
var inputsSQL = `WITH subject AS (SELECT id FROM tasks WHERE id = ?),
	linked AS (SELECT 'dep' AS side, td.blocked_by_task_id AS id FROM task_deps td JOIN subject s ON td.task_id = s.id
		UNION ALL SELECT 'blocking', td.task_id FROM task_deps td JOIN subject s ON td.blocked_by_task_id = s.id),
	shown AS (SELECT id FROM subject UNION SELECT id FROM linked),
	named AS (SELECT t.created_by AS id FROM tasks t JOIN subject s ON s.id = t.id
		UNION SELECT t.done_by FROM tasks t JOIN subject s ON s.id = t.id
		UNION SELECT t.closed_by FROM tasks t JOIN subject s ON s.id = t.id
		UNION SELECT k.actor_id FROM asks k JOIN subject s ON s.id = k.task_id
		UNION SELECT k.answered_by FROM asks k JOIN subject s ON s.id = k.task_id
		UNION SELECT k.on_behalf_of FROM asks k JOIN subject s ON s.id = k.task_id
		UNION SELECT l.actor_id FROM leases l JOIN shown w ON w.id = l.task_id
		UNION SELECT l.ended_by FROM leases l JOIN shown w ON w.id = l.task_id
		UNION SELECT l.acked_by FROM leases l JOIN shown w ON w.id = l.task_id)
	SELECT 'task', t.id, ` + rowText("t", taskInputColumns) + ` FROM tasks t JOIN subject s ON s.id = t.id
	UNION ALL SELECT x.side, t.id, ` + rowText("t", taskInputColumns) + ` FROM linked x JOIN tasks t ON t.id = x.id
	UNION ALL SELECT 'ask', k.id, ` + rowText("k", askInputColumns) + ` FROM asks k JOIN subject s ON s.id = k.task_id
	UNION ALL SELECT 'lease', l.id, ` + rowText("l", leaseInputColumns) + ` FROM leases l JOIN subject s ON s.id = l.task_id
	UNION ALL SELECT 'resource', r.lease_id, ` + framed("r.resource") + ` FROM lease_resources r
		JOIN leases l ON l.id = r.lease_id JOIN subject s ON s.id = l.task_id
	UNION ALL SELECT 'actor', a.id, ` + rowText("a", actorInputColumns) + ` FROM actors a JOIN named m ON m.id = a.id
	UNION ALL SELECT 'holder', l.id, ` + framed("l.task_id") + ` || ` + framed("l.actor_id") + ` FROM leases l JOIN linked x ON x.id = l.task_id
	UNION ALL SELECT 'tag', g.task_id, ` + framed("g.tag") + ` FROM task_tags g JOIN shown w ON w.id = g.task_id
	UNION ALL SELECT 'initiative tag', t.id, ` + framed("it.tag") + ` FROM shown w JOIN tasks t ON t.id = w.id
		JOIN initiative_tags it ON it.initiative_id = t.initiative_id
	ORDER BY 1, 2, 3`

// InputsOf is the stored state of every row a document of the task whose id is
// taskID is built from, as one comparable string: the task's own row, its asks
// and leases and their resources, the tasks it is linked to by a dependency either
// way, the tags and lease holders behind the tag marks, and the actors those rows
// name, read in one statement (inputsSQL). Two
// equal InputsOf reads mean none of those rows changed between the reads, so a
// document built between them was built on one state of them.
func (s Store) InputsOf(ctx context.Context, taskID string) (string, error) {
	rows, err := s.Store.ReaderFor(ctx).QueryContext(ctx, s.Store.Dialect().Rebind(inputsSQL), taskID)
	if err != nil {
		return "", fmt.Errorf("read the inputs of a task document: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var b strings.Builder
	for rows.Next() {
		var kind, id, state string
		if err := rows.Scan(&kind, &id, &state); err != nil {
			return "", fmt.Errorf("read the inputs of a task document: %w", err)
		}
		fmt.Fprintf(&b, "%d:%s%d:%s%d:%s", len(kind), kind, len(id), id, len(state), state)
	}
	return b.String(), rows.Err()
}
