package checkin

import (
	"slices"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/cursors"
	"github.com/n-orlov/village-hall/internal/notes"
)

// noteAged posts a broadcast note by bob that is exactly age old at t0, and
// leaves the clock at t0.
func (e env) noteAged(t *testing.T, age time.Duration, summary string) notes.Note {
	t.Helper()
	*e.Now = t0.Add(-age)
	k, err := e.Notes.Post(ctx, bob, "k", notes.New{Summary: summary})
	if err != nil {
		t.Fatal(err)
	}
	*e.Now = t0
	return k
}

func (e env) tableRows(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := e.S.Leases.Store.Reader().QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func summaries(items []notes.Note) []string {
	out := make([]string, len(items))
	for i, k := range items {
		out[i] = k.Summary
	}
	return out
}

func sameStrings(a []string, b ...string) bool { return slices.Equal(a, b) }

func TestAnActorWithNoCursorCatchesUpOnlyOnTheLastDayOfNotes(t *testing.T) {
	e := newEnv(t)
	e.noteAged(t, 72*time.Hour, "3d")
	e.noteAged(t, 25*time.Hour, "25h")
	recent := e.noteAged(t, 2*time.Hour, "2h")
	r := e.catchup(t)
	if !sameStrings(summaries(r.Notes), "2h") || r.NotesMore != 0 {
		t.Fatalf("catch-up of an actor with no cursor = %v (more %d), want only the 2h note", summaries(r.Notes), r.NotesMore)
	}
	if pos, _ := e.Cur.Get(ctx, me.Handle, cursors.StreamNotes); pos != recent.ID {
		t.Errorf("cursor = %q, want the 2h note %s", pos, recent.ID)
	}
}

func TestAnActorWithNoCursorChecksInWithOnlyTheLastDayOfNotes(t *testing.T) {
	e := newEnv(t)
	e.noteAged(t, 72*time.Hour, "3d")
	e.noteAged(t, 25*time.Hour, "25h")
	e.noteAged(t, 2*time.Hour, "2h")
	r := e.check(t)
	if !sameStrings(summaries(r.Notes), "2h") || r.NotesMore != 0 {
		t.Fatalf("check-in of an actor with no cursor = %v (more %d), want only the 2h note", summaries(r.Notes), r.NotesMore)
	}
}

func TestACatchupOfOnlyOldNotesReturnsNothingAndWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.noteAged(t, 72*time.Hour, "3d")
	e.noteAged(t, 48*time.Hour, "2d")
	events, curs, actors := e.tableRows(t, "events"), e.tableRows(t, "cursors"), e.tableRows(t, "actors")
	r := e.catchup(t)
	if r.Notes == nil || len(r.Notes) != 0 || r.NotesMore != 0 {
		t.Errorf("catch-up over only old notes = %+v, want an empty non-nil list", r)
	}
	for table, was := range map[string]int{"events": events, "cursors": curs, "actors": actors} {
		if got := e.tableRows(t, table); got != was {
			t.Errorf("%s rows = %d, were %d: a catch-up that returned nothing wrote", table, got, was)
		}
	}
}

func TestACursorOnAnOldNoteKeepsEveryNoteAfterItWhateverTheirAge(t *testing.T) {
	e := newEnv(t)
	first := e.noteAged(t, 72*time.Hour, "3d")
	e.noteAged(t, 48*time.Hour, "2d")
	e.noteAged(t, 2*time.Hour, "2h")
	if _, err := e.Cur.Set(ctx, me, cursors.StreamNotes, first.ID); err != nil {
		t.Fatal(err)
	}
	r := e.catchup(t)
	if !sameStrings(summaries(r.Notes), "2d", "2h") {
		t.Errorf("catch-up with a cursor on the 3d note = %v, want 2d then 2h", summaries(r.Notes))
	}
}

func TestTheDayStartIncludesANoteExactlyADayOldAndExcludesOneMillisecondOlder(t *testing.T) {
	e := newEnv(t)
	e.noteAged(t, NotesWindow+time.Millisecond, "just outside")
	e.noteAged(t, NotesWindow, "exactly a day")
	e.noteAged(t, NotesWindow-time.Millisecond, "just inside")
	if got := summaries(e.check(t).Notes); !sameStrings(got, "exactly a day", "just inside") {
		t.Errorf("check-in notes = %v, want exactly a day, just inside", got)
	}
	if got := summaries(e.catchup(t).Notes); !sameStrings(got, "exactly a day", "just inside") {
		t.Errorf("catch-up notes = %v, want exactly a day, just inside", got)
	}
}

func TestTheDayStartCountsTheNotesBeyondTheLimitOnlyWithinTheDay(t *testing.T) {
	e := newEnv(t)
	for range CatchupNotesLimit + 1 {
		e.noteAged(t, 25*time.Hour, "old")
	}
	for range CatchupNotesLimit + 3 {
		e.noteAged(t, time.Hour, "new")
	}
	r := e.catchup(t)
	if len(r.Notes) != CatchupNotesLimit || r.NotesMore != 3 {
		t.Errorf("catch-up = %d notes, %d more, want %d and 3: the old notes must not count", len(r.Notes), r.NotesMore, CatchupNotesLimit)
	}
}

// When every note is older than the day, a no-cursor check-in and a default
// catch-up read none, and a note written after that (so with a higher id) is
// read by the next of each: the empty window must not match later notes out.
func TestANoteWrittenAfterAnEmptyDayWindowIsStillReadByTheNextRead(t *testing.T) {
	e := newEnv(t)
	e.noteAged(t, 72*time.Hour, "3d")
	e.noteAged(t, 25*time.Hour, "25h")
	if r := e.check(t); len(r.Notes) != 0 || r.NotesMore != 0 {
		t.Fatalf("check-in over only old notes = %v (more %d), want none", summaries(r.Notes), r.NotesMore)
	}
	if r := e.catchup(t); len(r.Notes) != 0 || r.NotesMore != 0 {
		t.Fatalf("catch-up over only old notes = %v (more %d), want none", summaries(r.Notes), r.NotesMore)
	}
	e.noteAged(t, time.Hour, "1h")
	if r := e.check(t); !sameStrings(summaries(r.Notes), "1h") || r.NotesMore != 0 {
		t.Errorf("check-in after a note was written = %v (more %d), want the 1h note", summaries(r.Notes), r.NotesMore)
	}
	if r := e.catchup(t); !sameStrings(summaries(r.Notes), "1h") || r.NotesMore != 0 {
		t.Errorf("catch-up after a note was written = %v (more %d), want the 1h note", summaries(r.Notes), r.NotesMore)
	}
}
