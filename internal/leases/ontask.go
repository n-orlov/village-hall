package leases

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/store"
)

// LiveOnTaskIn lists the live leases on the task taskID inside the transaction
// tx, oldest first, after expiring the ones of that task that are due (each with
// its one lease_expired event), so a lease past its expiry is never listed. It
// is for a task transition that holds the task's row and must see, and end, the
// leases in its own transaction. It locks no lease of another task.
func (s Store) LiveOnTaskIn(ctx context.Context, tx *sql.Tx, taskID string, now time.Time) ([]Lease, error) {
	if _, err := s.expireDueOn(ctx, tx, now, "l.task_id", taskID); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, s.Store.Dialect().Rebind(selectLease+` WHERE l.task_id = ? AND l.state = 'live' AND l.expires_at >= ? ORDER BY l.n`),
		taskID, store.EncodeBound(now))
	if err != nil {
		return nil, fmt.Errorf("read leases: %w", err)
	}
	out, err := scanAll(rows)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// EndIn ends the live lease cur inside the transaction tx with the outcome and
// appends its lease_ended event. With byCaller, ended_by is the actor row
// actorID and the event data names handle, whoever holds the lease (a forced
// done, a close); without it neither is recorded (the holder's own done). The
// caller has read cur live in the same transaction.
func (s Store) EndIn(ctx context.Context, tx *sql.Tx, actorID, principal string, cur Lease, outcome, handle string, now time.Time, byCaller bool) error {
	return s.writeEnd(ctx, tx, actorID, principal, cur, outcome, handle, now, byCaller)
}

// HeldIn is the live lease the actor with the handle holds on a task, read in
// the transaction tx; a lease past its expiry is not live. ref names the task
// (a ref or ULID); an empty ref means the only task the actor holds a live lease
// on. The task's row is locked before the lease is judged, so a done or close
// that ends the lease first is seen. It returns ErrNotFound for an unknown task
// and ErrConflict, with a Next, for an actor that holds no live lease (on that
// task, or at all) and, when ref is empty, for one that holds several: the Next
// lists them.
func (s Store) HeldIn(ctx context.Context, tx *sql.Tx, handle, ref string) (Lease, error) {
	now := s.now()
	taskID, ref, err := s.heldTask(ctx, tx, handle, ref, now)
	if err != nil {
		return Lease{}, err
	}
	held, err := s.heldBy(ctx, tx, handle, now)
	if err != nil {
		return Lease{}, err
	}
	for _, l := range held {
		if l.TaskID == taskID {
			return l, nil
		}
	}
	return Lease{}, ConflictError{Msg: "you hold no live lease on task " + ref,
		Next: "Start one first with vh start " + ref + " \"<intent>\", or name a task you hold a lease on."}
}

// heldTask locks the task the finish is on and returns its id and ref: the one
// ref names, or the only one the actor holds a live lease on.
func (s Store) heldTask(ctx context.Context, tx *sql.Tx, handle, ref string, now time.Time) (string, string, error) {
	if ref != "" {
		t, err := s.lockTask(ctx, tx, ref)
		return t.ID, t.Ref, err
	}
	held, err := s.heldBy(ctx, tx, handle, now)
	if err != nil {
		return "", "", err
	}
	switch len(held) {
	case 0:
		return "", "", ConflictError{Msg: "you hold no live lease",
			Next: "Start one first with vh start <task> \"<intent>\", or name the task you meant."}
	case 1:
		t, err := s.lockTask(ctx, tx, held[0].TaskID)
		return t.ID, t.Ref, err
	}
	parts := make([]string, len(held))
	for i, l := range held {
		parts[i] = l.Task + " (" + l.Ref + ")"
	}
	return "", "", ConflictError{Msg: fmt.Sprintf("you hold %d live leases", len(held)),
		Next: "Name the task to finish: " + strings.Join(parts, ", ") + "."}
}

// heldBy lists the live, unexpired leases of the actor with the handle, oldest
// first. It expires nothing: a lease past its expiry is left out by its
// expires_at, and the write that goes on to change a lease expires the due ones
// once it holds every task and actor row it takes (EndHeldIn, RenewHeldIn), so
// it never holds a due lease's row while it waits for one of those.
func (s Store) heldBy(ctx context.Context, tx *sql.Tx, handle string, now time.Time) ([]Lease, error) {
	rows, err := tx.QueryContext(ctx, s.Store.Dialect().Rebind(selectLease+` WHERE a.handle = ? AND l.state = 'live' AND l.expires_at >= ? ORDER BY l.n`),
		handle, store.EncodeBound(now))
	if err != nil {
		return nil, fmt.Errorf("read leases: %w", err)
	}
	return scanAll(rows)
}

