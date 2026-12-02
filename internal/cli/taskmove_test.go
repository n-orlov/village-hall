package cli

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestMoveTargetReadsTheOnePlaceTheFlagsName(t *testing.T) {
	cases := []struct {
		args  []string
		body  map[string]any
		place string
		ok    bool
	}{
		{[]string{"aa-1", "--top"}, map[string]any{"top": true}, "to top", true},
		{[]string{"--bottom", "aa-1"}, map[string]any{"bottom": true}, "to bottom", true},
		{[]string{"aa-1", "--before", "AA-2"}, map[string]any{"before": "AA-2"}, "before aa-2", true},
		{[]string{"aa-1", "--after=aa-3"}, map[string]any{"after": "aa-3"}, "after aa-3", true},
		{[]string{"aa-1"}, nil, "", false},
		{[]string{"aa-1", "--top", "--bottom"}, nil, "", false},
		{[]string{"aa-1", "--before", "aa-2", "--after", "aa-3"}, nil, "", false},
		{[]string{"aa-1", "--top", "--before", "aa-2"}, nil, "", false},
		{[]string{"aa-1", "--before="}, nil, "", false},
		{[]string{"aa-1", "--top", "--top"}, nil, "", false},
		{[]string{"aa-1", "--bottom", "--bottom"}, nil, "", false},
		{[]string{"aa-1", "--before", "aa-2", "--before", "aa-3"}, nil, "", false},
		{[]string{"aa-1", "--after", "aa-2", "--after", "aa-2"}, nil, "", false},
		{[]string{"aa-1", "--before", "--top"}, nil, "", false},
		{[]string{"aa-1", "--after", "--json"}, nil, "", false},
		{[]string{"aa-1", "--before=--top"}, nil, "", false},
	}
	for _, c := range cases {
		p, parsed := parseArgs(c.args, taskMoveFlags)
		if !parsed {
			t.Fatalf("%v: did not parse", c.args)
		}
		body, place, ok := moveTarget(p)
		if ok != c.ok || place != c.place || !reflect.DeepEqual(body, c.body) {
			t.Errorf("%v: got %v %q %v, want %v %q %v", c.args, body, place, ok, c.body, c.place, c.ok)
		}
	}
}

func TestTaskMoveFlagWithNoValueDoesNotParse(t *testing.T) {
	for _, flag := range []string{"--before", "--after"} {
		if _, ok := parseArgs([]string{"aa-1", flag}, taskMoveFlags); ok {
			t.Errorf("%s with no value parsed", flag)
		}
	}
}

func TestTaskMoveCallsItsPathAndPrintsTheOkLine(t *testing.T) {
	cases := []struct {
		args []string
		body map[string]any
		out  string
	}{
		{[]string{"aa-2", "--top"}, map[string]any{"top": true}, "ok task aa-1 moved to top\n"},
		{[]string{"aa-2", "--bottom"}, map[string]any{"bottom": true}, "ok task aa-1 moved to bottom\n"},
		{[]string{"aa-2", "--before", "AA-1"}, map[string]any{"before": "AA-1"}, "ok task aa-1 moved before aa-1\n"},
		{[]string{"aa-2", "--after", "aa-3"}, map[string]any{"after": "aa-3"}, "ok task aa-1 moved after aa-3\n"},
		{[]string{"aa-2", "--top", "--json"}, map[string]any{"top": true}, taskJSON(1) + "\n"},
	}
	for _, c := range cases {
		f := answering(200, taskJSON(1))
		code, out, body := sentBody(t, f, append([]string{"task", "move"}, c.args...)...)
		r := f.requests[0]
		if code != ExitOK || out != c.out || r.Method != "POST" || r.URL.Path != "/api/v1/tasks/aa-2/move" || !reflect.DeepEqual(body, c.body) {
			t.Errorf("%v: got %d %q %s %s %v", c.args, code, out, r.Method, r.URL.Path, body)
		}
	}
}

