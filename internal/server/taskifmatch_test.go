package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPatchTaskHonoursIfMatchAndEveryTaskDocumentSendsItsETag(t *testing.T) {
	t.Parallel()
	s := newKeyServer(t)
	s.create("aa", "")
	s.task(`{"initiative":"aa","title":"one"}`)
	read := s.send(http.MethodGet, "/api/v1/tasks/aa-1", "", "claude@host")
	tag := read.Header().Get("ETag")
	if want := `"` + decode(t, read)["updated_at"].(string) + `"`; tag != want || tag == `""` {
		t.Fatalf("ETag %q, want the quoted updated_at %s", tag, want)
	}
	events := len(s.events())
	stale := s.sendWith(http.MethodPatch, "/api/v1/tasks/aa-1", `{"title":"two"}`, "codex@host", map[string]string{"If-Match": `"2000-01-01T00:00:00Z"`})
	problem := decode(t, stale)
	if stale.Code != http.StatusConflict || problem["detail"] != "task aa-1 changed since you read it" || problem["next"] == "" || len(s.events()) != events {
		t.Fatalf("stale If-Match = %d %v, events %d (was %d)", stale.Code, problem, len(s.events()), events)
	}
	for _, header := range []string{tag, "*"} {
		rec := s.sendWith(http.MethodPatch, "/api/v1/tasks/aa-1", `{"title":"edit `+strings.Trim(header, `"`)+`"}`, "codex@host", map[string]string{"If-Match": header})
		doc := decode(t, rec)
		if rec.Code != http.StatusOK || rec.Header().Get("ETag") != `"`+doc["updated_at"].(string)+`"` {
			t.Errorf("If-Match %s = %d %v, ETag %q", header, rec.Code, doc, rec.Header().Get("ETag"))
		}
	}
}

// sendIfMatchLines is a PATCH of aa-1 carrying one If-Match field line per
// entry of lines.
func (s *keyServer) sendIfMatchLines(body string, lines ...string) *httptest.ResponseRecorder {
	s.t.Helper()
	r := httptest.NewRequest(http.MethodPatch, "/api/v1/tasks/aa-1", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+s.token)
	r.Header.Set(ActorHeader, "codex@host")
	r.Header.Set("Content-Type", "application/json")
	for _, line := range lines {
		r.Header.Add("If-Match", line)
	}
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, r)
	return rec
}

func TestIfMatchSentAsSeveralFieldLinesIsTheSameListAsOneLine(t *testing.T) {
	t.Parallel()
	s := newKeyServer(t)
	s.create("aa", "")
	s.task(`{"initiative":"aa","title":"one"}`)
	read := s.send(http.MethodGet, "/api/v1/tasks/aa-1", "", "claude@host")
	tag := read.Header().Get("ETag")
	stale := `"2000-01-01T00:00:00Z"`
	events := len(s.events())
	for _, lines := range [][]string{
		{stale, tag},
		{tag, stale},
		{tag, tag},
		{tag, "*"},
		{"*", "*"},
		{tag, ""},
		{strings.Trim(tag, `"`), tag},
	} {
		joined := s.sendIfMatchLines(`{"title":"two"}`, strings.Join(lines, ", "))
		split := s.sendIfMatchLines(`{"title":"two"}`, lines...)
		one, many := decode(t, joined), decode(t, split)
		if split.Code != http.StatusConflict || many["detail"] != "task aa-1 changed since you read it" ||
			many["next"] != "Read the task again with GET /api/v1/tasks/aa-1, then send the edit with the new ETag as If-Match." {
			t.Errorf("If-Match lines %q = %d %v, want 409 with read-again guidance", lines, split.Code, many)
		}
		if joined.Code != split.Code || one["detail"] != many["detail"] || one["next"] != many["next"] {
			t.Errorf("If-Match lines %q = %d %v, but the same list on one line = %d %v", lines, split.Code, many, joined.Code, one)
		}
		after := s.send(http.MethodGet, "/api/v1/tasks/aa-1", "", "claude@host")
		if decode(t, after)["title"] != "one" || after.Header().Get("ETag") != tag || len(s.events()) != events {
			t.Fatalf("If-Match lines %q wrote: title %v, ETag %q (was %q), events %d (was %d)",
				lines, decode(t, after)["title"], after.Header().Get("ETag"), tag, len(s.events()), events)
		}
	}
	if rec := s.sendIfMatchLines(`{"title":"two"}`, tag); rec.Code != http.StatusOK {
		t.Fatalf("one current If-Match line = %d %v, want 200", rec.Code, decode(t, rec))
	}
}

func TestFoldIfMatchJoinsOnlySeveralLinesAndLeavesTheCallersRequestAlone(t *testing.T) {
	t.Parallel()
	var seen []string
	h := foldIfMatch(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = r.Header.Values("If-Match")
	}))
	for _, c := range []struct {
		lines []string
		want  []string
	}{
		{nil, nil},
		{[]string{`"a"`}, []string{`"a"`}},
		{[]string{`"a", "b"`}, []string{`"a", "b"`}},
		{[]string{`"a"`, `"b"`}, []string{`"a", "b"`}},
		{[]string{`"a"`, "*", `"c"`}, []string{`"a", *, "c"`}},
	} {
		r := httptest.NewRequest(http.MethodPatch, "/api/v1/tasks/aa-1", nil)
		for _, line := range c.lines {
			r.Header.Add("If-Match", line)
		}
		seen = nil
		h.ServeHTTP(httptest.NewRecorder(), r)
		if strings.Join(seen, "|") != strings.Join(c.want, "|") || len(seen) != len(c.want) {
			t.Errorf("lines %q reached the handler as %q, want %q", c.lines, seen, c.want)
		}
		if got := r.Header.Values("If-Match"); len(got) != len(c.lines) {
			t.Errorf("lines %q: the caller's request now carries %q", c.lines, got)
		}
	}
}
