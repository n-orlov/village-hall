package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const catchupBoth = `{"notes":[` +
	`{"ref":"N7","created_at":"2026-01-01T11:57:00Z","author":"nik@phone","task":"aa-1","summary":"look at this","has_body":true},` +
	`{"ref":"N8","created_at":"2026-01-01T11:59:00Z","author":"codex@host","summary":"all hands"}],` +
	`"notes_more":0,"answers":[{"ref":"A3","state":"answered","answered_by":"nik@phone","answer":"use the rack AP"}]}`

func atNoon(t *testing.T) {
	t.Helper()
	was := nowFn
	t.Cleanup(func() { nowFn = was })
	nowFn = func() time.Time { return time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC) }
}

func TestCatchupPostsOnceAndPrintsOneLinePerNoteThenOnePerAnswer(t *testing.T) {
	atNoon(t)
	f := answering(200, catchupBoth)
	code, out, _ := sentBody(t, f, "catchup")
	r := f.requests[0]
	if code != ExitOK || r.Method != "POST" || r.URL.Path != "/api/v1/catchup" || len(f.requests) != 1 {
		t.Fatalf("got %d %s %s (%d requests)", code, r.Method, r.URL.Path, len(f.requests))
	}
	want := "N7  3m ago  nik@phone  aa-1  look at this  +\nN8  1m ago  codex@host  broadcast  all hands\n" +
		"ok A3 answered by nik@phone: use the rack AP\n"
	if out != want {
		t.Errorf("stdout %q, want %q", out, want)
	}
}

func TestCatchupWithNothingNewPrintsNothing(t *testing.T) {
	f := answering(200, `{"notes":[],"notes_more":0,"answers":[]}`)
	srv := httptest.NewServer(f)
	defer srv.Close()
	if code, out, errs := runEnv(f.env(srv), "catchup"); code != ExitOK || out != "" || errs != "" {
		t.Errorf("got %d %q %q, want exit 0 and no output", code, out, errs)
	}
}

func TestCatchupSaysHowManyNotesAreLeft(t *testing.T) {
	atNoon(t)
	text := catchupView{Notes: []noteView{{Ref: "N1", CreatedAt: "2026-01-01T11:59:00Z", Author: "a", Summary: "s"}}, NotesMore: 3}
	if got := catchupText(text, nowFn(), false); got != "N1  1m ago  a  broadcast  s\n+3 more → vh catchup\n" {
		t.Errorf("got %q", got)
	}
	if got := catchupText(text, nowFn(), true); got != "N1  1m ago  a  broadcast  s\n+3 more → vh catchup --all\n" {
		t.Errorf("--all: got %q", got)
	}
	text.NotesMore = 0
	if got := catchupText(text, nowFn(), true); strings.Contains(got, "more") {
		t.Errorf("nothing left but got %q", got)
	}
}

func TestCatchupJSONPrintsTheAnswerAsItCame(t *testing.T) {
	f := answering(200, catchupBoth)
	srv := httptest.NewServer(f)
	defer srv.Close()
	if code, out, errs := runEnv(f.env(srv), "catchup", "--json"); code != ExitOK || out != catchupBoth+"\n" || errs != "" {
		t.Errorf("got %d %q %q", code, out, errs)
	}
}

func TestCatchupFailuresExitNonZeroWithTheServersWords(t *testing.T) {
	f := answering(http.StatusServiceUnavailable, `{"detail":"the catch-up is not available"}`)
	srv := httptest.NewServer(f)
	defer srv.Close()
	if code, out, errs := runEnv(f.env(srv), "catchup"); code == ExitOK || out != "" || !strings.Contains(errs, "the catch-up is not available") {
		t.Errorf("got %d %q %q", code, out, errs)
	}
	bad := answering(200, `{"notes": "not an array"}`)
	srv2 := httptest.NewServer(bad)
	defer srv2.Close()
	if code, out, _ := runEnv(bad.env(srv2), "catchup"); code == ExitOK || out != "" {
		t.Errorf("unreadable answer: got %d %q", code, out)
	}
	none := func(string) string { return "" }
	if code, _, _ := runEnv(none, "catchup"); code == ExitOK {
		t.Error("catchup with no server configured succeeded")
	}
}

func TestCatchupMalformedLinesAreUsageErrorsThatSendNothing(t *testing.T) {
	f := answering(200, catchupBoth)
	srv := httptest.NewServer(f)
	defer srv.Close()
	for _, args := range [][]string{{"catchup", "extra"}, {"catchup", "--no-such"}, {"catchup", "--json=1"}, {"catchup", "--all=1"}, {"catchup", "--all", "extra"}} {
		code, out, errs := runEnv(f.env(srv), args...)
		if code != ExitUsage || out != "" || errs != CatchupUsage+"\n" {
			t.Errorf("%v: got %d %q %q", args, code, out, errs)
		}
	}
	if len(f.requests) != 0 {
		t.Errorf("%d requests were sent for malformed command lines", len(f.requests))
	}
}

func TestCatchupIsInTheTreeWithItsFlags(t *testing.T) {
	got, ok := Commands()["catchup"]
	if !ok || strings.Join(got, ",") != "--all,--json" {
		t.Errorf("Commands()[catchup] = %v", got)
	}
}

func TestCatchupAllSendsAllTrueAndPlainCatchupSendsNoAllKey(t *testing.T) {
	_, _, body := sentBody(t, answering(200, catchupBoth), "catchup", "--all")
	if v, ok := body["all"]; !ok || v != true || len(body) != 1 {
		t.Errorf("--all body = %v, want {all: true}", body)
	}
	_, _, plain := sentBody(t, answering(200, catchupBoth), "catchup")
	if _, ok := plain["all"]; ok || len(plain) != 0 {
		t.Errorf("plain body = %v, want no all key", plain)
	}
	_, _, js := sentBody(t, answering(200, catchupBoth), "catchup", "--json")
	if _, ok := js["all"]; ok {
		t.Errorf("--json body = %v, want no all key", js)
	}
}

func TestCatchupAllCapLineAndJSONAndUsage(t *testing.T) {
	atNoon(t)
	more := `{"notes":[],"notes_more":4,"answers":[]}`
	for args, want := range map[string]string{"catchup --all": "+4 more → vh catchup --all\n", "catchup": "+4 more → vh catchup\n"} {
		f := answering(200, more)
		srv := httptest.NewServer(f)
		code, out, errs := runEnv(f.env(srv), strings.Fields(args)...)
		srv.Close()
		if code != ExitOK || out != want || errs != "" {
			t.Errorf("%s: got %d %q %q, want %q", args, code, out, errs, want)
		}
	}
	f := answering(200, catchupBoth)
	srv := httptest.NewServer(f)
	defer srv.Close()
	if code, out, _ := runEnv(f.env(srv), "catchup", "--all", "--json"); code != ExitOK || out != catchupBoth+"\n" {
		t.Errorf("--all --json: got %d %q", code, out)
	}
	if CatchupUsage != "usage: vh catchup [--all] [--json]" {
		t.Errorf("CatchupUsage = %q", CatchupUsage)
	}
}
