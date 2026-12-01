package tasks

import (
	"errors"
	"reflect"
	"testing"
)

// three is an initiative of tasks 1, 2, 3 ranked 1024, 2048, 3072.
func three() []Ranked {
	return []Ranked{{1, 1024}, {2, 2048}, {3, 3072}}
}

func wantPlan(t *testing.T, got RankPlan, err error, want RankPlan) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error %v", err)
	}
	if got != want {
		t.Fatalf("plan = %+v, want %+v", got, want)
	}
}

func TestRankTopIsTheSmallestOtherRankMinus1024(t *testing.T) {
	got, err := RankTop(three(), 3)
	wantPlan(t, got, err, RankPlan{Rank: 0})
	got, err = RankTop([]Ranked{{1, 5000}, {2, 7000}, {3, 9000}}, 2)
	wantPlan(t, got, err, RankPlan{Rank: 3976})
}

func TestRankTopUsesTheOtherTasksNotTheMovedOne(t *testing.T) {
	// The order is by rank, not by id: task 2 is first, so moving task 3 to the
	// top takes task 2's rank minus 1024.
	got, err := RankTop([]Ranked{{2, 10}, {1, 20}, {3, 30}}, 3)
	wantPlan(t, got, err, RankPlan{Rank: -1014})
}

func TestRankBottomIsTheLargestOtherRankPlus1024(t *testing.T) {
	got, err := RankBottom(three(), 1)
	wantPlan(t, got, err, RankPlan{Rank: 4096})
	got, err = RankBottom([]Ranked{{1, 5000}, {2, 7000}, {3, 9000}}, 2)
	wantPlan(t, got, err, RankPlan{Rank: 10024})
}

func TestRankBeforeIsTheMidpointOfAnchorAndItsPreviousNeighbour(t *testing.T) {
	got, err := RankBefore(three(), 3, 2)
	wantPlan(t, got, err, RankPlan{Rank: 1536})
	got, err = RankBefore([]Ranked{{1, 0}, {2, 10}, {3, 21}, {4, 99}}, 4, 3)
	wantPlan(t, got, err, RankPlan{Rank: 15})
}

func TestRankAfterIsTheMidpointOfAnchorAndItsNextNeighbour(t *testing.T) {
	got, err := RankAfter(three(), 1, 2)
	wantPlan(t, got, err, RankPlan{Rank: 2560})
	got, err = RankAfter([]Ranked{{1, 99}, {2, 0}, {3, 10}, {4, 21}}, 1, 3)
	wantPlan(t, got, err, RankPlan{Rank: 15})
}

func TestRankMidpointUsesIntegerDivision(t *testing.T) {
	// Gap 3 between 10 and 13: the midpoint is 10 + 1, not 11.5 rounded.
	got, err := RankAfter([]Ranked{{1, 10}, {2, 13}, {3, 50}}, 3, 1)
	wantPlan(t, got, err, RankPlan{Rank: 11})
	got, err = RankBefore([]Ranked{{1, 99}, {2, 10}, {3, 13}}, 1, 3)
	wantPlan(t, got, err, RankPlan{Rank: 11})
}

func TestRankBeforeTheFirstTaskIsItsRankMinus1024(t *testing.T) {
	got, err := RankBefore(three(), 3, 1)
	wantPlan(t, got, err, RankPlan{Rank: 0})
}

func TestRankAfterTheLastTaskIsItsRankPlus1024(t *testing.T) {
	got, err := RankAfter(three(), 1, 3)
	wantPlan(t, got, err, RankPlan{Rank: 4096})
}

func TestRankGapOfExactlyTwoFitsTheMidpoint(t *testing.T) {
	got, err := RankAfter([]Ranked{{1, 10}, {2, 12}, {3, 50}}, 3, 1)
	wantPlan(t, got, err, RankPlan{Rank: 11})
	got, err = RankBefore([]Ranked{{1, 99}, {2, 10}, {3, 12}}, 1, 3)
	wantPlan(t, got, err, RankPlan{Rank: 11})
}

func TestRankGapOfExactlyOneRenumbers(t *testing.T) {
	// After task 1 (rank 10), before task 2 (rank 11): no integer fits. The
	// renumbered order is 1:1024, 2:2048, 3:3072, so task 3 lands at 1536.
	got, err := RankAfter([]Ranked{{1, 10}, {2, 11}, {3, 50}}, 3, 1)
	wantPlan(t, got, err, RankPlan{Renumber: true, Rank: 1536})
	got, err = RankBefore([]Ranked{{1, 10}, {2, 11}, {3, 50}}, 3, 2)
	wantPlan(t, got, err, RankPlan{Renumber: true, Rank: 1536})
}

func TestRankGapOfZeroRenumbers(t *testing.T) {
	got, err := RankAfter([]Ranked{{1, 10}, {2, 10}, {3, 50}}, 3, 1)
	wantPlan(t, got, err, RankPlan{Renumber: true, Rank: 1536})
}

