package tasks

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/store"
)

// EventMoved is the event a move that changes the order appends.
const EventMoved = "task_moved"

// The positions of a move, as written in the task_moved event's data.position.
const (
	PositionTop    = "top"
	PositionBottom = "bottom"
	PositionBefore = "before"
	PositionAfter  = "after"
)

// Move is where a task goes in its initiative's backlog: Position is one of
// the four Position constants, and Anchor, the ref of another task of the same
// initiative, is required for before and after and must be empty for top and
// bottom.
type Move struct {
	Position string
	Anchor   string
}

// Move moves the open task ref names within its initiative's backlog (SPEC
// 4.3, 4.6), over every task of the initiative (open, done and closed alike),
// in one transaction: it renumbers the initiative to 1024, 2048, ... first when
// the gap at the destination is less than 2, sets the task's backlog_rank and
// updated_at, and appends one task_moved event whose data is {ref, position,
// anchor?, renumbered?}, renumbered true only when it renumbered. A move that
// leaves the order unchanged (the task alone, already first, already last,
// already just before or after the anchor) writes no row, no event and no
// actor and returns the task as it is.
//
// It returns ErrNotFound for an unknown task or anchor, InvalidError for an
// anchor of another initiative, an anchor equal to the task or a position that
// does not fit the anchor, ErrInitiativeClosed for a task of a closed
// initiative and ConflictError (ErrConflict) for a task that is not open, and
// changes nothing then.
func (s Store) Move(ctx context.Context, actor audit.Actor, principal, ref string, m Move) (Task, error) {
	if err := m.validate(); err != nil {
		return Task{}, err
	}
	var out Task
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = s.move(ctx, tx, actor, principal, ref, m)
		return err
	})
	if err != nil {
		return Task{}, err
	}
	return out, nil
}

// validate checks the shape of the move: a known position, and an anchor
// exactly for before and after.
func (m Move) validate() error {
	switch m.Position {
	case PositionTop, PositionBottom:
		if m.Anchor != "" {
			return InvalidError{Msg: "a move to the " + m.Position + " takes no anchor task", Next: "Send exactly one of top, bottom, before or after, and an anchor task only with before or after."}
		}
	case PositionBefore, PositionAfter:
		if m.Anchor == "" {
			return InvalidError{Msg: "a move " + m.Position + " a task needs the anchor task", Next: "Send the ref of the task to move " + m.Position + "."}
		}
	default:
		return InvalidError{Msg: "unknown move position " + fmt.Sprintf("%q", m.Position), Next: "Send exactly one of top, bottom, before or after."}
	}
	return nil
}

// movePlan is what a move reads before it writes: the task, its anchor (the zero
// Task for top and bottom), the initiative's ranked order and the plan for it.
type movePlan struct {
	cur, anchor Task
	order       []Ranked
	plan        RankPlan
}

func (s Store) move(ctx context.Context, tx *sql.Tx, actor audit.Actor, principal, ref string, m Move) (Task, error) {
	p, err := s.planFor(ctx, tx, ref, m)
	if err != nil {
		return Task{}, err
	}
	if p.plan.NoOp {
		return p.cur, nil
	}
	if err := s.apply(ctx, tx, actor, principal, p, m.Position); err != nil {
		return Task{}, err
	}
	return s.find(ctx, tx, p.cur.ID)
}

// planFor reads and checks everything a move needs and plans it, writing
// nothing.
func (s Store) planFor(ctx context.Context, tx *sql.Tx, ref string, m Move) (movePlan, error) {
	cur, err := s.lockForMove(ctx, tx, ref)
	if err != nil {
		return movePlan{}, err
	}
	if cur.Status != "open" {
		return movePlan{}, ConflictError{Ref: cur.Ref, Status: cur.Status, Action: "move"}
	}
	anchor, err := s.anchorOf(ctx, tx, cur, m)
	if err != nil {
		return movePlan{}, err
	}
	order, err := s.rankOrder(ctx, tx, cur.InitiativeID)
	if err != nil {
		return movePlan{}, err
	}
	plan, err := planMove(order, cur, anchor, m.Position)
	if err != nil {
		return movePlan{}, fmt.Errorf("rank task: %w", err)
	}
	return movePlan{cur: cur, anchor: anchor, order: order, plan: plan}, nil
}

// lockForMove locks the initiative of the task ref names and then the task (both
// without the right to change a key, see lockInitiative), and returns the task as
// it is under both. The initiative is locked first: a move
// that renumbers writes every task of its initiative, so a move holding one
// task's row while it waits for the initiative would wait on a move that holds
// the initiative and waits for that task's row. The task is read unlocked only
// to learn its initiative.
//
// This is one rule for every task write on Postgres: the initiative's row first
// (a create's number, a move, a close), then the task rows, then the actor row
// (audit.UpsertActor), which the events reference and every write shares, and a
// write never takes a row of an earlier kind while it holds one of a later kind.
// That order has no cycle, whichever writes overlap.
func (s Store) lockForMove(ctx context.Context, tx *sql.Tx, ref string) (Task, error) {
	first, err := s.find(ctx, tx, ref)
	if err != nil {
		return Task{}, err
	}
	if err := s.lockInitiative(ctx, tx, first); err != nil {
		return Task{}, err
	}
	return s.lockNoKey(ctx, tx, ref)
}

