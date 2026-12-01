package tasks

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

var mover = audit2("mover@host")

// backlog makes the initiative slug with n tasks, slug-1 to slug-n, ranked 1024
// to n*1024.
func backlog(t *testing.T, s Store, slug string, n int) []Task {
	t.Helper()
	initiative(t, s, slug)
	var out []Task
	for i := 1; i <= n; i++ {
		out = append(out, mk(t, s, slug, fmt.Sprintf("task %d", i)))
	}
	return out
}

// order is the refs of the initiative aa's tasks, lowest rank first.
func order(t *testing.T, s Store) []string {
	t.Helper()
	rows, err := s.Store.Reader().QueryContext(ctx, s.Store.Dialect().Rebind(
		`SELECT t.seq FROM tasks t JOIN initiatives i ON i.id = t.initiative_id WHERE i.slug = 'aa' ORDER BY t.backlog_rank, t.seq`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var seq int
		if err := rows.Scan(&seq); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("aa-%d", seq))
	}
	return out
}

// ranks is the backlog_rank of each ref.
func ranks(t *testing.T, s Store, refs ...string) []int64 {
	t.Helper()
	var out []int64
	for _, ref := range refs {
		tk, err := s.Get(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, tk.BacklogRank)
	}
	return out
}

// setRank writes a rank by direct setup.
func setRank(t *testing.T, s Store, ref string, rank int64) {
	t.Helper()
	tk, err := s.Get(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.Writer().ExecContext(ctx, s.Store.Dialect().Rebind(`UPDATE tasks SET backlog_rank = ? WHERE id = ?`), rank, tk.ID); err != nil {
		t.Fatal(err)
	}
}

// snapshot is everything a refused or no-op move must leave alone.
func backlogSnapshot(t *testing.T, s Store) string {
	t.Helper()
	rows, err := s.Store.Reader().QueryContext(ctx, `SELECT id, status, backlog_rank, updated_at FROM tasks ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var b strings.Builder
	for rows.Next() {
		var id, status string
		var rank, updated int64
		if err := rows.Scan(&id, &status, &rank, &updated); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s %s %d %d\n", id, status, rank, updated)
	}
	fmt.Fprintf(&b, "events %d actors %d", count(t, s, `SELECT count(*) FROM events`), count(t, s, `SELECT count(*) FROM actors`))
	return b.String()
}

func TestMoveToTheTopTakesTheSmallestOtherRankMinus1024(t *testing.T) {
	s := newStore(t)
	tk := backlog(t, s, "aa", 3)
	got, err := s.Move(ctx, mover, "key:mv", "aa-3", Move{Position: PositionTop})
	if err != nil {
		t.Fatal(err)
	}
	if got.BacklogRank != 0 || !reflect.DeepEqual(order(t, s), []string{"aa-3", "aa-1", "aa-2"}) {
		t.Fatalf("rank %d order %v, want rank 0 and aa-3 first", got.BacklogRank, order(t, s))
	}
	if !got.UpdatedAt.After(tk[2].UpdatedAt) {
		t.Errorf("updated_at %v did not move past %v", got.UpdatedAt, tk[2].UpdatedAt)
	}
	ev := events(t, s, EventMoved)
	want := map[string]any{"ref": "aa-3", "position": "top"}
	if len(ev) != 1 || !reflect.DeepEqual(ev[0].Data, want) || ev[0].TaskID != tk[2].ID || ev[0].RefID != tk[2].ID ||
		ev[0].InitiativeID != tk[2].InitiativeID || ev[0].Principal != "key:mv" || ev[0].Summary != "task aa-3 moved to the top" {
		t.Errorf("events = %+v, want one with data %v", ev, want)
	}
	if n := count(t, s, `SELECT count(*) FROM actors WHERE handle = 'mover@host'`); n != 1 {
		t.Errorf("the moving actor has %d rows, want 1", n)
	}
}

func TestMoveToTheBottomTakesTheLargestOtherRankPlus1024(t *testing.T) {
	s := newStore(t)
	backlog(t, s, "aa", 3)
	got, err := s.Move(ctx, mover, "key:mv", "aa-1", Move{Position: PositionBottom})
	if err != nil {
		t.Fatal(err)
	}
	if got.BacklogRank != 4096 || !reflect.DeepEqual(order(t, s), []string{"aa-2", "aa-3", "aa-1"}) {
		t.Fatalf("rank %d order %v, want rank 4096 and aa-1 last", got.BacklogRank, order(t, s))
	}
	ev := events(t, s, EventMoved)
	if len(ev) != 1 || !reflect.DeepEqual(ev[0].Data, map[string]any{"ref": "aa-1", "position": "bottom"}) {
		t.Errorf("events = %+v", ev)
	}
}

func TestMoveBeforeAndAfterTakeTheMidpointWithTheAnchorInTheEvent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ref      string
		m        Move
		wantRank int64
		want     []string
	}{
		{"before the middle", "aa-4", Move{Position: PositionBefore, Anchor: "aa-2"}, 1536, []string{"aa-1", "aa-4", "aa-2", "aa-3"}},
		{"after the middle", "aa-1", Move{Position: PositionAfter, Anchor: "aa-2"}, 2560, []string{"aa-2", "aa-1", "aa-3", "aa-4"}},
		{"before the first", "aa-3", Move{Position: PositionBefore, Anchor: "aa-1"}, 0, []string{"aa-3", "aa-1", "aa-2", "aa-4"}},
		{"after the last", "aa-2", Move{Position: PositionAfter, Anchor: "aa-4"}, 5120, []string{"aa-1", "aa-3", "aa-4", "aa-2"}},
		{"the anchor ref in capitals", "aa-4", Move{Position: PositionBefore, Anchor: "AA-2"}, 1536, []string{"aa-1", "aa-4", "aa-2", "aa-3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(t)
			backlog(t, s, "aa", 4)
			got, err := s.Move(ctx, mover, "key:mv", tc.ref, tc.m)
			if err != nil {
				t.Fatal(err)
			}
			if got.BacklogRank != tc.wantRank || !reflect.DeepEqual(order(t, s), tc.want) {
				t.Fatalf("rank %d order %v, want %d and %v", got.BacklogRank, order(t, s), tc.wantRank, tc.want)
			}
			ev := events(t, s, EventMoved)
			if len(ev) != 1 || ev[0].Data["position"] != tc.m.Position || ev[0].Data["ref"] != tc.ref {
				t.Fatalf("events = %+v", ev)
			}
			if _, has := ev[0].Data["renumbered"]; has {
				t.Errorf("a move with room carries renumbered: %v", ev[0].Data)
			}
			if a, _ := ev[0].Data["anchor"].(string); !strings.EqualFold(a, tc.m.Anchor) {
				t.Errorf("anchor = %v, want the anchor's ref for %s", ev[0].Data["anchor"], tc.m.Anchor)
			}
		})
	}
}

func TestMoveRenumbersTheInitiativeWhenTheGapIsLessThanTwo(t *testing.T) {
	s := newStore(t)
	backlog(t, s, "aa", 4)
	backlog(t, s, "bb", 2)
	for ref, rank := range map[string]int64{"aa-1": 10, "aa-2": 11, "aa-3": 12, "aa-4": 500} {
		setRank(t, s, ref, rank)
	}
	otherBefore := ranks(t, s, "bb-1", "bb-2")
	got, err := s.Move(ctx, mover, "key:mv", "aa-4", Move{Position: PositionBefore, Anchor: "aa-2"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"aa-1", "aa-4", "aa-2", "aa-3"}; !reflect.DeepEqual(order(t, s), want) {
		t.Fatalf("order = %v, want %v", order(t, s), want)
	}
	if got.BacklogRank != 1536 {
		t.Errorf("moved rank = %d, want 1536 (the midpoint of 1024 and 2048 after the renumber)", got.BacklogRank)
	}
	if want := []int64{1024, 2048, 3072}; !reflect.DeepEqual(ranks(t, s, "aa-1", "aa-2", "aa-3"), want) {
		t.Errorf("renumbered ranks = %v, want %v", ranks(t, s, "aa-1", "aa-2", "aa-3"), want)
	}
	if !reflect.DeepEqual(ranks(t, s, "bb-1", "bb-2"), otherBefore) {
		t.Errorf("another initiative was renumbered: %v, was %v", ranks(t, s, "bb-1", "bb-2"), otherBefore)
	}
	ev := events(t, s, EventMoved)
	want := map[string]any{"ref": "aa-4", "position": "before", "anchor": "aa-2", "renumbered": true}
	if len(ev) != 1 || !reflect.DeepEqual(ev[0].Data, want) {
		t.Fatalf("events = %+v, want one with data %v", ev, want)
	}
}

func TestMoveRenumbersOnATieAndMovesRelativeToTheRenumberedOrder(t *testing.T) {
	s := newStore(t)
	backlog(t, s, "aa", 3)
	for _, ref := range []string{"aa-1", "aa-2", "aa-3"} {
		setRank(t, s, ref, 7)
	}
	got, err := s.Move(ctx, mover, "key:mv", "aa-3", Move{Position: PositionAfter, Anchor: "aa-1"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"aa-1", "aa-3", "aa-2"}; !reflect.DeepEqual(order(t, s), want) || got.BacklogRank != 1536 {
		t.Fatalf("order %v rank %d, want %v and 1536", order(t, s), got.BacklogRank, want)
	}
	if ev := events(t, s, EventMoved); len(ev) != 1 || ev[0].Data["renumbered"] != true {
		t.Errorf("events = %+v, want renumbered true", ev)
	}
}

func TestMoveCountsDoneAndClosedTasksOfTheInitiative(t *testing.T) {
	s := newStore(t)
	backlog(t, s, "aa", 4)
	if _, err := s.Done(ctx, who, "key:a", "aa-1", DoneOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Close(ctx, who, "key:a", "aa-4", "dropped"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(ctx, mover, "key:mv", "aa-2", Move{Position: PositionTop}); err != nil {
		t.Fatal(err)
	}
	if got := ranks(t, s, "aa-2"); got[0] != 0 {
		t.Fatalf("top over a done first task = %v, want 0 (the done task's 1024 counts)", got)
	}
	if _, err := s.Move(ctx, mover, "key:mv", "aa-3", Move{Position: PositionBottom}); err != nil {
		t.Fatal(err)
	}
	if got := ranks(t, s, "aa-3"); got[0] != 5120 {
		t.Fatalf("bottom under a closed last task = %v, want 5120 (the closed task's 4096 counts)", got)
	}
	if _, err := s.Move(ctx, mover, "key:mv", "aa-2", Move{Position: PositionAfter, Anchor: "aa-1"}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"aa-1", "aa-2", "aa-4", "aa-3"}; !reflect.DeepEqual(order(t, s), want) {
		t.Fatalf("order = %v, want %v after a move behind a done anchor", order(t, s), want)
	}
}

func TestMovesThatLeaveTheOrderUnchangedWriteNothing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tasks int
		ref   string
		m     Move
	}{
		{"a task alone, top", 1, "aa-1", Move{Position: PositionTop}},
		{"a task alone, bottom", 1, "aa-1", Move{Position: PositionBottom}},
		{"already first", 3, "aa-1", Move{Position: PositionTop}},
		{"already last", 3, "aa-3", Move{Position: PositionBottom}},
		{"already just before the anchor", 3, "aa-1", Move{Position: PositionBefore, Anchor: "aa-2"}},
		{"already just after the anchor", 3, "aa-3", Move{Position: PositionAfter, Anchor: "aa-2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(t)
			backlog(t, s, "aa", tc.tasks)
			before := backlogSnapshot(t, s)
			got, err := s.Move(ctx, audit2("never@host"), "key:mv", tc.ref, tc.m)
			if err != nil {
				t.Fatal(err)
			}
			if after := backlogSnapshot(t, s); after != before {
				t.Fatalf("a no-op move wrote:\nbefore %s\nafter  %s", before, after)
			}
			if got.Ref != tc.ref || got.BacklogRank != ranks(t, s, tc.ref)[0] {
				t.Errorf("answer = %s rank %d, want the unchanged task", got.Ref, got.BacklogRank)
			}
			if n := count(t, s, `SELECT count(*) FROM events WHERE type = 'task_moved'`); n != 0 {
				t.Errorf("%d task_moved events, want 0", n)
			}
		})
	}
}

func TestMoveRefusalsAreTypedAndChangeNothing(t *testing.T) {
	setup := func(t *testing.T) Store {
		s := newStore(t)
		backlog(t, s, "aa", 3)
		backlog(t, s, "bb", 1)
		return s
	}
	for _, tc := range []struct {
		name string
		prep func(t *testing.T, s Store)
		ref  string
		m    Move
		is   error
		as   any
	}{
		{name: "an anchor in another initiative", ref: "aa-1", m: Move{Position: PositionBefore, Anchor: "bb-1"}, is: ErrInvalid, as: &InvalidError{}},
		{name: "an anchor equal to the task", ref: "aa-2", m: Move{Position: PositionAfter, Anchor: "aa-2"}, is: ErrInvalid, as: &InvalidError{}},
		{name: "an unknown task", ref: "aa-9", m: Move{Position: PositionTop}, is: ErrNotFound},
		{name: "an unknown anchor", ref: "aa-1", m: Move{Position: PositionAfter, Anchor: "aa-9"}, is: ErrNotFound},
		{name: "a done task", ref: "aa-1", m: Move{Position: PositionBottom}, is: ErrConflict, as: &ConflictError{},
			prep: func(t *testing.T, s Store) { must(t)(s.Done(ctx, who, "key:a", "aa-1", DoneOptions{})) }},
		{name: "a closed task", ref: "aa-1", m: Move{Position: PositionBottom}, is: ErrConflict, as: &ConflictError{},
			prep: func(t *testing.T, s Store) { must(t)(s.Close(ctx, who, "key:a", "aa-1", "dropped")) }},
		{name: "a task of a closed initiative", ref: "aa-1", m: Move{Position: PositionBottom}, is: ErrInitiativeClosed,
			prep: func(t *testing.T, s Store) {
				if _, err := s.Store.Writer().ExecContext(ctx, `UPDATE initiatives SET status = 'closed' WHERE slug = 'aa'`); err != nil {
					t.Fatal(err)
				}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := setup(t)
			if tc.prep != nil {
				tc.prep(t, s)
			}
			before := backlogSnapshot(t, s)
			_, err := s.Move(ctx, audit2("never@host"), "key:mv", tc.ref, tc.m)
			if !errors.Is(err, tc.is) {
				t.Fatalf("Move = %v, want %v", err, tc.is)
			}
			switch want := tc.as.(type) {
			case *InvalidError:
				if !errors.As(err, want) || want.Next == "" {
					t.Errorf("error %v is not an InvalidError with a next", err)
				}
			case *ConflictError:
				if !errors.As(err, want) || want.Status == "" {
					t.Errorf("error %v is not a ConflictError naming the status", err)
				}
			}
			if after := backlogSnapshot(t, s); after != before {
				t.Fatalf("a refused move changed rows:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}

func TestMoveRefusesAnAnchorInAnotherInitiativeSayingRefilingIsNotSupported(t *testing.T) {
	s := newStore(t)
	backlog(t, s, "aa", 1)
	backlog(t, s, "bb", 1)
	_, err := s.Move(ctx, who, "key:mv", "aa-1", Move{Position: PositionAfter, Anchor: "bb-1"})
	var bad InvalidError
	if !errors.As(err, &bad) || !strings.Contains(bad.Next, "re-filing") {
		t.Fatalf("Move = %v, want an InvalidError whose next says re-filing is not supported", err)
	}
}

func TestMoveRefusesAPositionThatDoesNotFitItsAnchor(t *testing.T) {
	for name, m := range map[string]Move{
		"no position":      {},
		"an unknown one":   {Position: "middle"},
		"top with anchor":  {Position: PositionTop, Anchor: "aa-2"},
		"bottom with one":  {Position: PositionBottom, Anchor: "aa-2"},
		"before no anchor": {Position: PositionBefore},
		"after no anchor":  {Position: PositionAfter},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			backlog(t, s, "aa", 3)
			before := backlogSnapshot(t, s)
			_, err := s.Move(ctx, who, "key:mv", "aa-1", m)
			var bad InvalidError
			if !errors.Is(err, ErrInvalid) || !errors.As(err, &bad) || bad.Next == "" {
				t.Fatalf("Move = %v, want an InvalidError with a next", err)
			}
			if backlogSnapshot(t, s) != before {
				t.Error("a refused move changed rows")
			}
		})
	}
}
