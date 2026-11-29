package server

import (
	"fmt"
	"net/http"
	"testing"
)

// sixNoteServer is the board of the R2 criterion: claude@host holds a live
// lease on aa-1 with resource db:x and bob@host holds aa-3. It posts, in order,
// a broadcast, a note on aa-1, a note bound to db:x (on aa-2), a note mentioning
// claude@host, a note on aa-3 and a note on initiative aa with no task. The first
// four concern claude@host.
func sixNoteServer(t *testing.T) *keyServer {
	t.Helper()
	s := newKeyServer(t)
	s.send(http.MethodPost, "/api/v1/initiatives", `{"slug":"aa","title":"t"}`, "nik@phone")
	for i := 0; i < 3; i++ {
		s.send(http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"t"}`, "nik@phone")
	}
	if rec := s.send(http.MethodPost, "/api/v1/leases", `{"task":"aa-1","intent":"work","resources":["db:x"]}`, "claude@host"); rec.Code != http.StatusCreated {
		t.Fatalf("lease: %d %s", rec.Code, rec.Body)
	}
	if rec := s.send(http.MethodPost, "/api/v1/leases", `{"task":"aa-3","intent":"theirs"}`, "bob@host"); rec.Code != http.StatusCreated {
		t.Fatalf("lease: %d %s", rec.Code, rec.Body)
	}
	for _, body := range []string{
		`{"summary":"broadcast"}`,
		`{"summary":"on my task","task":"aa-1"}`,
		`{"summary":"my resource","task":"aa-2","resource":"db:x"}`,
		`{"summary":"mention","task":"aa-2","mentions":["claude@host"]}`,
		`{"summary":"their task","task":"aa-3"}`,
		`{"summary":"initiative only","initiative":"aa"}`,
	} {
		if rec := s.send(http.MethodPost, "/api/v1/notes", body, "nik@phone"); rec.Code != http.StatusCreated {
			t.Fatalf("note %s: %d %s", body, rec.Code, rec.Body)
		}
	}
	return s
}

func noteSummaries(t *testing.T, doc map[string]any) []string {
	t.Helper()
	var out []string
	for _, k := range doc["notes"].([]any) {
		out = append(out, k.(map[string]any)["summary"].(string))
	}
	return out
}

func sameSummaries(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i, w := range want {
		if got[i] != w {
			return false
		}
	}
	return true
}

func TestACatchupWithoutAllReturnsTheNotesThatConcernTheCaller(t *testing.T) {
	t.Parallel()
	for _, body := range []string{"", `{}`, `{"all":false}`} {
		s := sixNoteServer(t)
		rec := s.send(http.MethodPost, "/api/v1/catchup", body, "claude@host")
		doc := decode(t, rec)
		if got := noteSummaries(t, doc); rec.Code != http.StatusOK || !sameSummaries(got, "broadcast", "on my task", "my resource", "mention") || doc["notes_more"] != float64(0) {
			t.Errorf("catchup with body %q = %d %s, want the four notes that concern the caller", body, rec.Code, rec.Body)
		}
		again := decode(t, s.send(http.MethodPost, "/api/v1/catchup", body, "claude@host"))
		if len(again["notes"].([]any)) != 0 {
			t.Errorf("second catchup with body %q = %v, want no note", body, again)
		}
	}
}

func TestACatchupWithAllReturnsEveryNoteOldestFirstOnce(t *testing.T) {
	t.Parallel()
	s := sixNoteServer(t)
	rec := s.send(http.MethodPost, "/api/v1/catchup", `{"all":true}`, "claude@host")
	doc := decode(t, rec)
	want := []string{"broadcast", "on my task", "my resource", "mention", "their task", "initiative only"}
	if got := noteSummaries(t, doc); rec.Code != http.StatusOK || !sameSummaries(got, want...) || doc["notes_more"] != float64(0) {
		t.Fatalf("catchup all = %d %s, want all six notes oldest first", rec.Code, rec.Body)
	}
	again := decode(t, s.send(http.MethodPost, "/api/v1/catchup", `{"all":true}`, "claude@host"))
	if len(again["notes"].([]any)) != 0 || again["notes_more"] != float64(0) {
		t.Errorf("second catchup all = %v, want no note", again)
	}
	plain := decode(t, s.send(http.MethodPost, "/api/v1/catchup", "", "claude@host"))
	if len(plain["notes"].([]any)) != 0 {
		t.Errorf("default catchup after an all one = %v, want no note: the cursor is past all six", plain)
	}
}

func TestACatchupWithAllOverTheLimitMovesTheCursorToTheLastNoteReturned(t *testing.T) {
	t.Parallel()
	s := newKeyServer(t)
	s.send(http.MethodPost, "/api/v1/initiatives", `{"slug":"aa","title":"t"}`, "nik@phone")
	s.send(http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"t"}`, "nik@phone")
	// None of the notes concerns claude@host: a default catch-up returns none of them.
	for i := 1; i <= 105; i++ {
		s.send(http.MethodPost, "/api/v1/notes", fmt.Sprintf(`{"summary":"n%d","task":"aa-1"}`, i), "nik@phone")
	}
	doc := decode(t, s.send(http.MethodPost, "/api/v1/catchup", `{"all":true}`, "claude@host"))
	ns := noteSummaries(t, doc)
	if len(ns) != 100 || ns[0] != "n1" || ns[99] != "n100" || doc["notes_more"] != float64(5) {
		t.Fatalf("first catchup all = %d notes (%v..), more %v, want n1..n100 and 5 more", len(ns), ns[:1], doc["notes_more"])
	}
	doc = decode(t, s.send(http.MethodPost, "/api/v1/catchup", `{"all":true}`, "claude@host"))
	if ns = noteSummaries(t, doc); !sameSummaries(ns, "n101", "n102", "n103", "n104", "n105") || doc["notes_more"] != float64(0) {
		t.Errorf("second catchup all = %v (%v more), want n101..n105 and none more", ns, doc["notes_more"])
	}
}

