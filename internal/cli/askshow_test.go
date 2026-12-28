package cli

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// shown runs a command against a server that answers body and returns stdout.
func shown(t *testing.T, body string, args ...string) string {
	t.Helper()
	f := answering(200, body)
	srv := httptest.NewServer(f)
	defer srv.Close()
	code, out, errs := runEnv(f.env(srv), args...)
	if code != ExitOK || errs != "" {
		t.Fatalf("%v: got %d %q", args, code, errs)
	}
	return out
}

func TestAskShowPrintsTheOptionsOfAServerWithoutChoices(t *testing.T) {
	atNoon(t)
	open := `{"ref":"A1","task":"aa-1","asker":"me","question":"which?","state":"open","options":["8080","9090"],"created_at":"2026-01-01T11:57:00Z"}`
	want := "A1  open  aa-1  me  \"which?\"  asked 3m ago\noption: 8080\noption: 9090\n"
	if out := shown(t, open, "ask", "show", "A1"); out != want {
		t.Errorf("open: stdout %q, want %q", out, want)
	}
	answered := `{"ref":"A1","task":"aa-1","asker":"me","question":"which?","state":"answered","options":["8080","9090"],"answer":"9090","answered_by":"you","channel":"api","answered_at":"2026-01-01T11:59:00Z"}`
	want = "A1  answered  aa-1  me  \"which?\"  answered by you 1m ago\noption: [ ] 8080\noption: [ ] 9090\nanswer (api): 9090\n"
	if out := shown(t, answered, "ask", "show", "A1"); out != want {
		t.Errorf("answered: stdout %q, want %q", out, want)
	}
}

func TestAskShowIndentsEveryLineOfADescription(t *testing.T) {
	atNoon(t)
	body := `{"ref":"A1","asker":"me","question":"which?","state":"open","multi":true,"options":["a","b"],` +
		`"choices":[{"label":"a","description":"one\n\n- two\n","recommended":true},{"label":"b","description":""}],` +
		`"created_at":"2026-01-01T11:57:00Z","details":"why"}`
	want := "A1  open  -  me  \"which?\"  asked 3m ago\nmulti: yes\noption: a [recommended]\n  one\n  \n  - two\noption: b\nwhy\n"
	if out := shown(t, body, "ask", "show", "A1"); out != want {
		t.Errorf("stdout %q, want %q", out, want)
	}
}

// pickedAsk is an answered ask with picks and a note, as the server sends it.
const pickedAsk = `{"ref":"A3","task":"aa-1","asker":"me","question":"which?","state":"answered",` +
	`"options":["Postgres","SQLite"],"choices":[{"label":"Postgres","description":"","recommended":false},{"label":"SQLite","description":"","recommended":false}],` +
	`"multi":true,"picks":["Postgres","SQLite"],"note":"start small","answer":"Picked: Postgres, SQLite. start small",` +
	`"answered_by":"nik@phone","channel":"api","created_at":"2026-01-01T11:00:00Z","answered_at":"2026-01-01T11:59:00Z"}`

const pickedText = "Picked: Postgres, SQLite. start small"

func TestTheCheckInAndCatchupPrintTheTextFormOfAnAnswerWithPicks(t *testing.T) {
	atNoon(t)
	now := `{"actor":"me","my_asks":[` + pickedAsk + `]}`
	want := "  ANSWERED A3  answered  aa-1  me  \"which?\"  answered by nik@phone 1m ago: \"" + pickedText + "\"\n"
	if out := shown(t, now, "now"); !strings.Contains(out, want) {
		t.Errorf("now: stdout %q lacks %q", out, want)
	}
	batch := `{"notes":[],"notes_more":0,"answers":[` + pickedAsk + `]}`
	want = "ok A3 answered by nik@phone: " + pickedText + "\n"
	if out := shown(t, batch, "catchup"); out != want {
		t.Errorf("catchup: stdout %q, want %q", out, want)
	}
}

func TestJSONPrintsAnAnswerWithPicksAsItCame(t *testing.T) {
	for body, args := range map[string][]string{
		pickedAsk: {"ask", "show", "A3", "--json"},
		`{"actor":"me","my_asks":[` + pickedAsk + `]}`: {"now", "--json"},
		`{"notes":[],"answers":[` + pickedAsk + `]}`:   {"catchup", "--json"},
	} {
		if out := shown(t, body, args...); out != body+"\n" {
			t.Errorf("%v: stdout %q, want the response as it came", args, out)
		}
	}
}
