package server

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/n-orlov/village-hall/internal/tasks"
)

func TestMoveTaskAnswers503WithoutAStore(t *testing.T) {
	t.Parallel()
	top := true
	got, _ := taskOps{}.MoveTask(context.Background(), MoveTaskRequestObject{Body: &TaskMove{Top: &top}})
	if p, ok := got.(problemResponse); !ok || p.status != http.StatusServiceUnavailable {
		t.Errorf("move without a store = %#v, want a 503 problem", got)
	}
}

func TestMoveOfReadsExactlyOnePosition(t *testing.T) {
	t.Parallel()
	yes, no, ref, other := true, false, "aa-3", "aa-1"
	valid := []struct {
		name string
		body *TaskMove
		want tasks.Move
	}{
		{"top", &TaskMove{Top: &yes}, tasks.Move{Position: tasks.PositionTop}},
		{"bottom", &TaskMove{Bottom: &yes}, tasks.Move{Position: tasks.PositionBottom}},
		{"before", &TaskMove{Before: &ref}, tasks.Move{Position: tasks.PositionBefore, Anchor: "aa-3"}},
		{"after", &TaskMove{After: &ref}, tasks.Move{Position: tasks.PositionAfter, Anchor: "aa-3"}},
	}
	for _, c := range valid {
		got, refusal := moveOf(c.body)
		if refusal != nil || got != c.want {
			t.Errorf("%s: moveOf = %+v, %v; want %+v", c.name, got, refusal, c.want)
		}
	}
	invalid := map[string]*TaskMove{
		"no body":                          nil,
		"empty body":                       {},
		"a false flag alone":               {Top: &no},
		"a false bottom alone":             {Bottom: &no},
		"a false top beside after":         {Top: &no, After: &ref},
		"a false bottom beside before":     {Bottom: &no, Before: &ref},
		"two false flags":                  {Top: &no, Bottom: &no},
		"true top, false bottom":           {Top: &yes, Bottom: &no},
		"after and a false top and bottom": {After: &ref, Top: &no, Bottom: &no},
		"top and bottom":                   {Top: &yes, Bottom: &yes},
		"top and before":                   {Top: &yes, Before: &ref},
		"before and after":                 {Before: &ref, After: &other},
		"an empty before alone":            {Before: new(string)},
		"an empty after alone":             {After: new(string)},
	}
	for name, body := range invalid {
		_, refusal := moveOf(body)
		if refusal == nil || refusal.status != http.StatusBadRequest || refusal.next == "" {
			t.Errorf("%s: refusal = %+v, want a 400 with a next", name, refusal)
		}
	}
}

func TestTaskMoveCountsAKeySentAsNullAsSupplied(t *testing.T) {
	t.Parallel()
	no, none := false, ""
	for body, want := range map[string]TaskMove{
		`{"top":true,"before":null}`:     {Top: ptrTo(true), Before: &none},
		`{"bottom":true,"after":null}`:   {Bottom: ptrTo(true), After: &none},
		`{"before":"aa-3","top":null}`:   {Top: &no, Before: ptrTo("aa-3")},
		`{"after":"aa-3","bottom":null}`: {Bottom: &no, After: ptrTo("aa-3")},
		`{"TOP":true,"After":null}`:      {Top: ptrTo(true), After: &none},
		`{"top":null}`:                   {Top: &no},
		`{"before": null }`:              {Before: &none},
		`{"top":true,"other":null}`:      {Top: ptrTo(true)},
		`{"top":true}`:                   {Top: ptrTo(true)},
		`null`:                           {},
	} {
		var got TaskMove
		if err := json.Unmarshal([]byte(body), &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s decodes to %+v, %v; want %+v", body, got, err, want)
		}
	}
	for _, body := range []string{`{"top":`, `[]`, `{"top":"yes"}`} {
		var got TaskMove
		if err := json.Unmarshal([]byte(body), &got); err == nil {
			t.Errorf("%s decodes without an error to %+v", body, got)
		}
	}
}

func ptrTo[T any](v T) *T { return &v }

