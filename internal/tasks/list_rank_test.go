package tasks

import (
	"errors"
	"strings"
	"testing"
)

// rankedBoard makes zz then aa, three tasks each, ranked so that no order but rank puts them in the order
// zz-2, zz-1, zz-3, aa-2, aa-3, aa-1: zz-1 and zz-3 tie on a rank and so do aa-2 and aa-3.
func rankedBoard(t *testing.T) Store {
	t.Helper()
	s := newStore(t)
	initiative(t, s, "zz")
	initiative(t, s, "aa")
	for i := 1; i <= 3; i++ {
		mk(t, s, "zz", "z")
		mk(t, s, "aa", "a")
	}
	for ref, rank := range map[string]int64{"zz-1": 500, "zz-2": 100, "zz-3": 500, "aa-1": 900, "aa-2": 100, "aa-3": 100} {
		setRank(t, s, ref, rank)
	}
	return s
}

func TestSortRankOrdersByInitiativeCreationThenRankThenId(t *testing.T) {
	s := rankedBoard(t)
	for sort, want := range map[string]string{
		"":       "zz-1,aa-1,zz-2,aa-2,zz-3,aa-3",
		SortID:   "zz-1,aa-1,zz-2,aa-2,zz-3,aa-3",
		SortRank: "zz-2,zz-1,zz-3,aa-2,aa-3,aa-1",
	} {
		got, err := s.List(ctx, Query{Sort: sort})
		if err != nil || refs(got) != want {
			t.Errorf("sort %q = %q, %v, want %q", sort, refs(got), err, want)
		}
	}
}

func TestSortRankPagesFromThePositionOfTheTaskAfterNamesInEveryPageSize(t *testing.T) {
	s := rankedBoard(t)
	order := []string{"zz-2", "zz-1", "zz-3", "aa-2", "aa-3", "aa-1"}
	for i, ref := range order {
		got, err := s.List(ctx, Query{Sort: SortRank, After: strings.ToUpper(ref)})
		if want := strings.Join(order[i+1:], ","); err != nil || refs(got) != want {
			t.Errorf("after %s = %q, %v, want %q", ref, refs(got), err, want)
		}
	}
	var walked []string
	after := ""
	for len(walked) <= len(order) {
		page, err := s.List(ctx, Query{Sort: SortRank, Limit: 1, After: after})
		if err != nil || len(page.Items) != 1 {
			t.Fatalf("page after %q = %q, %v", after, refs(page), err)
		}
		walked = append(walked, page.Items[0].Ref)
		if after = page.NextAfter; after == "" {
			break
		}
	}
	if strings.Join(walked, ",") != strings.Join(order, ",") {
		t.Errorf("pages of 1 walked %v, want %v", walked, order)
	}
}

func TestSortRankRefusesWhatItCannotPlace(t *testing.T) {
	s := rankedBoard(t)
	for _, sort := range []string{"title", "RANK", "rank,id", " rank"} {
		if _, err := s.List(ctx, Query{Sort: sort}); !errors.Is(err, ErrInvalid) {
			t.Errorf("sort %q: %v, want ErrInvalid", sort, err)
		}
	}
	for _, after := range []string{"aa-77", "7ZZZZZZZZZZZZZZZZZZZZZZZZZ"} {
		if _, err := s.List(ctx, Query{Sort: SortRank, After: after}); !errors.Is(err, ErrBadCursor) {
			t.Errorf("rank after %q: %v, want ErrBadCursor", after, err)
		}
	}
}

func TestSortRankTextSearchReadsOnInRankOrderPastRowsTheMatcherRejects(t *testing.T) {
	s := newStore(t)
	initiative(t, s, "zz")
	initiative(t, s, "aa")
	titles := map[string]string{"zz-1": "tax z1", "zz-2": "retake z2", "zz-3": "tax z3", "zz-4": "retake z4", "aa-1": "tax a1", "aa-2": "retake a2", "aa-3": "retake a3"}
	for _, ref := range []string{"zz-1", "zz-2", "zz-3", "zz-4", "aa-1", "aa-2", "aa-3"} {
		mk(t, s, ref[:2], titles[ref])
	}
	for ref, rank := range map[string]int64{"zz-1": 300, "zz-2": 200, "zz-3": 100, "zz-4": 50, "aa-1": 100, "aa-2": 300, "aa-3": 200} {
		setRank(t, s, ref, rank)
	}
	got, next := searchTitles(t, s, Query{Q: "tak", Sort: SortRank, Limit: 2})
	if got != "retake z4|retake z2" || next == "" {
		t.Fatalf("first page = %q, next_after %q", got, next)
	}
	got, next = searchTitles(t, s, Query{Q: "tak", Sort: SortRank, Limit: 2, After: next})
	if got != "retake a3|retake a2" || next != "" {
		t.Fatalf("second page = %q, next_after %q", got, next)
	}
}
