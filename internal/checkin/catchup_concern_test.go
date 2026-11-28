package checkin

import (
	"fmt"
	"testing"
	"time"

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
