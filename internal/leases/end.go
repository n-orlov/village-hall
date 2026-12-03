package leases

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/domain"
	"github.com/n-orlov/village-hall/internal/store"
)

// End ends the live lease ref names, with the optional outcome, and appends a
// lease_ended event. ended_by is set only when the actor is not the holder. It
// returns ErrInvalid for an outcome longer than 200 characters, ErrNotFound for
// an unknown lease and ErrConflict for a lease that is not live (ended or
// expired), and writes nothing then.
func (s Store) End(ctx context.Context, actor audit.Actor, principal, ref, outcome string) (Lease, error) {
	outcome = strings.TrimSpace(outcome)
	if outcome != "" {
		if err := domain.ValidateSummary(outcome); err != nil {
			return Lease{}, invalid(err, "Send an outcome of at most 200 characters, or leave it out.")
		}
	}
	var out Lease
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = s.end(ctx, tx, actor, principal, ref, outcome)
		return err
	})
	return out, err
}

func (s Store) end(ctx context.Context, tx *sql.Tx, actor audit.Actor, principal, ref, outcome string) (Lease, error) {
	cur, err := s.find(ctx, tx, ref)
	if err != nil {
		return Lease{}, err
	}
	now := s.now()
	if cur.State != domain.LeaseLive || cur.Expired(now) {
		return Lease{}, ConflictError{Msg: "cannot end lease " + cur.Ref + ": it is " + stateAt(cur, now),
			Next: "Only a live lease can be ended."}
	}
	// the lease is the only lease row this write takes, after the actor row
	actorID, err := audit.UpsertActor(ctx, tx, s.Store.Dialect(), actor, now)
	if err != nil {
		return Lease{}, err
	}
	if err := s.writeEnd(ctx, tx, actorID, principal, cur, outcome, actor.Handle, now, actorID != cur.ActorID); err != nil {
		return Lease{}, err
	}
	return s.find(ctx, tx, cur.ID)
}

// writeEnd ends cur, recording the ending actor as ended_by (and its handle in
// the event data) only when recordBy is set, and appends the lease_ended event.
func (s Store) writeEnd(ctx context.Context, tx *sql.Tx, actorID, principal string, cur Lease, outcome, handle string, now time.Time, recordBy bool) error {
	var endedBy any
	if recordBy {
		endedBy = actorID
	}
	_, err := tx.ExecContext(ctx, s.Store.Dialect().Rebind(`UPDATE leases SET state = 'ended', ended_at = ?, ended_by = ?, outcome = ? WHERE id = ?`),
		store.EncodeTime(now), endedBy, nullable(outcome), cur.ID)
	if err != nil {
		return fmt.Errorf("end lease: %w", err)
	}
	return s.appendFor(ctx, tx, actorID, principal, cur, now, EventEnded, "ended", endedData(cur, outcome, endedBy != nil, handle))
}

// endedData is the data of a lease_ended event.
func endedData(cur Lease, outcome string, byOther bool, by string) map[string]any {
	data := map[string]any{"ref": cur.Ref, "task": cur.Task}
	if outcome != "" {
		data["outcome"] = outcome
	}
	if byOther {
		data["ended_by"] = strings.TrimSpace(by)
	}
	return data
}

// stateAt is the state the lease is in at now: live past its expiry reads as expired.
func stateAt(l Lease, now time.Time) string {
	if l.Expired(now) {
		return domain.LeaseExpired
	}
	return l.State
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// appendFor appends a lease event on the task of cur, made by the actor row actorID.
func (s Store) appendFor(ctx context.Context, tx *sql.Tx, actorID, principal string, cur Lease, now time.Time, typ, verb string, data map[string]any) error {
	var initiative string
	err := tx.QueryRowContext(ctx, s.Store.Dialect().Rebind(`SELECT initiative_id FROM tasks WHERE id = ?`), cur.TaskID).Scan(&initiative)
	if err != nil {
		return fmt.Errorf("read task: %w", err)
	}
	summary := cur.Ref + " " + verb + " on " + cur.Task
	if o, ok := data["outcome"].(string); ok {
		summary += ": " + domain.OneLine(o)
	}
	return audit.AppendAs(ctx, tx, s.Store.Dialect(), actorID, now, audit.Event{
		Principal: principal, Type: typ, InitiativeID: initiative, TaskID: cur.TaskID, RefID: cur.ID, Summary: summary, Data: data,
	})
}

// Ack records the acknowledgement of the expired lease ref names: acked_at and
// acked_by, and a lease_acked event. Acknowledging a lease that is already
// acknowledged changes nothing and writes no event. It returns ErrNotFound for
// an unknown lease and ErrConflict for a lease that has not expired (live or
// ended), and writes nothing then.
func (s Store) Ack(ctx context.Context, actor audit.Actor, principal, ref string) (Lease, error) {
	var out Lease
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = s.ack(ctx, tx, actor, principal, ref, s.now())
		return err
	})
	return out, err
}

