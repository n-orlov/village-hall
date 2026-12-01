package tasks

import "errors"

// The backlog rank arithmetic (SPEC 4.3): pure functions over the ranks of the
// tasks of one initiative, with no database access. The move service reads the
// initiative's ranks in one transaction, asks these functions where the task
// goes, and writes the answer.

var (
	// ErrRankSelfMissing means the moved task is not among the ranked tasks.
	ErrRankSelfMissing = errors.New("tasks: the moved task is not in the ranked order")
	// ErrRankAnchorMissing means the anchor task is not among the ranked tasks.
	ErrRankAnchorMissing = errors.New("tasks: the anchor task is not in the ranked order")
	// ErrRankAnchorIsSelf means the anchor and the moved task are the same task.
	ErrRankAnchorIsSelf = errors.New("tasks: a task cannot be moved relative to itself")
)

// Ranked is one task of an initiative with its backlog rank.
type Ranked struct {
	ID   int64
	Rank int64
}

// RankPlan is the answer of the rank arithmetic for one move.
type RankPlan struct {
	// NoOp is true when the move leaves the order unchanged: nothing is written.
	NoOp bool
	// Renumber is true when the initiative must first be renumbered to 1024,
	// 2048, ... in its current order (see Renumbered).
	Renumber bool
	// Rank is the rank the moved task takes. When Renumber is true it is
	// measured on the renumbered scale. It is zero for a no-op.
	Rank int64
}

// RankTop plans moving the task self to the top of order, which holds every task
// of the initiative, self included, ordered by ascending rank. The new rank is
// the smallest rank of the other tasks minus 1024.
func RankTop(order []Ranked, self int64) (RankPlan, error) {
	i, err := indexOf(order, self)
	if err != nil {
		return RankPlan{}, err
	}
	if i == 0 {
		return RankPlan{NoOp: true}, nil
	}
	return RankPlan{Rank: order[0].Rank - backlogRankStep}, nil
}

// RankBottom plans moving the task self to the bottom of order. The new rank is
// the largest rank of the other tasks plus 1024.
func RankBottom(order []Ranked, self int64) (RankPlan, error) {
	i, err := indexOf(order, self)
	if err != nil {
		return RankPlan{}, err
	}
	last := len(order) - 1
	if i == last {
		return RankPlan{NoOp: true}, nil
	}
	return RankPlan{Rank: order[last].Rank + backlogRankStep}, nil
}

// RankBefore plans moving the task self to just before the task anchor.
func RankBefore(order []Ranked, self, anchor int64) (RankPlan, error) {
	return rankBeside(order, self, anchor, true)
}

// RankAfter plans moving the task self to just after the task anchor.
func RankAfter(order []Ranked, self, anchor int64) (RankPlan, error) {
	return rankBeside(order, self, anchor, false)
}

// Renumbered returns order with the ranks 1024, 2048, 3072, ... in its current
// order.
func Renumbered(order []Ranked) []Ranked {
	out := make([]Ranked, len(order))
	for i, r := range order {
		out[i] = Ranked{ID: r.ID, Rank: int64(i+1) * backlogRankStep}
	}
	return out
}

// rankBeside plans a move to the side of anchor: the integer midpoint of the
// anchor and its neighbour on that side, or the anchor's rank minus or plus 1024
// when it has no neighbour there. A gap of less than 2 has no integer strictly
// inside it, so the plan asks for a renumber and is measured on the renumbered
// order, whose gaps are all 1024.
func rankBeside(order []Ranked, self, anchor int64, before bool) (RankPlan, error) {
	s, a, err := locate(order, self, anchor)
	if err != nil {
		return RankPlan{}, err
	}
	step := 1
	if before {
		step = -1
	}
	if s == a+step {
		return RankPlan{NoOp: true}, nil
	}
	if rank, ok := midpoint(order, a, step); ok {
		return RankPlan{Rank: rank}, nil
	}
	plan, err := rankBeside(Renumbered(order), self, anchor, before)
	plan.Renumber = true
	return plan, err
}

// midpoint is the rank between order[a] and its neighbour at a+step: the integer
// midpoint, or order[a] plus or minus 1024 when there is no neighbour. It
// reports false when the gap is less than 2 and no integer fits strictly inside.
func midpoint(order []Ranked, a, step int) (int64, bool) {
	n := a + step
	if n < 0 || n >= len(order) {
		return order[a].Rank + int64(step)*backlogRankStep, true
	}
	lo, hi := order[a].Rank, order[n].Rank
	if step < 0 {
		lo, hi = hi, lo
	}
	if hi-lo < 2 {
		return 0, false
	}
	return lo + (hi-lo)/2, true
}

// locate finds the indexes of the moved task and its anchor in order.
func locate(order []Ranked, self, anchor int64) (selfAt, anchorAt int, err error) {
	if self == anchor {
		return 0, 0, ErrRankAnchorIsSelf
	}
	if selfAt, err = indexOf(order, self); err != nil {
		return 0, 0, err
	}
	if anchorAt, err = indexOf(order, anchor); err != nil {
		return 0, 0, ErrRankAnchorMissing
	}
	return selfAt, anchorAt, nil
}

func indexOf(order []Ranked, id int64) (int, error) {
	for i, r := range order {
		if r.ID == id {
			return i, nil
		}
	}
	return 0, ErrRankSelfMissing
}
