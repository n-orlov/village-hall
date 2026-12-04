package tasks

import (
	"errors"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/domain"
)

// The version of a task is its updated_at, stored in whole milliseconds. Every committed state change must move it,
// also when the clock still reads the instant of the previous write, or an If-Match read between the two writes would
// match the second write's result.

var sameTick = t0.Add(48 * time.Hour)

// versionWorld is initiative aa with three open tasks and a watch task aa-4, and a Store whose clock reads sameTick
// for every call after the set-up.
func versionWorld(t *testing.T, leg string) Store {
	t.Helper()
	s := newStoreOn(t, leg)
	backlog(t, s, "aa", 3)
	cadence := int64(3600)
	if _, err := s.Create(ctx, who, "key:w", New{Initiative: "aa", Title: "watch", Kind: domain.KindWatch, CadenceSeconds: &cadence}); err != nil {
		t.Fatal(err)
	}
	return fixedClock(s, sameTick)
}

func titleTo(v string) Patch { return Patch{Title: Field[string]{Set: true, Value: v}} }

// stale sends a conditional title patch naming etag and wants the refusal and no write.
func stale(t *testing.T, s Store, ref, etag string) {
	t.Helper()
	before := backlogSnapshot(t, s)
	events := count(t, s, `SELECT count(*) FROM events`)
	p := titleTo("never written")
	p.IfMatch = &etag
	_, err := s.Patch(ctx, who, "key:caller", ref, p)
	var se StaleError
	if !errors.Is(err, ErrStale) || !errors.As(err, &se) || se.Ref != ref {
		t.Fatalf("patch with the previous version %s: %v, want a StaleError for %s", etag, err, ref)
	}
	if after := backlogSnapshot(t, s); after != before {
		t.Errorf("a stale patch changed the tasks:\n%s\n%s", before, after)
	}
	if n := count(t, s, `SELECT count(*) FROM events`); n != events {
		t.Errorf("a stale patch appended %d events", n-events)
	}
	if got, _ := s.Get(ctx, ref); got.Title == "never written" {
		t.Error("a stale patch wrote the title")
	}
}

func TestEveryStateChangeMovesTheVersionInTheSameClockTick(t *testing.T) {
	eachLeg(t, func(t *testing.T, leg string) {
		s := versionWorld(t, leg)
		steps := []struct {
			name string
			ref  string
			do   func() error
		}{
			{"patch", "aa-1", func() error { _, err := s.Patch(ctx, who, "p", "aa-1", titleTo("one")); return err }},
			{"patch again", "aa-1", func() error { _, err := s.Patch(ctx, who, "p", "aa-1", titleTo("two")); return err }},
			{"tag added", "aa-1", func() error { _, err := s.AddTag(ctx, who, "p", "aa-1", "home"); return err }},
			{"second tag added", "aa-1", func() error { _, err := s.AddTag(ctx, who, "p", "aa-1", "ralph"); return err }},
			{"tag removed", "aa-1", func() error { _, err := s.RemoveTag(ctx, who, "p", "aa-1", "home"); return err }},
			{"move to top", "aa-3", func() error { _, err := s.Move(ctx, who, "p", "aa-3", Move{Position: "top"}); return err }},
			{"move to bottom", "aa-3", func() error { _, err := s.Move(ctx, who, "p", "aa-3", Move{Position: "bottom"}); return err }},
			{"move before", "aa-3", func() error {
				_, err := s.Move(ctx, who, "p", "aa-3", Move{Position: "before", Anchor: "aa-2"})
				return err
			}},
			{"check", "aa-4", func() error {
				_, err := s.Check(ctx, who, "p", "aa-4", "looked", nil)
				return err
			}},
			{"done", "aa-2", func() error { _, err := s.Done(ctx, who, "p", "aa-2", DoneOptions{}); return err }},
			{"reopen", "aa-2", func() error { _, err := s.Reopen(ctx, who, "p", "aa-2"); return err }},
			{"close", "aa-2", func() error { _, err := s.Close(ctx, who, "p", "aa-2", "dropped"); return err }},
		}
		for _, st := range steps {
			before, err := s.Get(ctx, st.ref)
			if err != nil {
				t.Fatal(err)
			}
			if err := st.do(); err != nil {
				t.Fatalf("%s: %v", st.name, err)
			}
			after, _ := s.Get(ctx, st.ref)
			if !after.UpdatedAt.After(before.UpdatedAt) {
				t.Errorf("%s: updated_at %v did not move past %v", st.name, after.UpdatedAt, before.UpdatedAt)
			}
			if Matches(ETag(before.UpdatedAt), after.UpdatedAt) {
				t.Errorf("%s: the version read before still matches", st.name)
			}
			if st.name != "close" { // a closed task is refused before the version is compared
				stale(t, s, st.ref, ETag(before.UpdatedAt))
			}
		}
	})
}

