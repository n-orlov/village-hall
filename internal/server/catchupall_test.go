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
	for i := range got {
		if got[i] != want[i] {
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
