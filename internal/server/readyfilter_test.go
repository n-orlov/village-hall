package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// A ready filter is one more condition in the statement that reads the page, so a ready list costs at most one
// reader statement more than the same list without it, and a ready count at most one more than the plain count. The
// board is the one of the statement-count pins: two initiatives, a live lease, a done task each.
func TestAReadyFilterCostsAtMostOneReaderStatementMore(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, plain, ready string }{
		{"list", "/api/v1/tasks", "/api/v1/tasks?ready=true"},
		{"list of not ready", "/api/v1/tasks", "/api/v1/tasks?ready=false"},
		{"list of an initiative", "/api/v1/tasks?initiative=aa", "/api/v1/tasks?initiative=aa&ready=true"},
		{"count", "/api/v1/tasks/count", "/api/v1/tasks/count?ready=true"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, rec := recordedBoard(t)
			plain, plainWrites := readStatements(t, s, rec, c.plain)
			ready, readyWrites := readStatements(t, s, rec, c.ready)
			if ready > plain+1 {
				t.Errorf("GET %s = %d reader statements, want at most %d (GET %s costs %d)", c.ready, ready, plain+1, c.plain, plain)
			}
			if plainWrites != 0 || readyWrites != 0 {
				t.Errorf("the reads wrote %d and %d statements, want 0 and 0", plainWrites, readyWrites)
			}
			if n := dueLookups(rec); n > 1 {
				t.Errorf("GET %s looked for a due lease %d times, want at most once", c.ready, n)
			}
		})
	}
}

// ready takes only the text true or false on both routes. The generated binder would read 1, 0, t, f, TRUE and True
// as a boolean (strconv.ParseBool), so each of them, letter case and the empty text included, is a 400 problem
// document with a next, and true and false are 200.
func TestReadyTakesOnlyTrueOrFalse(t *testing.T) {
	t.Parallel()
	s := newKeyServer(t)
	for _, route := range []string{"/api/v1/tasks", "/api/v1/tasks/count"} {
		for _, v := range []string{"1", "0", "t", "f", "T", "F", "TRUE", "FALSE", "True", "False", "", "maybe", "1x", " true"} {
			rec := s.send(http.MethodGet, route+"?ready="+url.QueryEscape(v), "", "claude@host")
			var doc map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &doc)
			if next, _ := doc["next"].(string); rec.Code != http.StatusBadRequest || next == "" {
				t.Errorf("GET %s?ready=%q = %d %s, want 400 with a next", route, v, rec.Code, rec.Body)
			}
		}
		for _, v := range []string{"true", "false"} {
			if rec := s.send(http.MethodGet, route+"?ready="+v, "", "claude@host"); rec.Code != http.StatusOK {
				t.Errorf("GET %s?ready=%s = %d %s, want 200", route, v, rec.Code, rec.Body)
			}
		}
		if rec := s.send(http.MethodGet, route+"?ready=true&ready=1", "", "claude@host"); rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s?ready=true&ready=1 = %d %s, want 400", route, rec.Code, rec.Body)
		}
	}
}

// exactFlag leaves alone a parameter that is not an exact flag, and a left-out ready.
func TestExactFlagLeavesOtherParametersAlone(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/tasks?active=1&blocked=TRUE", nil)
	for _, name := range []string{"active", "blocked", "ready"} {
		if err := exactFlag(r, name); err != nil {
			t.Errorf("exactFlag(%s) = %v, want nil", name, err)
		}
	}
	if err := exactFlag(httptest.NewRequest(http.MethodGet, "/?ready=TRUE", nil), "ready"); err == nil {
		t.Error("exactFlag(ready=TRUE) = nil, want an error")
	}
}
