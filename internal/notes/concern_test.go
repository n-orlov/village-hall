package notes

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/store"
)

func noteRefs(items []Note) string {
	out := make([]string, len(items))
	for i, k := range items {
		out[i] = k.Ref
	}
	return strings.Join(out, ",")
}

func TestConcerningKeepsTasksResourcesMentionsAndBroadcasts(t *testing.T) {
	e := newEnv(t)
	onTask := e.postAs(t, bob, New{Task: "aa-1", Summary: "on my task"})
	e.postAs(t, bob, New{Task: "aa-2", Summary: "on another task"})
	e.postAs(t, bob, New{Initiative: "aa", Summary: "on an initiative"})
	onRes := e.postAs(t, bob, New{Task: "bb-1", Resource: "db:x", Summary: "on my resource"})
	e.postAs(t, bob, New{Resource: "db:y", Task: "bb-1", Summary: "on another resource"})
	mention := e.postAs(t, bob, New{Task: "bb-1", Summary: "hi", Mentions: []string{me.Handle}})
	e.postAs(t, bob, New{Task: "bb-1", Summary: "hi someone else", Mentions: []string{"x" + me.Handle}})
	broadcast := e.postAs(t, bob, New{Summary: "everyone"})
	broadcastRes := e.postAs(t, bob, New{Summary: "everyone about a host", Resource: "host:z"})
	c := Concern{Handle: me.Handle, Tasks: []string{"aa-1"}, Resources: []string{"db:x"}}
	got, more, err := e.S.Concerning(ctx, c, 20)
	want := strings.Join([]string{onTask.Ref, onRes.Ref, mention.Ref, broadcast.Ref, broadcastRes.Ref}, ",")
	if err != nil || noteRefs(got) != want || more != 0 {
		t.Fatalf("Concerning = %s, %d, %v; want %s", noteRefs(got), more, err, want)
	}
	if got[0].HasBody || got[0].Body != "" {
		t.Errorf("a summary carries no body: %+v", got[0])
	}
	got, more, err = e.S.Concerning(ctx, Concern{Handle: me.Handle}, 20)
	if want = strings.Join([]string{mention.Ref, broadcast.Ref, broadcastRes.Ref}, ","); err != nil || noteRefs(got) != want || more != 0 {
		t.Errorf("with no lease Concerning = %s, %v; want %s", noteRefs(got), err, want)
	}
}

func TestConcerningPagesAfterTheCursorAndCountsTheRest(t *testing.T) {
	e := newEnv(t)
	first := e.post(t, New{Summary: "one"})
	e.post(t, New{Summary: "two"})
	e.post(t, New{Summary: "three"})
	got, more, err := e.S.Concerning(ctx, Concern{Handle: me.Handle}, 2)
	if err != nil || noteRefs(got) != "N1,N2" || more != 1 {
		t.Fatalf("first page = %s, %d, %v; want N1,N2 and 1 more", noteRefs(got), more, err)
	}
	got, more, err = e.S.Concerning(ctx, Concern{Handle: me.Handle, After: first.ID}, 20)
	if err != nil || noteRefs(got) != "N2,N3" || more != 0 {
		t.Errorf("after N1 = %s, %d, %v; want N2,N3", noteRefs(got), more, err)
	}
	got, more, err = e.S.Concerning(ctx, Concern{Handle: me.Handle, After: "N3"}, 20)
	if err != nil || len(got) != 0 || got == nil || more != 0 {
		t.Errorf("after the last = %v, %d, %v; want none", got, more, err)
	}
}

func TestConcerningRefusesAnUnknownTaskAndABadAfter(t *testing.T) {
	e := newEnv(t)
	if _, _, err := e.S.Concerning(ctx, Concern{Handle: "a", Tasks: []string{"zz-9"}}, 20); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown task: %v, want ErrNotFound", err)
	}
	if _, _, err := e.S.Concerning(ctx, Concern{Handle: "a", After: "nonsense"}, 20); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad after: %v, want ErrInvalid", err)
	}
}