// apply writes a planned move that changes the order: the renumber when it asks
// for one, the task's rank and updated_at, then the actor and the task_moved
// event. The actor row comes after every task row, as in every task write.
func (s Store) apply(ctx context.Context, tx *sql.Tx, actor audit.Actor, principal string, p movePlan, position string) error {
	now := s.now()
	d := s.Store.Dialect()
	if p.plan.Renumber {
		if err := s.writeRanks(ctx, tx, p.cur.InitiativeID, Renumbered(p.order)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, d.Rebind(`UPDATE tasks SET backlog_rank = ?, updated_at = ? WHERE id = ?`),
		p.plan.Rank, store.EncodeTime(now), p.cur.ID); err != nil {
		return fmt.Errorf("move task: %w", err)
	}
	// The actor row is taken last, after every task row (see lockForMove).
	actorID, err := audit.UpsertActor(ctx, tx, d, actor, now)
	if err != nil {
		return err
	}
	return audit.AppendAs(ctx, tx, d, actorID, now, movedEvent(principal, p.cur, p.anchor, position, p.plan.Renumber))
}

// lockInitiative refuses a task of a closed initiative, and on Postgres holds
// the initiative's row until the transaction ends, so two moves in one
// initiative do not read the same ranks. A move takes it before any task row
// (see planFor), which keeps overlapping moves from waiting on each other. It
// takes the row without the right to change its key (FOR NO KEY UPDATE): the
// events of every task write reference the initiative, and their foreign-key
// check takes a key share of the row, which a plain FOR UPDATE would make wait
// for the move while the move waits for the task row that write holds.
func (s Store) lockInitiative(ctx context.Context, tx *sql.Tx, t Task) error {
	var status string
	err := tx.QueryRowContext(ctx, s.Store.Dialect().Rebind(`SELECT i.status FROM initiatives i WHERE i.id = ?`+s.Store.Dialect().LockRowNoKey("i")),
		t.InitiativeID).Scan(&status)
	switch {
	case err != nil:
		return fmt.Errorf("read initiative: %w", err)
	case status == "closed":
		return fmt.Errorf("%w: %s", ErrInitiativeClosed, t.Initiative)
	}
	return nil
}

// anchorOf reads the anchor task of a before or after move and refuses one that
// is the moved task or lives in another initiative. It is the zero Task for top
// and bottom.
func (s Store) anchorOf(ctx context.Context, tx *sql.Tx, cur Task, m Move) (Task, error) {
	if m.Anchor == "" {
		return Task{}, nil
	}
	anchor, err := s.find(ctx, tx, m.Anchor)
	if err != nil {
		return Task{}, err
	}
	switch {
	case anchor.ID == cur.ID:
		return Task{}, InvalidError{Msg: "task " + cur.Ref + " cannot be moved " + m.Position + " itself", Next: "Send the ref of another task of initiative " + cur.Initiative + " as the anchor."}
	case anchor.InitiativeID != cur.InitiativeID:
		return Task{}, InvalidError{
			Msg:  "task " + anchor.Ref + " is in initiative " + anchor.Initiative + ", not in " + cur.Initiative + " with " + cur.Ref,
			Next: "Send an anchor task of initiative " + cur.Initiative + "; moving a task to another initiative (re-filing) is not supported.",
		}
	}
	return anchor, nil
}

// rankOrder reads every task of the initiative, whatever its status, ordered by
// rank (the seq breaks a tie, which a renumber then settles). A task is keyed by
// its seq, which is unique within the initiative.
func (s Store) rankOrder(ctx context.Context, tx *sql.Tx, initiativeID string) ([]Ranked, error) {
	rows, err := tx.QueryContext(ctx, s.Store.Dialect().Rebind(`SELECT seq, backlog_rank FROM tasks WHERE initiative_id = ? ORDER BY backlog_rank, seq`), initiativeID)
	if err != nil {
		return nil, fmt.Errorf("read backlog ranks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var order []Ranked
	for rows.Next() {
		var r Ranked
		if err := rows.Scan(&r.ID, &r.Rank); err != nil {
			return nil, fmt.Errorf("read backlog ranks: %w", err)
		}
		order = append(order, r)
	}
	return order, rows.Err()
}

// writeRanks sets the backlog_rank of every task of the initiative in ranks,
// each keyed by its seq.
func (s Store) writeRanks(ctx context.Context, tx *sql.Tx, initiativeID string, ranks []Ranked) error {
	q := s.Store.Dialect().Rebind(`UPDATE tasks SET backlog_rank = ? WHERE initiative_id = ? AND seq = ?`)
	for _, r := range ranks {
		if _, err := tx.ExecContext(ctx, q, r.Rank, initiativeID, r.ID); err != nil {
			return fmt.Errorf("renumber backlog: %w", err)
		}
	}
	return nil
}

// planMove asks the rank arithmetic where the task goes for the move.
func planMove(order []Ranked, cur, anchor Task, position string) (RankPlan, error) {
	self, at := int64(cur.Seq), int64(anchor.Seq)
	switch position {
	case PositionTop:
		return RankTop(order, self)
	case PositionBottom:
		return RankBottom(order, self)
	case PositionBefore:
		return RankBefore(order, self, at)
	}
	return RankAfter(order, self, at)
}

// movedEvent is the task_moved event of a move that changed the order.
func movedEvent(principal string, cur, anchor Task, position string, renumbered bool) audit.Event {
	data := map[string]any{"ref": cur.Ref, "position": position}
	summary := "task " + cur.Ref + " moved to the " + position
	if anchor.Ref != "" {
		data["anchor"] = anchor.Ref
		summary = "task " + cur.Ref + " moved " + position + " " + anchor.Ref
	}
	if renumbered {
		data["renumbered"] = true
	}
	return audit.Event{
		Principal: principal, Type: EventMoved, InitiativeID: cur.InitiativeID, TaskID: cur.ID, RefID: cur.ID,
		Summary: summary, Data: data,
	}
}