// ack acknowledges ref at now, the instant the due leases were expired at, so a
// lease read as expired is marked so and the acknowledgement can take effect.
func (s Store) ack(ctx context.Context, tx *sql.Tx, actor audit.Actor, principal, ref string, now time.Time) (Lease, error) {
	cur, err := s.find(ctx, tx, ref)
	if err != nil {
		return Lease{}, err
	}
	if !cur.Expired(now) {
		return Lease{}, ConflictError{Msg: "cannot acknowledge lease " + cur.Ref + ": it is " + stateAt(cur, now),
			Next: "Only an expired lease can be acknowledged."}
	}
	if cur.AckedAt != nil {
		return cur, nil
	}
	// A writer that acknowledged between the read and the write wins: the write
	// then changes nothing and the answer is the lease as that writer left it.
	if _, err := s.ackAs(ctx, tx, actor, principal, cur, now, map[string]any{"ref": cur.Ref, "task": cur.Task}); err != nil {
		return Lease{}, err
	}
	return s.find(ctx, tx, cur.ID)
}

// ackAs acknowledges the expired lease cur as actor, and reports whether that took
// effect. The actor's row is recorded (created, or last_seen_at moved) together
// with the acknowledgement, under a savepoint: a writer that acknowledged between
// the read and the write wins, and the losing attempt then leaves no mark on the
// actor rows either, as if it had never run. The answer of a loss is the caller's
// to read: the lease as the winner left it.
func (s Store) ackAs(ctx context.Context, tx *sql.Tx, actor audit.Actor, principal string, cur Lease, now time.Time, data map[string]any) (bool, error) {
	if _, err := tx.ExecContext(ctx, "SAVEPOINT vh_ack"); err != nil {
		return false, fmt.Errorf("acknowledge lease: %w", err)
	}
	won, err := s.upsertAndAck(ctx, tx, actor, principal, cur, now, data)
	if err == nil && won {
		_, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT vh_ack")
		return won, err
	}
	if _, undo := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT vh_ack"); undo != nil {
		return false, errors.Join(err, undo)
	}
	// the undone upsert may have been the one that made an operator row the request's origin
	audit.ForgetOrigin(ctx)
	if _, release := tx.ExecContext(ctx, "RELEASE SAVEPOINT vh_ack"); release != nil {
		return false, errors.Join(err, release)
	}
	return false, err
}

func (s Store) upsertAndAck(ctx context.Context, tx *sql.Tx, actor audit.Actor, principal string, cur Lease, now time.Time, data map[string]any) (bool, error) {
	actorID, err := audit.UpsertActor(ctx, tx, s.Store.Dialect(), actor, now)
	if err != nil {
		return false, err
	}
	if err := s.expireForAck(ctx, tx, cur, now); err != nil {
		return false, err
	}
	return s.writeAck(ctx, tx, actorID, principal, cur, now, data)
}

// expireForAck expires cur, once the acknowledging actor's row is held (lease
// rows come last, see expireDueOn), waiting for a transaction that is expiring
// it, so the acknowledgement finds it expired. It locks no other lease.
func (s Store) expireForAck(ctx context.Context, tx *sql.Tx, cur Lease, now time.Time) error {
	if cur.State != domain.LeaseLive {
		return nil
	}
	_, err := s.expireDueOn(ctx, tx, now, "l.id", cur.ID)
	return err
}

// writeAck acknowledges the expired lease cur with one statement that takes
// effect only on a row that is still expired and unacknowledged, so a writer
// that acknowledged since cur was read (a manual acknowledgement, or a task or
// initiative close) keeps its acked_at and acked_by. Only the writer whose
// statement changed the row appends the lease_acked event with data, and
// writeAck reports whether that was this call.
func (s Store) writeAck(ctx context.Context, tx *sql.Tx, actorID, principal string, cur Lease, now time.Time, data map[string]any) (bool, error) {
	res, err := tx.ExecContext(ctx, s.Store.Dialect().Rebind(`UPDATE leases SET acked_at = ?, acked_by = ? WHERE id = ? AND state = 'expired' AND acked_at IS NULL`), store.EncodeTime(now), actorID, cur.ID)
	if err != nil {
		return false, fmt.Errorf("acknowledge lease: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("acknowledge lease: %w", err)
	}
	if n == 0 {
		return false, nil
	}
	return true, s.appendFor(ctx, tx, actorID, principal, cur, now, EventAcked, "acknowledged", data)
}