// A note that concerns the actor for several reasons is counted once, whichever
// reasons overlap, with and without the after cursor.
func TestConcerningCountsANoteOnceWhateverReasonsOverlap(t *testing.T) {
	e := newEnv(t)
	first := e.postAs(t, bob, New{Summary: "broadcast mentioning me", Mentions: []string{me.Handle}})
	e.postAs(t, bob, New{Task: "aa-1", Resource: "db:x", Summary: "task, resource and mention", Mentions: []string{me.Handle}})
	e.postAs(t, bob, New{Task: "aa-1", Resource: "db:x", Summary: "task and resource"})
	e.postAs(t, bob, New{Task: "bb-1", Resource: "db:x", Summary: "resource only"})
	e.postAs(t, bob, New{Task: "bb-1", Summary: "not for me", Mentions: []string{"x" + me.Handle}})
	e.postAs(t, bob, New{Summary: "broadcast"})
	c := Concern{Handle: me.Handle, Tasks: []string{"aa-1"}, Resources: []string{"db:x"}}
	got, more, err := e.S.Concerning(ctx, c, 1)
	if err != nil || len(got) != 1 || more != 4 {
		t.Fatalf("first page = %s, %d, %v; want one note and 4 more", noteRefs(got), more, err)
	}
	c.After = first.ID
	got, more, err = e.S.Concerning(ctx, c, 2)
	if err != nil || noteRefs(got) != "N2,N3" || more != 2 {
		t.Errorf("after the first = %s, %d, %v; want N2,N3 and 2 more", noteRefs(got), more, err)
	}
}

