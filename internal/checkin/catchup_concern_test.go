package checkin

import (
	"fmt"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/cursors"
	"github.com/n-orlov/village-hall/internal/leases"
	"github.com/n-orlov/village-hall/internal/notes"
)

// sixNotes is the board of the R2 criterion: me holds a live lease on aa-1 with
// resource db:x, and bob holds aa-3. It posts, in order, a broadcast, a note on
// aa-1, a note bound to db:x (on aa-2), a note mentioning me, a note on aa-3 and
// a note on initiative aa with no task. The first four concern me.
func sixNotes(t *testing.T) env {
	t.Helper()
	e := newEnv(t)
	e.addTask(t)
	e.advance(1)
	if _, err := e.S.Leases.Start(ctx, me, "k", leases.Start{Task: "aa-1", Intent: "work", Resources: []string{"db:x"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.S.Leases.Start(ctx, bob, "k", leases.Start{Task: "aa-3", Intent: "theirs"}); err != nil {
		t.Fatal(err)
	}
	e.note(t, bob, notes.New{Summary: "broadcast"})
	e.note(t, bob, notes.New{Task: "aa-1", Summary: "on my task"})
	e.note(t, bob, notes.New{Task: "aa-2", Resource: "db:x", Summary: "my resource"})
	e.note(t, bob, notes.New{Task: "aa-2", Summary: "mention", Mentions: []string{me.Handle}})
	e.note(t, bob, notes.New{Task: "aa-3", Summary: "their task"})
	e.note(t, bob, notes.New{Initiative: "aa", Summary: "initiative only"})
	return e
}

func TestADefaultCatchupReturnsTheNotesThatConcernTheCallerOldestFirstOnce(t *testing.T) {
	e := sixNotes(t)
	r := e.catchup(t)
	if got := summaries(r.Notes); !sameStrings(got, "broadcast", "on my task", "my resource", "mention") || r.NotesMore != 0 {
		t.Fatalf("catch-up = %v (%d more), want the first four notes in order", got, r.NotesMore)
	}
	if again := e.catchup(t); len(again.Notes) != 0 || again.NotesMore != 0 {
		t.Errorf("a second catch-up returned %v", summaries(again.Notes))
	}
}

func TestACheckInAndADefaultCatchupListTheSameNotes(t *testing.T) {
	e := sixNotes(t)
	checked := map[string]bool{}
	for _, k := range e.check(t).Notes {
		checked[k.Summary] = true
	}
	caught := map[string]bool{}
	for _, k := range e.catchup(t).Notes {
		caught[k.Summary] = true
	}
	for _, s := range []string{"broadcast", "on my task", "my resource", "mention", "their task", "initiative only"} {
		if checked[s] != caught[s] {
			t.Errorf("note %q: check-in lists it = %v, catch-up returns it = %v", s, checked[s], caught[s])
		}
	}
	if len(caught) != 4 {
		t.Errorf("catch-up returned %v, want four notes", caught)
	}
}

func TestACatchupReturnsANoteOnTheTaskOfANoticeTheCallerHolds(t *testing.T) {
	e := newEnv(t)
	e.advance(1)
	if _, err := e.S.Leases.Start(ctx, me, "k", leases.Start{Task: "aa-2", Intent: "jenkins is down", Notice: true}); err != nil {
		t.Fatal(err)
	}
	e.note(t, bob, notes.New{Task: "aa-1", Summary: "other task"})
	e.note(t, bob, notes.New{Task: "aa-2", Summary: "on my notice"})
	if got := summaries(e.check(t).Notes); !sameStrings(got, "on my notice") {
		t.Fatalf("check-in = %v, want only the note on my notice's task", got)
	}
	if got := summaries(e.catchup(t).Notes); !sameStrings(got, "on my notice") {
		t.Errorf("catch-up = %v, want only the note on my notice's task", got)
	}
}

func TestACatchupOfAnotherActorsNoticeDoesNotConcernTheCaller(t *testing.T) {
	e := newEnv(t)
	e.advance(1)
	if _, err := e.S.Leases.Start(ctx, bob, "k", leases.Start{Task: "aa-2", Intent: "freeze", Notice: true}); err != nil {
		t.Fatal(err)
	}
	e.note(t, bob, notes.New{Task: "aa-2", Summary: "on their notice"})
	if got := summaries(e.catchup(t).Notes); len(got) != 0 {
		t.Errorf("catch-up = %v, want none: another actor's notice is no concern of mine", got)
	}
}

func TestACatchupIgnoresALeaseThatRanOut(t *testing.T) {
	e := newEnv(t)
	e.advance(1)
	if _, err := e.S.Leases.Start(ctx, me, "k", leases.Start{Task: "aa-1", Intent: "work"}); err != nil {
		t.Fatal(err)
	}
	e.advance(48 * time.Hour)
	e.note(t, bob, notes.New{Task: "aa-1", Summary: "after it ran out"})
	if got := summaries(e.catchup(t).Notes); len(got) != 0 {
		t.Errorf("catch-up = %v, want none: the lease is no longer live", got)
	}
}

func TestACatchupOverInterleavedConcerningNotesReturnsEachExactlyOnceAcrossPages(t *testing.T) {
	e := newEnv(t)
	const total = CatchupNotesLimit + 5
	for i := range total {
		e.note(t, bob, notes.New{Summary: fmt.Sprintf("c%03d", i)})
		e.note(t, bob, notes.New{Task: "aa-2", Summary: fmt.Sprintf("x%03d", i)})
	}
	first := e.catchup(t)
	if len(first.Notes) != CatchupNotesLimit || first.NotesMore != 5 {
		t.Fatalf("first catch-up = %d notes, %d more, want %d and 5", len(first.Notes), first.NotesMore, CatchupNotesLimit)
	}
	if pos, _ := e.Cur.Get(ctx, me.Handle, cursors.StreamNotes); pos != first.Notes[CatchupNotesLimit-1].ID {
		t.Fatalf("cursor after the first call = %s, want the %dth returned note %s", pos, CatchupNotesLimit, first.Notes[CatchupNotesLimit-1].ID)
	}
	second := e.catchup(t)
	if len(second.Notes) != 5 || second.NotesMore != 0 {
		t.Fatalf("second catch-up = %d notes, %d more, want 5 and 0", len(second.Notes), second.NotesMore)
	}
	got := append(summaries(first.Notes), summaries(second.Notes)...)
	for i, s := range got {
		if want := fmt.Sprintf("c%03d", i); s != want {
			t.Fatalf("note %d = %s, want %s: a note was repeated or skipped", i, s, want)
		}
	}
	if third := e.catchup(t); len(third.Notes) != 0 {
		t.Errorf("third catch-up = %v", summaries(third.Notes))
	}
}

func (e env) notesCursor(t *testing.T) string {
	t.Helper()
	pos, err := e.Cur.Get(ctx, me.Handle, cursors.StreamNotes)
	if err != nil {
		t.Fatal(err)
	}
	return pos
}

func TestACatchupOverOnlyNonConcerningNotesAndNoAnswerReturnsNothingAndWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine"})
	e.note(t, bob, notes.New{Initiative: "aa", Summary: "nor this"})
	events, cursorRows, actors := e.tableRows(t, "events"), e.tableRows(t, "cursors"), e.tableRows(t, "actors")
	r := e.catchup(t)
	if len(r.Notes) != 0 || len(r.Answers) != 0 || r.NotesMore != 0 {
		t.Fatalf("catch-up = %+v, want nothing", r)
	}
	for table, was := range map[string]int{"events": events, "cursors": cursorRows, "actors": actors} {
		if got := e.tableRows(t, table); got != was {
			t.Errorf("%s rows = %d, were %d: a catch-up that returned nothing wrote", table, got, was)
		}
	}
}

func TestACatchupThatReturnsOnlyAnAnswerMovesTheCursorPastTheNonConcerningNotes(t *testing.T) {
	e := newEnv(t)
	k := e.ask(t, "me", "q")
	e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine"})
	newest := e.note(t, bob, notes.New{Initiative: "aa", Summary: "nor this"})
	e.answer(t, k.Ref)
	r := e.catchup(t)
	if askRefs(r.Answers) != k.Ref || len(r.Notes) != 0 {
		t.Fatalf("catch-up = %+v, want only the answer", r)
	}
	if pos := e.notesCursor(t); pos != newest.ID {
		t.Fatalf("cursor = %q, want the newest note %s", pos, newest.ID)
	}
	if again := e.catchup(t); len(again.Notes) != 0 || len(again.Answers) != 0 {
		t.Errorf("a third call returned %+v", again)
	}
}

func TestACatchupWithNoConcerningNoteLeftMovesTheCursorToTheNewestNote(t *testing.T) {
	e := newEnv(t)
	e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine before"})
	e.note(t, bob, notes.New{Summary: "broadcast"})
	newest := e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine after"})
	if r := e.catchup(t); !sameStrings(summaries(r.Notes), "broadcast") {
		t.Fatalf("catch-up = %v, want the broadcast", summaries(r.Notes))
	}
	if pos := e.notesCursor(t); pos != newest.ID {
		t.Errorf("cursor = %q, want the newest note %s, not the broadcast", pos, newest.ID)
	}
}

func TestACatchupWithConcerningNotesLeftStopsTheCursorAtTheLastReturnedNote(t *testing.T) {
	e := newEnv(t)
	for range CatchupNotesLimit + 1 {
		e.note(t, bob, notes.New{Summary: "b"})
	}
	e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine"})
	r := e.catchup(t)
	if r.NotesMore != 1 {
		t.Fatalf("more = %d, want 1", r.NotesMore)
	}
	if pos := e.notesCursor(t); pos != r.Notes[CatchupNotesLimit-1].ID {
		t.Errorf("cursor = %q, want the last returned note %s: the notes after it were not read", pos, r.Notes[CatchupNotesLimit-1].ID)
	}
}

func TestAnAckTargetNeverGoesBackwardsAndNeverPassesAnUnreadConcerningNote(t *testing.T) {
	note := func(id string) notes.Note { return notes.Note{ID: id} }
	one := CatchupResult{Notes: []notes.Note{note("B")}}
	cases := []struct {
		name           string
		r              CatchupResult
		cursor, newest string
		want           string
	}{
		{"nothing returned moves to the newest note", CatchupResult{}, "A", "C", "C"},
		{"nothing returned and nothing newer", CatchupResult{}, "C", "C", ""},
		{"no notes at all", CatchupResult{}, "", "", ""},
		{"the last returned when none is left moves to the newest", one, "A", "C", "C"},
		{"the newest is the last returned", one, "A", "B", "B"},
		{"a note posted meanwhile is the last returned", one, "A", "A", "B"},
		{"more left stops at the last returned", CatchupResult{Notes: one.Notes, NotesMore: 1}, "A", "C", "B"},
		{"a cursor already at the target moves nothing", one, "B", "B", ""},
	}
	for _, c := range cases {
		if got := ackTarget(c.r, c.cursor, c.newest, false); got != c.want {
			t.Errorf("%s: ackTarget = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestACatchupWithAllStartsAtTheLastDayWithNoCursorAndAtTheCursorOtherwise(t *testing.T) {
	e := newEnv(t)
	e.noteAged(t, 25*time.Hour, "25h")
	exact := e.noteAged(t, NotesWindow, "24h")
	e.noteAged(t, time.Hour, "1h")
	r, err := e.S.Catchup(ctx, me, "k", true)
	if err != nil {
		t.Fatal(err)
	}
	if !sameStrings(summaries(r.Notes), "24h", "1h") || r.NotesMore != 0 {
		t.Fatalf("catch-up all with no cursor = %v (more %d), want the notes of the last 24 hours, the one exactly 24 hours old included", summaries(r.Notes), r.NotesMore)
	}
	if r.Notes[0].ID != exact.ID || r.Ack != r.Notes[1].ID {
		t.Errorf("first %s ack %s, want %s and the last note returned %s", r.Notes[0].ID, r.Ack, exact.ID, r.Notes[1].ID)
	}
	e.advance(time.Second)
	e.note(t, bob, notes.New{Task: "aa-2", Summary: "later"})
	r, err = e.S.Catchup(ctx, me, "k", true)
	if err != nil {
		t.Fatal(err)
	}
	if !sameStrings(summaries(r.Notes), "later") {
		t.Errorf("catch-up all with a cursor = %v, want only the note after it", summaries(r.Notes))
	}
}

func TestAnAckTargetOfAllModeIsOnlyTheLastNoteReturned(t *testing.T) {
	note := func(id string) notes.Note { return notes.Note{ID: id} }
	cases := []struct {
		name           string
		r              CatchupResult
		cursor, newest string
		want           string
	}{
		{"no note returned moves nothing though newer notes exist", CatchupResult{}, "A", "C", ""},
		{"no note returned and no cursor creates none", CatchupResult{}, "", "C", ""},
		{"the last returned, though a newer note exists", CatchupResult{Notes: []notes.Note{note("B")}}, "A", "C", "B"},
		{"the last of several", CatchupResult{Notes: []notes.Note{note("B"), note("C")}, NotesMore: 2}, "A", "F", "C"},
		{"a cursor already at the last returned moves nothing", CatchupResult{Notes: []notes.Note{note("B")}}, "B", "C", ""},
	}
	for _, c := range cases {
		if got := ackTarget(c.r, c.cursor, c.newest, true); got != c.want {
			t.Errorf("%s: ackTarget = %q, want %q", c.name, got, c.want)
		}
	}
}

func (e env) catchupAll(t *testing.T) CatchupResult {
	t.Helper()
	r, err := e.S.Catchup(ctx, me, "k", true)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestACatchupWithAllAndAnAnswerButNoNoteLeavesTheCursorUncreated(t *testing.T) {
	e := newEnv(t)
	// Notes older than the 24-hour start: all mode returns none of them.
	e.noteAged(t, 30*time.Hour, "old one")
	e.noteAged(t, 26*time.Hour, "old two")
	k := e.ask(t, "me", "q")
	e.answer(t, k.Ref)
	n := e.eventCount(t)
	r := e.catchupAll(t)
	if len(r.Notes) != 0 || askRefs(r.Answers) != k.Ref {
		t.Fatalf("catch-up all = %+v, want the answer and no note", r)
	}
	if pos := e.notesCursor(t); pos != "" {
		t.Errorf("cursor = %q, want none created by an answer-only all-mode catch-up", pos)
	}
	if got := e.eventTypes(t, n); got != "catchup" {
		t.Errorf("events = %s, want one catchup", got)
	}
}

func TestACatchupWithAllAndAnAnswerButNoNoteLeavesAnExistingCursorWhereItWas(t *testing.T) {
	e := newEnv(t)
	first := e.note(t, bob, notes.New{Summary: "one"})
	if r := e.catchupAll(t); len(r.Notes) != 1 {
		t.Fatalf("first catch-up all = %+v", r)
	}
	// No note after the cursor: an answer alone must leave the cursor at the first note.
	k := e.ask(t, "me", "q")
	e.answer(t, k.Ref)
	r := e.catchupAll(t)
	if len(r.Notes) != 0 || askRefs(r.Answers) != k.Ref {
		t.Fatalf("catch-up all = %+v, want only the answer", r)
	}
	if pos := e.notesCursor(t); pos != first.ID {
		t.Errorf("cursor = %q, want it still at %s", pos, first.ID)
	}
}

func TestACatchupWithAllMovesTheCursorOnlyToTheLastNoteReturnedNotPastNotesItDidNotReturn(t *testing.T) {
	e := newEnv(t)
	for range CatchupNotesLimit + 3 {
		e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine"})
	}
	r := e.catchupAll(t)
	if len(r.Notes) != CatchupNotesLimit || r.NotesMore != 3 {
		t.Fatalf("catch-up all = %d notes, %d more, want %d and 3", len(r.Notes), r.NotesMore, CatchupNotesLimit)
	}
	if pos := e.notesCursor(t); pos != r.Notes[CatchupNotesLimit-1].ID {
		t.Errorf("cursor = %q, want the last returned %s", pos, r.Notes[CatchupNotesLimit-1].ID)
	}
	// An answer-only all-mode call after that must not jump the cursor to the newest note.
	if rest := e.catchupAll(t); len(rest.Notes) != 3 || rest.NotesMore != 0 {
		t.Fatalf("second catch-up all = %d notes, %d more, want the 3 left", len(rest.Notes), rest.NotesMore)
	}
}

func TestADefaultCatchupWithAnAnswerButNoNoteStillSkipsAheadToTheNewestNote(t *testing.T) {
	e := newEnv(t)
	newest := e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine"})
	k := e.ask(t, "me", "q")
	e.answer(t, k.Ref)
	r := e.catchup(t)
	if len(r.Notes) != 0 || askRefs(r.Answers) != k.Ref {
		t.Fatalf("catch-up = %+v, want only the answer", r)
	}
	if pos := e.notesCursor(t); pos != newest.ID {
		t.Errorf("cursor = %q, want the newest note %s (default mode skips ahead)", pos, newest.ID)
	}
}

// The default mode records an answer-only call's event but moves the cursor
// only to a note beyond it (or, with no cursor, to a note to acknowledge).
func TestADefaultCatchupWithAnAnswerAndNoNoteBeyondTheCursorRecordsTheEventAndLeavesTheCursor(t *testing.T) {
	e := newEnv(t)
	last := e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine"})
	k0 := e.ask(t, "me", "q0")
	e.answer(t, k0.Ref)
	if r := e.catchup(t); askRefs(r.Answers) != k0.Ref || e.notesCursor(t) != last.ID {
		t.Fatalf("setup catch-up = %+v, cursor %q, want the answer and cursor %s", r, e.notesCursor(t), last.ID)
	}
	k := e.ask(t, "me", "q")
	e.answer(t, k.Ref)
	events, cursorRows := e.eventCount(t), e.tableRows(t, "cursors")
	r := e.catchup(t)
	if len(r.Notes) != 0 || askRefs(r.Answers) != k.Ref {
		t.Fatalf("catch-up = %+v, want only the answer", r)
	}
	if got := e.eventTypes(t, events); got != "catchup" {
		t.Errorf("events = %s, want one catchup", got)
	}
	if pos := e.notesCursor(t); pos != last.ID {
		t.Errorf("cursor = %q, want it still at %s: no note lay beyond it", pos, last.ID)
	}
	if got := e.tableRows(t, "cursors"); got != cursorRows {
		t.Errorf("cursor rows = %d, were %d", got, cursorRows)
	}
}

func TestADefaultCatchupWithAnAnswerAndNoNoteAtAllRecordsTheEventAndCreatesNoCursor(t *testing.T) {
	e := newEnv(t)
	k := e.ask(t, "me", "q")
	e.answer(t, k.Ref)
	events := e.eventCount(t)
	r := e.catchup(t)
	if len(r.Notes) != 0 || askRefs(r.Answers) != k.Ref {
		t.Fatalf("catch-up = %+v, want only the answer", r)
	}
	if got := e.eventTypes(t, events); got != "catchup" {
		t.Errorf("events = %s, want one catchup", got)
	}
	if pos := e.notesCursor(t); pos != "" {
		t.Errorf("cursor = %q, want none: there was no note to acknowledge", pos)
	}
}

func TestADefaultCatchupWithAnAnswerAndAnOldNoteToAcknowledgeCreatesTheCursor(t *testing.T) {
	e := newEnv(t)
	old := e.noteAged(t, 30*time.Hour, "older than the window")
	k := e.ask(t, "me", "q")
	e.answer(t, k.Ref)
	events := e.eventCount(t)
	r := e.catchup(t)
	if len(r.Notes) != 0 || askRefs(r.Answers) != k.Ref {
		t.Fatalf("catch-up = %+v, want only the answer", r)
	}
	if pos := e.notesCursor(t); pos != old.ID {
		t.Errorf("cursor = %q, want %s: the unset cursor moves to the newest note", pos, old.ID)
	}
	if got := e.eventTypes(t, events); got != "catchup" {
		t.Errorf("events = %s, want one catchup: the call that moves the cursor records its event too", got)
	}
}

// lastEventSummary is the summary of the newest event.
func (e env) lastEventSummary(t *testing.T) string {
	t.Helper()
	var s string
	if err := e.S.Leases.Store.Reader().QueryRowContext(ctx, `SELECT summary FROM events ORDER BY n DESC LIMIT 1`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// A default answer-only call that creates the cursor (unset, a non-concerning
// note of the window to acknowledge) records exactly one catchup event for the
// move, counting the answers and no note, and adds exactly one cursor row.
func TestADefaultAnswerOnlyCatchupThatCreatesTheCursorRecordsOneEventWithTheMove(t *testing.T) {
	e := newEnv(t)
	e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine 0"})
	newest := e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine 1"})
	k1, k2 := e.ask(t, "me", "q1"), e.ask(t, "me", "q2")
	e.answer(t, k1.Ref)
	e.answer(t, k2.Ref)
	events, cursorRows := e.eventCount(t), e.tableRows(t, "cursors")
	r := e.catchup(t)
	if len(r.Notes) != 0 || r.NotesMore != 0 || len(r.Answers) != 2 {
		t.Fatalf("catch-up = %+v, want only the two answers", r)
	}
	if got := e.eventTypes(t, events); got != "catchup" {
		t.Errorf("events = %s, want exactly one catchup", got)
	}
	if got := e.lastEventSummary(t); got != "catch-up: 0 notes, 2 answers" {
		t.Errorf("event summary = %q", got)
	}
	if pos := e.notesCursor(t); pos != newest.ID {
		t.Errorf("cursor = %q, want the newest note %s", pos, newest.ID)
	}
	if got := e.tableRows(t, "cursors"); got != cursorRows+1 {
		t.Errorf("cursor rows = %d, want %d: the move creates the one row", got, cursorRows+1)
	}
}

// An all-mode answer-only call over a set cursor records exactly one catchup
// event and never moves the cursor; a default call after it, with nothing new,
// returns nothing and writes nothing.
func TestAnAllAnswerOnlyCatchupOverASetCursorRecordsOneEventAndMovesNothing(t *testing.T) {
	e := newEnv(t)
	first := e.note(t, bob, notes.New{Summary: "one"})
	if r := e.catchupAll(t); len(r.Notes) != 1 || e.notesCursor(t) != first.ID {
		t.Fatalf("setup catch-up all = %+v, cursor %q", r, e.notesCursor(t))
	}
	k := e.ask(t, "me", "q")
	e.answer(t, k.Ref)
	events, cursorRows := e.eventCount(t), e.tableRows(t, "cursors")
	r := e.catchupAll(t)
	if len(r.Notes) != 0 || askRefs(r.Answers) != k.Ref {
		t.Fatalf("catch-up all = %+v, want only the answer", r)
	}
	if got := e.eventTypes(t, events); got != "catchup" {
		t.Errorf("events = %s, want exactly one catchup", got)
	}
	if got := e.lastEventSummary(t); got != "catch-up: 0 notes, 1 answers" {
		t.Errorf("event summary = %q", got)
	}
	if pos := e.notesCursor(t); pos != first.ID {
		t.Errorf("cursor = %q, want it still at %s", pos, first.ID)
	}
	if got := e.tableRows(t, "cursors"); got != cursorRows {
		t.Errorf("cursor rows = %d, were %d", got, cursorRows)
	}
	events = e.eventCount(t)
	if again := e.catchup(t); len(again.Notes) != 0 || len(again.Answers) != 0 {
		t.Fatalf("default after = %+v, want nothing", again)
	}
	if got := e.eventCount(t); got != events {
		t.Errorf("events = %d, were %d: a call that returns nothing writes nothing", got, events)
	}
}

// With a cursor set and several non-concerning notes beyond it, a default
// answer-only call passes all of them, so an all call after it has none left.
func TestADefaultAnswerOnlyCatchupPassesEveryNonConcerningNoteBeyondASetCursor(t *testing.T) {
	e := newEnv(t)
	first := e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine 0"})
	k0 := e.ask(t, "me", "q0")
	e.answer(t, k0.Ref)
	if r := e.catchup(t); askRefs(r.Answers) != k0.Ref || e.notesCursor(t) != first.ID {
		t.Fatalf("setup catch-up = %+v, cursor %q, want the answer and cursor %s", r, e.notesCursor(t), first.ID)
	}
	var newest notes.Note
	for i := range 3 {
		newest = e.note(t, bob, notes.New{Task: "aa-2", Summary: fmt.Sprintf("not mine %d", i+1)})
	}
	k := e.ask(t, "me", "q")
	e.answer(t, k.Ref)
	events, cursorRows := e.eventCount(t), e.tableRows(t, "cursors")
	r := e.catchup(t)
	if len(r.Notes) != 0 || r.NotesMore != 0 || askRefs(r.Answers) != k.Ref {
		t.Fatalf("catch-up = %+v, want only the answer", r)
	}
	if got := e.eventTypes(t, events); got != "catchup" {
		t.Errorf("events = %s, want one catchup", got)
	}
	if pos := e.notesCursor(t); pos != newest.ID {
		t.Errorf("cursor = %q, want the newest note %s beyond the old cursor", pos, newest.ID)
	}
	if got := e.tableRows(t, "cursors"); got != cursorRows {
		t.Errorf("cursor rows = %d, were %d: the existing row moves, none is added", got, cursorRows)
	}
	if rest := e.catchupAll(t); len(rest.Notes) != 0 {
		t.Errorf("all after = %d notes, want none: the answer-only call passed them", len(rest.Notes))
	}
}

// An answer-only call that left the cursor unset (no note on the board) leaves
// nothing behind it: a second call with nothing new writes nothing at all.
func TestADefaultAnswerOnlyCatchupOnAnEmptyBoardThenASecondCallWritesNothing(t *testing.T) {
	e := newEnv(t)
	k := e.ask(t, "me", "q")
	e.answer(t, k.Ref)
	cursorRows := e.tableRows(t, "cursors")
	if r := e.catchup(t); len(r.Notes) != 0 || askRefs(r.Answers) != k.Ref {
		t.Fatalf("first catch-up = %+v, want only the answer", r)
	}
	events := e.eventCount(t)
	r := e.catchup(t)
	if len(r.Notes) != 0 || r.NotesMore != 0 || len(r.Answers) != 0 {
		t.Fatalf("second catch-up = %+v, want nothing", r)
	}
	if got := e.eventCount(t); got != events {
		t.Errorf("events = %d, were %d: a call that returns nothing writes nothing", got, events)
	}
	if pos := e.notesCursor(t); pos != "" {
		t.Errorf("cursor = %q, want none", pos)
	}
	if got := e.tableRows(t, "cursors"); got != cursorRows {
		t.Errorf("cursor rows = %d, were %d", got, cursorRows)
	}
}

// A capped page is not exhausted: the next call continues from the returned
// cursor in its own mode, so a default call after a default page is not empty,
// and an all call after a capped default page also sees the notes the default
// mode does not return.
func TestACappedDefaultPageHasANonEmptyContinuationInTheNextRequestsOwnMode(t *testing.T) {
	e := newEnv(t)
	for range CatchupNotesLimit + 2 {
		e.note(t, bob, notes.New{Summary: "b"})
	}
	e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine"})
	first := e.catchup(t)
	if len(first.Notes) != CatchupNotesLimit || first.NotesMore != 2 {
		t.Fatalf("first = %d notes, %d more, want %d and 2", len(first.Notes), first.NotesMore, CatchupNotesLimit)
	}
	second := e.catchupAll(t)
	if got := summaries(second.Notes); !sameStrings(got, "b", "b", "not mine") || second.NotesMore != 0 {
		t.Fatalf("all after a capped default page = %v, %d more, want the 3 notes left", got, second.NotesMore)
	}
	if third := e.catchup(t); len(third.Notes) != 0 {
		t.Errorf("default after the exhausted all page = %v, want none", summaries(third.Notes))
	}
}

func TestADefaultCallAfterACappedAllPageContinuesOnlyTheConcerningNotes(t *testing.T) {
	e := newEnv(t)
	for range CatchupNotesLimit {
		e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine"})
	}
	e.note(t, bob, notes.New{Task: "aa-2", Summary: "not mine either"})
	e.note(t, bob, notes.New{Summary: "broadcast"})
	first := e.catchupAll(t)
	if len(first.Notes) != CatchupNotesLimit || first.NotesMore != 2 {
		t.Fatalf("all = %d notes, %d more, want %d and 2", len(first.Notes), first.NotesMore, CatchupNotesLimit)
	}
	second := e.catchup(t)
	if got := summaries(second.Notes); !sameStrings(got, "broadcast") || second.NotesMore != 0 {
		t.Errorf("default after a capped all page = %v, %d more, want only the broadcast", got, second.NotesMore)
	}
}