func TestTheVersionIsTheActualUpdatedAtWhenTheClockIsPastIt(t *testing.T) {
	eachLeg(t, func(t *testing.T, leg string) {
		s := versionWorld(t, leg)
		first, err := s.Patch(ctx, who, "p", "aa-1", titleTo("one"))
		if err != nil {
			t.Fatal(err)
		}
		if !first.UpdatedAt.Equal(sameTick) {
			t.Fatalf("a write on a clock past the stored version has updated_at %v, want the clock %v", first.UpdatedAt, sameTick)
		}
		later := sameTick.Add(time.Hour)
		second, err := fixedClock(s, later).Patch(ctx, who, "p", "aa-1", titleTo("two"))
		if err != nil {
			t.Fatal(err)
		}
		if !second.UpdatedAt.Equal(later) {
			t.Errorf("updated_at %v, want the clock %v", second.UpdatedAt, later)
		}
		// A clock that went back still moves the version forward by the one millisecond.
		back, err := fixedClock(s, sameTick.Add(-time.Hour)).Patch(ctx, who, "p", "aa-1", titleTo("three"))
		if err != nil {
			t.Fatal(err)
		}
		if want := later.Add(time.Millisecond); !back.UpdatedAt.Equal(want) {
			t.Errorf("updated_at after a clock step back is %v, want %v", back.UpdatedAt, want)
		}
	})
}

func TestANoOpDoesNotMoveTheVersion(t *testing.T) {
	eachLeg(t, func(t *testing.T, leg string) {
		s := versionWorld(t, leg)
		if _, err := s.AddTag(ctx, who, "p", "aa-1", "home"); err != nil {
			t.Fatal(err)
		}
		cur, _ := s.Get(ctx, "aa-1")
		etag := ETag(cur.UpdatedAt)
		same := titleTo(cur.Title)
		same.IfMatch = &etag
		noops := map[string]func() error{
			"patch to the same title": func() error { _, err := s.Patch(ctx, who, "p", "aa-1", same); return err },
			"tag added twice":         func() error { _, err := s.AddTag(ctx, who, "p", "aa-1", "home"); return err },
			"absent tag removed":      func() error { _, err := s.RemoveTag(ctx, who, "p", "aa-1", "ralph"); return err },
			"move to where it is": func() error {
				_, err := s.Move(ctx, who, "p", "aa-1", Move{Position: "top"})
				return err
			},
		}
		for name, do := range noops {
			if err := do(); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if got, _ := s.Get(ctx, "aa-1"); !got.UpdatedAt.Equal(cur.UpdatedAt) {
				t.Errorf("%s moved updated_at from %v to %v", name, cur.UpdatedAt, got.UpdatedAt)
			}
		}
	})
}

func TestATaskReopenedByTheUpgradeMovesItsVersionInTheSameTick(t *testing.T) {
	s, ls, tk := leased(t)
	startLease(t, ls, who, tk.Ref, "work")
	forceDone(t, s, tk.Ref)
	at := s.Now()
	if _, err := s.Store.Writer().ExecContext(ctx, `UPDATE tasks SET updated_at = ? WHERE id = ?`, at.UnixMilli(), tk.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := fixedClock(s, at).ReopenLeased(ctx); err != nil || n != 1 {
		t.Fatalf("ReopenLeased = %d, %v, want 1", n, err)
	}
	got, _ := s.Get(ctx, tk.Ref)
	if want := at.Add(time.Millisecond); !got.UpdatedAt.Equal(want) {
		t.Errorf("updated_at %v, want %v", got.UpdatedAt, want)
	}
}