func TestTaskMoveRefusalsKeepTheServersNextAndFallBackToTheirOwn(t *testing.T) {
	cases := []struct {
		status int
		body   string
		code   int
		want   string
	}{
		// No next in the answer: the CLI's own command is the fallback.
		{http.StatusNotFound, `{"detail":"there is no task aa-9"}`, ExitNotFound, "there is no task aa-9 → vh task ls\n"},
		{http.StatusConflict, `{"detail":"task aa-2 is done"}`, ExitConflict, "task aa-2 is done → vh task show aa-2\n"},
		{http.StatusConflict, `{"detail":"task aa-2 is done","next":""}`, ExitConflict, "task aa-2 is done → vh task show aa-2\n"},
		{http.StatusBadRequest, `{"detail":"anchor is the task"}`, ExitError, "anchor is the task\n"},
		{http.StatusUnauthorized, `{"detail":"key unknown"}`, ExitAuth, "key unknown → " + authNext + "\n"},
		{http.StatusUnauthorized, `{"detail":"key revoked","next":""}`, ExitAuth, "key revoked → " + authNext + "\n"},
		// A next in the answer is the server's corrective guidance and is kept, with the same exit code.
		{http.StatusNotFound, `{"detail":"there is no task aa-9","next":"Read a task with GET /api/v1/tasks/<ref>."}`, ExitNotFound, "there is no task aa-9 → Read a task with GET /api/v1/tasks/<ref>.\n"},
		{http.StatusConflict, `{"detail":"task aa-2 is done","next":"Reopen it first."}`, ExitConflict, "task aa-2 is done → Reopen it first.\n"},
		{http.StatusConflict, `{"detail":"the initiative aa is closed","next":"Use a task of an open initiative."}`, ExitConflict, "the initiative aa is closed → Use a task of an open initiative.\n"},
		{http.StatusBadRequest, `{"detail":"anchor is the task","next":"Pick another task."}`, ExitError, "anchor is the task → Pick another task.\n"},
		{http.StatusInternalServerError, `{"detail":"boom","next":"Try again."}`, ExitError, "boom → Try again.\n"},
		// A 401's next is kept too, though the shared client words every other command's 401 itself.
		{http.StatusUnauthorized, `{"detail":"key unknown","next":"Send an API key as 'Authorization: Bearer <key>'."}`, ExitAuth, "key unknown → Send an API key as 'Authorization: Bearer <key>'.\n"},
		{http.StatusUnauthorized, `{"detail":"key expired","next":"Create a new key."}`, ExitAuth, "key expired → Create a new key.\n"},
		// A retried 503 and a 422 keep the server's next and exit 1.
		{http.StatusServiceUnavailable, `{"detail":"the key could not be checked","next":"Try again shortly."}`, ExitError, "the key could not be checked → Try again shortly.\n"},
		{http.StatusUnprocessableEntity, `{"detail":"bad body","next":"Send one place."}`, ExitError, "bad body → Send one place.\n"},
	}
	for _, c := range cases {
		f := answering(c.status, c.body)
		srv := httptest.NewServer(f)
		code, out, errs := runEnv(f.env(srv), "task", "move", "AA-2", "--top")
		srv.Close()
		if code != c.code || out != "" || errs != c.want {
			t.Errorf("%d: got %d %q %q, want %d %q", c.status, code, out, errs, c.code, c.want)
		}
	}
}

// Only vh task move shows a 401's own next: another client command still ends
// a refused key with the CLI's (SPEC §8.1), whatever next the server sent.
func TestOnlyTaskMoveKeepsTheServersNextOfA401(t *testing.T) {
	body := `{"detail":"key revoked","next":"Send an API key."}`
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"task", "move", "aa-2", "--bottom"}, "key revoked → Send an API key.\n"},
		{[]string{"task", "show", "aa-2"}, "key revoked → " + authNext + "\n"},
		{[]string{"task", "done", "aa-2"}, "key revoked → " + authNext + "\n"},
	} {
		f := answering(http.StatusUnauthorized, body)
		srv := httptest.NewServer(f)
		code, out, errs := runEnv(f.env(srv), c.args...)
		srv.Close()
		if code != ExitAuth || out != "" || errs != c.want {
			t.Errorf("%v: got %d %q %q, want %d %q", c.args, code, out, errs, ExitAuth, c.want)
		}
	}
}

func TestTaskMoveUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"task", "move"}, {"task", "move", "aa-1"}, {"task", "move", "--top"},
		{"task", "move", "aa-1", "--top", "--bottom"},
		{"task", "move", "aa-1", "--before", "aa-2", "--after", "aa-3"},
		{"task", "move", "aa-1", "--before"}, {"task", "move", "aa-1", "--after"},
		{"task", "move", "aa-1", "aa-2", "--top"}, {"task", "move", "aa-1", "--up"},
		{"task", "move", "aa-1", "--top", "--top"},
		{"task", "move", "aa-1", "--before", "aa-2", "--before", "aa-3"},
		{"task", "move", "aa-1", "--before", "--top"}, {"task", "move", "aa-1", "--after", "--bottom"},
	} {
		f := answering(200, taskJSON(1))
		srv := httptest.NewServer(f)
		code, out, errs := runEnv(f.env(srv), args...)
		srv.Close()
		if code != ExitUsage || out != "" || errs != TaskUsage+"\n" || len(f.requests) != 0 {
			t.Errorf("%v: got %d %q %q with %d requests", args, code, out, errs, len(f.requests))
		}
	}
}