// EndHeldIn ends the live lease l, which the actor holds and HeldIn read in tx,
// with the outcome and appends its lease_ended event. It commits nothing.
func (s Store) EndHeldIn(ctx context.Context, tx *sql.Tx, actor audit.Actor, principal string, l Lease, outcome string) error {
	now := s.now()
	actorID, err := s.actorThenExpire(ctx, tx, actor, l.TaskID, now)
	if err != nil {
		return err
	}
	return s.writeEnd(ctx, tx, actorID, principal, l, outcome, actor.Handle, now, false)
}

// RenewHeldIn renews every live lease the actor with the handle holds, inside
// the transaction tx, to now plus its own ttl, each with its lease_renewed
// event, and returns them as renewed, oldest first. It commits nothing. It
// returns ErrConflict, with a Next, for an actor that holds no live lease, and
// writes nothing then.
//
// The leased tasks' rows are locked before the actor row (see lockHeld), so a
// ping never holds the actor while it waits for a task row a move or another
// task write holds, while that write waits for the actor.
func (s Store) RenewHeldIn(ctx context.Context, tx *sql.Tx, actor audit.Actor, principal string) ([]Lease, error) {
	now := s.now()
	held, err := s.heldBy(ctx, tx, actor.Handle, now)
	if err != nil {
		return nil, err
	}
	if len(held) == 0 {
		return nil, ConflictError{Msg: "you hold no live lease",
			Next: "Start one first with vh start <task> \"<intent>\"."}
	}
	locked, err := s.lockHeld(ctx, tx, held)
	if err != nil {
		return nil, err
	}
	actorID, err := audit.UpsertActor(ctx, tx, s.Store.Dialect(), actor, now)
	if err != nil {
		return nil, err
	}
	// the due leases of the tasks the write holds, and no other
	if _, err := s.expireDueOfTasks(ctx, tx, now, sortedKeys(locked)); err != nil {
		return nil, err
	}
	return s.renewEach(ctx, tx, actorID, principal, held, locked, now)
}

// lockHeld locks the rows of the initiatives of the tasks the held leases are
// on, then the rows of those tasks, both in id order, and returns the tasks by
// id. The initiatives come first, as for every task write that takes several
// task rows: a move that renumbers an initiative takes its row, its own task's
// row and then every other task row in rank order, so a ping that took two of
// those task rows without the initiative could hold one the move needs while
// waiting for one the move holds.
func (s Store) lockHeld(ctx context.Context, tx *sql.Tx, held []Lease) (map[string]taskRow, error) {
	ids := make([]string, len(held))
	for i, l := range held {
		ids[i] = l.TaskID
	}
	sort.Strings(ids)
	if err := s.lockInitiativesOf(ctx, tx, ids); err != nil {
		return nil, err
	}
	out := make(map[string]taskRow, len(ids))
	for _, id := range ids {
		t, err := s.lockTask(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, nil
}

// lockInitiativesOf locks, in id order and without the right to change a key,
// the rows of the initiatives of the tasks ids.
func (s Store) lockInitiativesOf(ctx context.Context, tx *sql.Tx, ids []string) error {
	d := s.Store.Dialect()
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ")
	rows, err := tx.QueryContext(ctx, d.Rebind(`SELECT i.id FROM initiatives i WHERE i.id IN (SELECT t.initiative_id FROM tasks t WHERE t.id IN (`+marks+`)) ORDER BY i.id`+d.LockRowNoKey("i")), args...)
	if err != nil {
		return fmt.Errorf("lock initiatives: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("lock initiatives: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("lock initiatives: %w", err)
	}
	return nil
}

// renewEach renews each of the held leases in tx, on the task rows locked holds,
// and returns them as renewed.
func (s Store) renewEach(ctx context.Context, tx *sql.Tx, actorID string, principal string, held []Lease, locked map[string]taskRow, now time.Time) ([]Lease, error) {
	out := make([]Lease, len(held))
	for i, l := range held {
		cur, err := s.find(ctx, tx, l.ID)
		if err != nil {
			return nil, err
		}
		if out[i], err = s.renew(ctx, tx, actorID, principal, cur, Renew{}, locked[l.TaskID], now); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// sortedKeys is the keys of m in order.
func sortedKeys(m map[string]taskRow) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
