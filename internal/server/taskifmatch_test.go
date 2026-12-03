package server

import (
	"net/http"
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