// The count of the broadcasts walks the partial broadcast index, not the index
// of a column that is NULL for almost every note (migration 00011).
func TestTheBroadcastCountWalksTheBroadcastIndex(t *testing.T) {
	e := newEnv(t)
	rows, err := e.S.Store.Reader().QueryContext(ctx, `EXPLAIN QUERY PLAN SELECT k.id FROM notes k WHERE `+broadcastSQL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if !strings.Contains(strings.Join(plan, "; "), "notes_broadcast") {
		t.Errorf("the broadcast count's plan = %v, want it to use notes_broadcast", plan)
	}
}

// A task named by its ULID in TaskIDs concerns the actor like one named by ref in
// Tasks, and the two lists add up.
func TestConcerningTakesTaskIDsAsWellAsRefs(t *testing.T) {
	e := newEnv(t)
	byRef := e.postAs(t, bob, New{Task: "aa-1", Summary: "on a task named by ref"})
	byID := e.postAs(t, bob, New{Task: "aa-2", Summary: "on a task named by id"})
	e.postAs(t, bob, New{Task: "bb-1", Summary: "on a task of no concern"})
	var id string
	if err := e.S.Store.Reader().QueryRowContext(ctx, `SELECT t.id FROM tasks t JOIN notes k ON k.task_id = t.id WHERE k.id = ?`, byID.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	got, more, err := e.S.Concerning(ctx, Concern{Handle: me.Handle, Tasks: []string{"aa-1"}, TaskIDs: []string{id}}, 20)
	if want := byRef.Ref + "," + byID.Ref; err != nil || noteRefs(got) != want || more != 0 {
		t.Errorf("Concerning = %s, %d, %v; want %s", noteRefs(got), more, err, want)
	}
}

func TestNotBeforeKeepsNotesCreatedAtOrAfterIt(t *testing.T) {
	e := newEnv(t)
	base := e.Clock.now.Add(time.Hour)
	var all []Note
	for i, s := range []string{"early", "on", "late"} {
		e.Clock.now = base.Add(time.Duration(i) * time.Minute)
		all = append(all, e.postAs(t, bob, New{Summary: s}))
	}
	e.Clock.now = base.Add(time.Hour)
	from := all[1].CreatedAt
	got, more, err := e.S.Concerning(ctx, Concern{Handle: me.Handle, NotBefore: from}, 20)
	if err != nil || noteRefs(got) != all[1].Ref+","+all[2].Ref || more != 0 {
		t.Errorf("Concerning NotBefore = %s, %d more, %v; want the notes created at or after it", noteRefs(got), more, err)
	}
	got, more, err = e.S.After(ctx, "", from, 1)
	if err != nil || noteRefs(got) != all[1].Ref || more != 1 {
		t.Errorf("After NotBefore = %s, %d more, %v; want the first of the two and 1 more", noteRefs(got), more, err)
	}
	got, _, err = e.S.After(ctx, "", from.Add(time.Microsecond), 20)
	if err != nil || noteRefs(got) != all[2].Ref {
		t.Errorf("After a microsecond past the note = %s, %v; want the later one only", noteRefs(got), err)
	}
	got, _, err = e.S.After(ctx, "", from.Add(time.Millisecond), 20)
	if err != nil || noteRefs(got) != all[2].Ref {
		t.Errorf("After a millisecond past the note = %s, %v; want the later one only", noteRefs(got), err)
	}
}

func TestNotBeforeEarlierThanEveryNoteKeepsThemAllAndNoNotesIsNone(t *testing.T) {
	e := newEnv(t)
	from := e.Clock.now.Add(-time.Hour)
	got, more, err := e.S.Concerning(ctx, Concern{Handle: me.Handle, NotBefore: from}, 20)
	if err != nil || len(got) != 0 || more != 0 {
		t.Errorf("Concerning NotBefore over no notes = %s, %d more, %v; want none", noteRefs(got), more, err)
	}
	a := e.postAs(t, bob, New{Summary: "first"})
	b := e.postAs(t, bob, New{Summary: "second"})
	got, more, err = e.S.Concerning(ctx, Concern{Handle: me.Handle, NotBefore: from}, 20)
	if err != nil || noteRefs(got) != a.Ref+","+b.Ref || more != 0 {
		t.Errorf("Concerning NotBefore earlier than every note = %s, %d more, %v; want both", noteRefs(got), more, err)
	}
	got, _, err = e.S.After(ctx, "", from, 20)
	if err != nil || noteRefs(got) != a.Ref+","+b.Ref {
		t.Errorf("After NotBefore earlier than every note = %s, %v; want both", noteRefs(got), err)
	}
}

func TestNotBeforeReportsAFailedLookupOfTheWindow(t *testing.T) {
	e := newEnv(t)
	gone, cancel := context.WithCancel(ctx)
	cancel()
	from := e.Clock.now.Add(-time.Hour)
	if _, _, err := e.S.Concerning(gone, Concern{Handle: me.Handle, NotBefore: from}, 20); err == nil {
		t.Error("Concerning NotBefore on a cancelled context = nil error, want the failed lookup")
	}
	if _, _, err := e.S.After(gone, "", from, 20); err == nil {
		t.Error("After NotBefore on a cancelled context = nil error, want the failed lookup")
	}
}

func TestNewestIsTheLastPostedNoteAndEmptyWithNone(t *testing.T) {
	e := newEnv(t)
	if id, err := e.S.Newest(ctx); err != nil || id != "" {
		t.Fatalf("Newest with no notes = %q, %v; want empty", id, err)
	}
	e.post(t, New{Summary: "one"})
	last := e.post(t, New{Task: "aa-2", Summary: "two"})
	if id, err := e.S.Newest(ctx); err != nil || id != last.ID {
		t.Errorf("Newest = %q, %v; want %s", id, err, last.ID)
	}
}

// backdate rewrites the creation time of a note, as a note written out of id
// order has one: its id is newer than the time it was created.
func (e env) backdate(t *testing.T, n Note, at time.Time) {
	t.Helper()
	if _, err := e.S.Store.Writer().ExecContext(ctx, e.S.Store.Dialect().Rebind(`UPDATE notes SET created_at = ? WHERE id = ?`), store.EncodeTime(at), n.ID); err != nil {
		t.Fatal(err)
	}
}

// A note created in the window is kept whatever the ids of the old notes are
// relative to it: an old note with a newer id than a note of the window must not
// hide the window's note, in the concern count and in the catch-up read of all.
func TestNotBeforeKeepsEveryNoteOfTheWindowWhateverTheIDOrderOfTheOldOnes(t *testing.T) {
	e := newEnv(t)
	inWindow1 := e.postAs(t, bob, New{Summary: "in the window, lowest id"})
	oldHighID := e.postAs(t, bob, New{Summary: "old with a newer id"})
	inWindow2 := e.postAs(t, bob, New{Summary: "in the window, highest id"})
	oldHighID2 := e.postAs(t, bob, New{Summary: "another old one with a newer id"})
	from := e.Clock.now
	e.backdate(t, oldHighID, from.Add(-time.Hour))
	e.backdate(t, oldHighID2, from.Add(-48*time.Hour))
	e.backdate(t, inWindow1, from.Add(time.Minute))
	e.backdate(t, inWindow2, from)
	want := inWindow1.Ref + "," + inWindow2.Ref
	for _, limit := range []int{20, 1} {
		got, more, err := e.S.Concerning(ctx, Concern{Handle: me.Handle, NotBefore: from}, limit)
		if wantNow := strings.Split(want, ",")[:min(limit, 2)]; err != nil || noteRefs(got) != strings.Join(wantNow, ",") || more != 2-len(got) {
			t.Errorf("Concerning limit %d = %s, %d more, %v; want %v and %d more", limit, noteRefs(got), more, err, wantNow, 2-len(got))
		}
		got, more, err = e.S.After(ctx, "", from, limit)
		if err != nil || len(got) != min(limit, 2) || more != 2-len(got) || got[0].Ref != inWindow1.Ref {
			t.Errorf("After limit %d = %s, %d more, %v; want the window's notes and %d more", limit, noteRefs(got), more, err, 2-min(limit, 2))
		}
	}
}

// With notes in id order the window still starts after the newest old note, and
// an explicit cursor reads past the age bound's absence: notes older than the
// window are kept when the bound is the zero time.
func TestNotBeforeDropsOldNotesAndAnExplicitNoBoundKeepsThemAll(t *testing.T) {
	e := newEnv(t)
	old := e.postAs(t, bob, New{Summary: "old"})
	mid := e.postAs(t, bob, New{Summary: "in the window"})
	from := e.Clock.now
	e.backdate(t, old, from.Add(-time.Hour))
	e.backdate(t, mid, from.Add(time.Second))
	got, more, err := e.S.Concerning(ctx, Concern{Handle: me.Handle, NotBefore: from}, 20)
	if err != nil || noteRefs(got) != mid.Ref || more != 0 {
		t.Errorf("Concerning with a bound = %s, %d more, %v; want only the note of the window", noteRefs(got), more, err)
	}
	got, more, err = e.S.Concerning(ctx, Concern{Handle: me.Handle}, 20)
	if err != nil || noteRefs(got) != old.Ref+","+mid.Ref || more != 0 {
		t.Errorf("Concerning without a bound = %s, %d more, %v; want both", noteRefs(got), more, err)
	}
	got, _, err = e.S.After(ctx, old.ID, from, 20)
	if err != nil || noteRefs(got) != mid.Ref {
		t.Errorf("After the old note with a bound = %s, %v; want the note of the window", noteRefs(got), err)
	}
}

// When every note is older than the bound the window is empty and nothing is
// read, whether the notes are in id order or not.
func TestNotBeforeLaterThanEveryNoteReadsNone(t *testing.T) {
	e := newEnv(t)
	a := e.postAs(t, bob, New{Summary: "first"})
	b := e.postAs(t, bob, New{Summary: "second"})
	from := e.Clock.now.Add(time.Hour)
	for _, backdated := range []bool{false, true} {
		if backdated {
			e.backdate(t, a, from.Add(-2*time.Hour))
			e.backdate(t, b, from.Add(-time.Hour))
		}
		got, more, err := e.S.Concerning(ctx, Concern{Handle: me.Handle, NotBefore: from}, 20)
		if err != nil || len(got) != 0 || more != 0 {
			t.Errorf("Concerning NotBefore past every note (backdated %v) = %s, %d more, %v; want none", backdated, noteRefs(got), more, err)
		}
		got, more, err = e.S.After(ctx, "", from, 20)
		if err != nil || len(got) != 0 || more != 0 {
			t.Errorf("After NotBefore past every note (backdated %v) = %s, %d more, %v; want none", backdated, noteRefs(got), more, err)
		}
	}
}

// An empty window is the id above the newest note's: a note written after the
// read has a higher id and belongs to the window, in the concern and in the
// catch-up read, and a board with no note holds no bound at all.
func TestAnEmptyWindowStillAdmitsANoteWrittenLater(t *testing.T) {
	e := newEnv(t)
	from := e.Clock.now.Add(time.Hour)
	if got, more, err := e.S.Concerning(ctx, Concern{Handle: me.Handle, NotBefore: from}, 20); err != nil || len(got) != 0 || more != 0 {
		t.Fatalf("Concerning on a board with no note = %s, %d more, %v; want none", noteRefs(got), more, err)
	}
	old := e.postAs(t, bob, New{Summary: "old"})
	e.backdate(t, old, from.Add(-time.Hour))
	if got, more, err := e.S.Concerning(ctx, Concern{Handle: me.Handle, NotBefore: from}, 20); err != nil || len(got) != 0 || more != 0 {
		t.Fatalf("Concerning with only an old note = %s, %d more, %v; want none", noteRefs(got), more, err)
	}
	later := e.postAs(t, bob, New{Summary: "later"})
	e.backdate(t, later, from.Add(time.Minute))
	if got, more, err := e.S.Concerning(ctx, Concern{Handle: me.Handle, NotBefore: from}, 20); err != nil || noteRefs(got) != later.Ref || more != 0 {
		t.Errorf("Concerning after a note was written = %s, %d more, %v; want %s", noteRefs(got), more, err, later.Ref)
	}
	if got, more, err := e.S.After(ctx, "", from, 20); err != nil || noteRefs(got) != later.Ref || more != 0 {
		t.Errorf("After after a note was written = %s, %d more, %v; want %s", noteRefs(got), more, err, later.Ref)
	}
}