func TestACatchupAnswersTheSameWithAndWithoutAll(t *testing.T) {
	t.Parallel()
	var answers [2]any
	for i, body := range []string{`{}`, `{"all":true}`} {
		s := newKeyServer(t)
		s.send(http.MethodPost, "/api/v1/asks", `{"question":"which?","mode":"poll"}`, "claude@host")
		s.send(http.MethodPost, "/api/v1/asks/A1/answer", `{"answer":"this one"}`, "nik@phone")
		doc := decode(t, s.send(http.MethodPost, "/api/v1/catchup", body, "claude@host"))
		as := doc["answers"].([]any)
		if len(as) != 1 || as[0].(map[string]any)["answer"] != "this one" {
			t.Fatalf("catchup %s answers = %v, want the one answer", body, as)
		}
		a := as[0].(map[string]any)
		answers[i] = fmt.Sprint(a["ref"], a["question"], a["answer"], a["status"])
	}
	if answers[0] != answers[1] {
		t.Errorf("answers differ with all: %v vs %v", answers[0], answers[1])
	}
}

// capServer posts 105 notes on aa-1, a task claude@host does not hold, each a
// summary "n<i>"; the notes whose index is in concern also mention claude@host.
func capServer(t *testing.T, concern ...int) *keyServer {
	t.Helper()
	s := newKeyServer(t)
	s.send(http.MethodPost, "/api/v1/initiatives", `{"slug":"aa","title":"t"}`, "nik@phone")
	s.send(http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"t"}`, "nik@phone")
	mentions := map[int]bool{}
	for _, i := range concern {
		mentions[i] = true
	}
	for i := 1; i <= 105; i++ {
		body := fmt.Sprintf(`{"summary":"n%d","task":"aa-1"}`, i)
		if mentions[i] {
			body = fmt.Sprintf(`{"summary":"n%d","task":"aa-1","mentions":["claude@host"]}`, i)
		}
		if rec := s.send(http.MethodPost, "/api/v1/notes", body, "nik@phone"); rec.Code != http.StatusCreated {
			t.Fatalf("note %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	return s
}

// An unfiltered continuation of a capped all page needs all again: a default call
// returns only the notes that concern the caller, and passes the rest.
func TestADefaultCatchupAfterACappedAllPageContinuesOnlyTheNotesThatConcernTheCaller(t *testing.T) {
	t.Parallel()
	s := capServer(t, 50, 103)
	first := decode(t, s.send(http.MethodPost, "/api/v1/catchup", `{"all":true}`, "claude@host"))
	if ns := noteSummaries(t, first); len(ns) != 100 || ns[99] != "n100" || first["notes_more"] != float64(5) {
		t.Fatalf("all page = %d notes, more %v, want n1..n100 and 5 more", len(ns), first["notes_more"])
	}
	second := decode(t, s.send(http.MethodPost, "/api/v1/catchup", `{}`, "claude@host"))
	if ns := noteSummaries(t, second); !sameSummaries(ns, "n103") || second["notes_more"] != float64(0) {
		t.Errorf("default call after the capped all page = %v (%v more), want only n103", ns, second["notes_more"])
	}
	third := decode(t, s.send(http.MethodPost, "/api/v1/catchup", `{"all":true}`, "claude@host"))
	if ns := noteSummaries(t, third); len(ns) != 0 {
		t.Errorf("all call after the default one = %v, want none: it passed n101..n105", ns)
	}
}

// Each call applies the mode it asks for: a default page that is capped is
// continued unfiltered by an all call, which reads the notes that do not concern
// the caller too.
func TestAnAllCatchupAfterACappedDefaultPageReadsEveryNoteAfterTheCursor(t *testing.T) {
	t.Parallel()
	all := make([]int, 0, 102)
	for i := 1; i <= 102; i++ {
		all = append(all, i)
	}
	s := capServer(t, all...)
	first := decode(t, s.send(http.MethodPost, "/api/v1/catchup", `{"all":false}`, "claude@host"))
	if ns := noteSummaries(t, first); len(ns) != 100 || ns[99] != "n100" || first["notes_more"] != float64(2) {
		t.Fatalf("default page = %d notes, more %v, want n1..n100 and 2 more", len(ns), first["notes_more"])
	}
	second := decode(t, s.send(http.MethodPost, "/api/v1/catchup", `{"all":true}`, "claude@host"))
	if ns := noteSummaries(t, second); !sameSummaries(ns, "n101", "n102", "n103", "n104", "n105") || second["notes_more"] != float64(0) {
		t.Errorf("all call after the capped default page = %v (%v more), want n101..n105", ns, second["notes_more"])
	}
}

// A capped all page is not exhausted: a second call straight after it returns the
// next notes, and only an uncapped page is followed by an empty call.
func TestACappedAllPageIsFollowedByTheNextNotesNotByNothing(t *testing.T) {
	t.Parallel()
	s := capServer(t)
	for _, want := range []struct {
		first string
		count int
		more  float64
	}{{"n1", 100, 5}, {"n101", 5, 0}, {"", 0, 0}} {
		doc := decode(t, s.send(http.MethodPost, "/api/v1/catchup", `{"all":true}`, "claude@host"))
		ns := noteSummaries(t, doc)
		if len(ns) != want.count || doc["notes_more"] != want.more || (want.count > 0 && ns[0] != want.first) {
			t.Fatalf("all page = %d notes from %v, more %v, want %d from %q, more %v", len(ns), ns[:min(1, len(ns))], doc["notes_more"], want.count, want.first, want.more)
		}
	}
}

// A default call that returns nothing writes nothing, so it moves no cursor: the
// notes that do not concern the caller stay after the cursor and a following all
// call returns them. "A second call straight after returns nothing" holds only
// for a call of the same mode, or after a call that moved the cursor.
func TestAnEmptyDefaultCatchupLeavesTheOtherNotesForAnAllCall(t *testing.T) {
	t.Parallel()
	for _, cursor := range []bool{true, false} {
		s := newKeyServer(t)
		s.send(http.MethodPost, "/api/v1/initiatives", `{"slug":"aa","title":"t"}`, "nik@phone")
		s.send(http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"t"}`, "nik@phone")
		if cursor {
			s.send(http.MethodPost, "/api/v1/notes", `{"summary":"broadcast"}`, "nik@phone")
			if doc := decode(t, s.send(http.MethodPost, "/api/v1/catchup", "", "claude@host")); !sameSummaries(noteSummaries(t, doc), "broadcast") {
				t.Fatalf("first catchup = %v, want the broadcast", doc)
			}
		}
		s.send(http.MethodPost, "/api/v1/notes", `{"summary":"unleased","task":"aa-1"}`, "nik@phone")
		plain := decode(t, s.send(http.MethodPost, "/api/v1/catchup", `{"all":false}`, "claude@host"))
		if len(noteSummaries(t, plain)) != 0 || plain["notes_more"] != float64(0) {
			t.Fatalf("cursor %v: default catchup = %v, want no note and none more", cursor, plain)
		}
		all := decode(t, s.send(http.MethodPost, "/api/v1/catchup", `{"all":true}`, "claude@host"))
		if got := noteSummaries(t, all); !sameSummaries(got, "unleased") || all["notes_more"] != float64(0) {
			t.Errorf("cursor %v: all catchup straight after the empty default one = %v, want the unleased note", cursor, got)
		}
	}
}