func TestMoveRouteMovesATaskAndCarriesTheTaskDocument(t *testing.T) {
	t.Parallel()
	s := newKeyServer(t)
	s.create("aa", "")
	s.task(`{"initiative":"aa","title":"one"}`)
	s.task(`{"initiative":"aa","title":"two"}`)
	rec := s.send(http.MethodPost, "/api/v1/tasks/aa-2/move", `{"top":true}`, "claude@host")
	doc := decode(t, rec)
	if rec.Code != http.StatusOK || doc["ref"] != "aa-2" || doc["backlog_rank"] != float64(0) {
		t.Fatalf("move top = %d %s", rec.Code, rec.Body)
	}
	if rec := s.send(http.MethodPost, "/api/v1/tasks/aa-2/move", `{}`, "claude@host"); rec.Code != http.StatusBadRequest {
		t.Errorf("move {} = %d %s, want 400", rec.Code, rec.Body)
	}
}

func TestMoveRouteAnswersEachRefusalWithItsStatusAndANextOnTheBadRequests(t *testing.T) {
	t.Parallel()
	s := newKeyServer(t)
	s.create("aa", "")
	s.create("bb", "")
	s.task(`{"initiative":"aa","title":"one"}`)
	s.task(`{"initiative":"aa","title":"two"}`)
	s.task(`{"initiative":"bb","title":"other"}`)
	s.send(http.MethodPost, "/api/v1/tasks/aa-1/done", `{}`, "claude@host")
	for _, c := range []struct {
		name, path, body string
		status           int
		next             string
	}{
		{"a malformed body", "aa-2", `{"top":`, http.StatusBadRequest, ""},
		{"no field", "aa-2", `{}`, http.StatusBadRequest, "exactly one of"},
		{"two fields", "aa-2", `{"top":true,"bottom":true}`, http.StatusBadRequest, "exactly one of"},
		{"a false top beside after", "aa-2", `{"top":false,"after":"aa-1"}`, http.StatusBadRequest, "exactly one of"},
		{"a false bottom beside before", "aa-2", `{"bottom":false,"before":"aa-1"}`, http.StatusBadRequest, "exactly one of"},
		{"two false flags", "aa-2", `{"top":false,"bottom":false}`, http.StatusBadRequest, "exactly one of"},
		{"a false bottom alone", "aa-2", `{"bottom":false}`, http.StatusBadRequest, "exactly one of"},
		{"a true top beside a null before", "aa-2", `{"top":true,"before":null}`, http.StatusBadRequest, "exactly one of"},
		{"a true bottom beside a null after", "aa-2", `{"bottom":true,"after":null}`, http.StatusBadRequest, "exactly one of"},
		{"a before beside a null top", "aa-2", `{"before":"aa-1","top":null}`, http.StatusBadRequest, "exactly one of"},
		{"an after beside a null bottom", "aa-2", `{"after":"aa-1","bottom":null}`, http.StatusBadRequest, "exactly one of"},
		{"a null top alone", "aa-2", `{"top":null}`, http.StatusBadRequest, "exactly one of"},
		{"a null before alone", "aa-2", `{"before":null}`, http.StatusBadRequest, "exactly one of"},
		{"an empty after alone", "aa-2", `{"after":""}`, http.StatusBadRequest, "exactly one of"},
		{"an anchor in another initiative", "aa-2", `{"before":"bb-1"}`, http.StatusBadRequest, "re-filing"},
		{"an anchor equal to the task", "aa-2", `{"after":"aa-2"}`, http.StatusBadRequest, "another task"},
		{"an unknown task", "aa-9", `{"top":true}`, http.StatusNotFound, "GET /api/v1/tasks"},
		{"an unknown anchor", "aa-2", `{"before":"aa-9"}`, http.StatusNotFound, "GET /api/v1/tasks"},
		{"a done task", "aa-1", `{"top":true}`, http.StatusConflict, ""},
	} {
		rec := s.send(http.MethodPost, "/api/v1/tasks/"+c.path+"/move", c.body, "claude@host")
		doc := decode(t, rec)
		next, _ := doc["next"].(string)
		if rec.Code != c.status || !strings.Contains(next, c.next) || (c.status == http.StatusBadRequest && c.next != "" && next == "") {
			t.Errorf("%s: %d %v, want %d with a next containing %q", c.name, rec.Code, doc, c.status, c.next)
		}
	}
}
