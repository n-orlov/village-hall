package server

import (
	"context"
	"net/http"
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
		{"a false flag beside a position", &TaskMove{Top: &no, After: &ref}, tasks.Move{Position: tasks.PositionAfter, Anchor: "aa-3"}},
	}
	for _, c := range valid {
		got, refusal := moveOf(c.body)
		if refusal != nil || got != c.want {
			t.Errorf("%s: moveOf = %+v, %v; want %+v", c.name, got, refusal, c.want)
		}
	}
	invalid := map[string]*TaskMove{
		"no body":            nil,
		"empty body":         {},
		"a false flag alone": {Top: &no},
		"top and bottom":     {Top: &yes, Bottom: &yes},
		"top and before":     {Top: &yes, Before: &ref},
		"before and after":   {Before: &ref, After: &other},
	}
	for name, body := range invalid {
		_, refusal := moveOf(body)
		if refusal == nil || refusal.status != http.StatusBadRequest || refusal.next == "" {
			t.Errorf("%s: refusal = %+v, want a 400 with a next", name, refusal)
		}
	}
}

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