// A default call that writes (a note or an answer returned) with notes_more 0
// moves the cursor to the newest note, past the notes that do not concern the
// caller, so an all call straight after returns nothing.
func TestADefaultCatchupThatWritesPassesTheOtherNotesForAnAllCall(t *testing.T) {
	t.Parallel()
	t.Run("notes", func(t *testing.T) {
		t.Parallel()
		s := sixNoteServer(t)
		if doc := decode(t, s.send(http.MethodPost, "/api/v1/catchup", "", "claude@host")); len(noteSummaries(t, doc)) != 4 {
			t.Fatalf("default catchup = %v, want the four concerning notes", doc)
		}
		all := decode(t, s.send(http.MethodPost, "/api/v1/catchup", `{"all":true}`, "claude@host"))
		if got := noteSummaries(t, all); len(got) != 0 || all["notes_more"] != float64(0) {
			t.Errorf("all catchup after an uncapped default one = %v, want none: the cursor passed both other notes", got)
		}
	})
	t.Run("answer only", func(t *testing.T) {
		t.Parallel()
		s := newKeyServer(t)
		s.send(http.MethodPost, "/api/v1/initiatives", `{"slug":"aa","title":"t"}`, "nik@phone")
		s.send(http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"t"}`, "nik@phone")
		s.send(http.MethodPost, "/api/v1/asks", `{"question":"which?","mode":"poll"}`, "claude@host")
		s.send(http.MethodPost, "/api/v1/asks/A1/answer", `{"answer":"this one"}`, "nik@phone")
		s.send(http.MethodPost, "/api/v1/notes", `{"summary":"unleased","task":"aa-1"}`, "nik@phone")
		doc := decode(t, s.send(http.MethodPost, "/api/v1/catchup", "", "claude@host"))
		if len(noteSummaries(t, doc)) != 0 || len(doc["answers"].([]any)) != 1 {
			t.Fatalf("default catchup = %v, want the answer and no note", doc)
		}
		all := decode(t, s.send(http.MethodPost, "/api/v1/catchup", `{"all":true}`, "claude@host"))
		if got := noteSummaries(t, all); len(got) != 0 {
			t.Errorf("all catchup after an answer-only default one = %v, want none: the answer moved the cursor past it", got)
		}
	})
}