func TestRankRenumberPlanMovesAFarTaskUpAndDown(t *testing.T) {
	// Task 1 goes after task 3, with task 3 and task 4 adjacent: the renumbered
	// order is 1024, 2048, 3072, 4096 and the new rank is between 3072 and 4096.
	got, err := RankAfter([]Ranked{{1, 0}, {2, 5}, {3, 6}, {4, 7}}, 1, 3)
	wantPlan(t, got, err, RankPlan{Renumber: true, Rank: 3584})
	got, err = RankBefore([]Ranked{{1, 0}, {2, 5}, {3, 6}, {4, 7}}, 4, 3)
	wantPlan(t, got, err, RankPlan{Renumber: true, Rank: 2560})
}

func TestRenumberedIs1024And2048And3072InCurrentOrder(t *testing.T) {
	got := Renumbered([]Ranked{{7, -5}, {9, 3}, {4, 3}})
	want := []Ranked{{7, 1024}, {9, 2048}, {4, 3072}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Renumbered = %v, want %v", got, want)
	}
}

func TestRenumberedLeavesItsInputAlone(t *testing.T) {
	in := []Ranked{{1, 5}, {2, 6}}
	Renumbered(in)
	if in[0].Rank != 5 || in[1].Rank != 6 {
		t.Fatalf("input changed: %v", in)
	}
	if got := Renumbered(nil); len(got) != 0 {
		t.Fatalf("Renumbered(nil) = %v", got)
	}
}

func TestRankNoOpForATaskAloneInItsInitiative(t *testing.T) {
	alone := []Ranked{{1, 4096}}
	got, err := RankTop(alone, 1)
	wantPlan(t, got, err, RankPlan{NoOp: true})
	got, err = RankBottom(alone, 1)
	wantPlan(t, got, err, RankPlan{NoOp: true})
}

func TestRankNoOpForTopWhenAlreadyFirst(t *testing.T) {
	got, err := RankTop(three(), 1)
	wantPlan(t, got, err, RankPlan{NoOp: true})
}

func TestRankNoOpForBottomWhenAlreadyLast(t *testing.T) {
	got, err := RankBottom(three(), 3)
	wantPlan(t, got, err, RankPlan{NoOp: true})
}

func TestRankNoOpForBeforeWhenAlreadyJustBefore(t *testing.T) {
	got, err := RankBefore(three(), 1, 2)
	wantPlan(t, got, err, RankPlan{NoOp: true})
	got, err = RankBefore(three(), 2, 3)
	wantPlan(t, got, err, RankPlan{NoOp: true})
}

func TestRankNoOpForAfterWhenAlreadyJustAfter(t *testing.T) {
	got, err := RankAfter(three(), 2, 1)
	wantPlan(t, got, err, RankPlan{NoOp: true})
	got, err = RankAfter(three(), 3, 2)
	wantPlan(t, got, err, RankPlan{NoOp: true})
}

func TestRankNoOpWinsOverATightGap(t *testing.T) {
	// Task 2 already sits just after task 1 although their ranks are adjacent: no
	// renumber, no write.
	got, err := RankAfter([]Ranked{{1, 10}, {2, 11}, {3, 50}}, 2, 1)
	wantPlan(t, got, err, RankPlan{NoOp: true})
	got, err = RankBefore([]Ranked{{1, 10}, {2, 11}, {3, 50}}, 1, 2)
	wantPlan(t, got, err, RankPlan{NoOp: true})
}

func TestRankBeforeAndAfterAreNotNoOpsOnTheOtherSide(t *testing.T) {
	// Task 1 is just before task 2, but "after 2" moves it, and task 2 is just
	// after task 1, but "before 1" moves it.
	got, err := RankAfter(three(), 1, 2)
	wantPlan(t, got, err, RankPlan{Rank: 2560})
	got, err = RankBefore(three(), 2, 1)
	wantPlan(t, got, err, RankPlan{Rank: 0})
}

func TestRankRefusesTheTaskItselfAsAnchor(t *testing.T) {
	for _, f := range []func([]Ranked, int64, int64) (RankPlan, error){RankBefore, RankAfter} {
		if _, err := f(three(), 2, 2); !errors.Is(err, ErrRankAnchorIsSelf) {
			t.Fatalf("err = %v, want ErrRankAnchorIsSelf", err)
		}
	}
}

func TestRankRefusesAMissingTaskOrAnchor(t *testing.T) {
	if _, err := RankTop(three(), 9); !errors.Is(err, ErrRankSelfMissing) {
		t.Fatalf("top: err = %v", err)
	}
	if _, err := RankBottom(three(), 9); !errors.Is(err, ErrRankSelfMissing) {
		t.Fatalf("bottom: err = %v", err)
	}
	for _, f := range []func([]Ranked, int64, int64) (RankPlan, error){RankBefore, RankAfter} {
		if _, err := f(three(), 9, 1); !errors.Is(err, ErrRankSelfMissing) {
			t.Fatalf("missing task: err = %v", err)
		}
		if _, err := f(three(), 1, 9); !errors.Is(err, ErrRankAnchorMissing) {
			t.Fatalf("missing anchor: err = %v", err)
		}
	}
}
