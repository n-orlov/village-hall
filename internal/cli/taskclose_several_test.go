package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// closeAnswers is a board whose answer to a close is chosen by the task in the
// path; it records the path, the Idempotency-Key and the Board-On-Behalf-Of
// header of every request, in arrival order.
type closeAnswers struct {
	mu     sync.Mutex
	paths  []string
	keys   []string
	behalf []string
	bodies []string
	answer func(ref string, n int, w http.ResponseWriter, r *http.Request)
}

func (c *closeAnswers) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	ref := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/tasks/"), "/close")
	n := 0
	for _, p := range c.paths {
		if p == ref {
			n++
		}
	}
	c.paths = append(c.paths, ref)
	c.keys = append(c.keys, r.Header.Get("Idempotency-Key"))
	c.behalf = append(c.behalf, r.Header.Get("Board-On-Behalf-Of"))
	body, _ := io.ReadAll(r.Body)
	c.bodies = append(c.bodies, string(body))
	c.mu.Unlock()
	c.answer(ref, n, w, r)
}

func problemAnswer(status int, detail, next string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		body := `{"detail":"` + detail + `"`
		if next != "" {
			body += `,"next":"` + next + `"`
		}
		_, _ = w.Write([]byte(body + "}"))
	}
}

// byRef answers each ref with its entry of the table: an empty entry closes it.
func byRef(table map[string]func(http.ResponseWriter)) func(string, int, http.ResponseWriter, *http.Request) {
	return func(ref string, _ int, w http.ResponseWriter, _ *http.Request) {
		if f := table[ref]; f != nil {
			f(w)
			return
		}
		_, _ = w.Write([]byte(taskJSON(1)))
	}
}

func runClose(t *testing.T, c *closeAnswers, args ...string) (int, string, string) {
	t.Helper()
	noRetryPause(t)
	srv := httptest.NewServer(c)
	defer srv.Close()
	f := &fakeBoard{}
	return runEnv(f.env(srv), append([]string{"task", "close"}, args...)...)
}

func TestSeveralCloseExitFollowsTheFailuresTheyShare(t *testing.T) {
	conflict := problemAnswer(409, "already closed", "")
	unknown := problemAnswer(404, "no such task", "")
	auth := problemAnswer(401, "bad key", "")
	other := problemAnswer(500, "boom", "")
	conflictNext := problemAnswer(409, "already closed", "POST /x")
	unknownNext := problemAnswer(404, "no such task", "GET /x")
	cases := []struct {
		name  string
		table map[string]func(http.ResponseWriter)
		want  int
	}{
		{"conflicts that carry a next", map[string]func(http.ResponseWriter){"aa-1": conflictNext, "aa-2": conflict}, ExitConflict},
		{"unknowns that carry a next", map[string]func(http.ResponseWriter){"aa-1": unknownNext, "aa-2": unknown}, ExitNotFound},
		{"a conflict with and an unknown without a next", map[string]func(http.ResponseWriter){"aa-1": conflictNext, "aa-2": unknown}, ExitError},
		{"all state conflicts", map[string]func(http.ResponseWriter){"aa-1": conflict, "aa-2": conflict, "aa-3": conflict}, ExitConflict},
		{"all unknown", map[string]func(http.ResponseWriter){"aa-1": unknown, "aa-2": unknown, "aa-3": unknown}, ExitNotFound},
		{"all auth", map[string]func(http.ResponseWriter){"aa-1": auth, "aa-2": auth, "aa-3": auth}, ExitAuth},
		{"all other errors", map[string]func(http.ResponseWriter){"aa-1": other, "aa-2": other, "aa-3": other}, ExitError},
		{"an unknown and a conflict", map[string]func(http.ResponseWriter){"aa-1": unknown, "aa-2": conflict}, ExitError},
		{"a conflict among closed", map[string]func(http.ResponseWriter){"aa-2": conflict}, ExitConflict},
		{"none failed", nil, ExitOK},
	}
	for _, c := range cases {
		code, _, _ := runClose(t, &closeAnswers{answer: byRef(c.table)}, "aa-1", "aa-2", "aa-3")
		if code != c.want {
			t.Errorf("%s: exit %d, want %d", c.name, code, c.want)
		}
	}
}

func TestSeveralCloseTransportErrorsExitOne(t *testing.T) {
	drop := func(_ string, _ int, w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}
	code, out, errs := runClose(t, &closeAnswers{answer: drop}, "aa-1", "aa-2")
	if code != ExitError || out != "" {
		t.Fatalf("got %d %q %q", code, out, errs)
	}
	if lines := strings.Split(strings.TrimSpace(errs), "\n"); len(lines) != 3 || !strings.HasPrefix(lines[0], "error aa-1: server unreachable at ") || lines[2] != "error: 2 of 2 not closed: aa-1, aa-2" {
		t.Errorf("stderr %q", errs)
	}
}

func TestSeveralCloseLinesStreamsAndSummary(t *testing.T) {
	c := &closeAnswers{answer: byRef(map[string]func(http.ResponseWriter){
		"aa-2": problemAnswer(409, "task is already closed", "POST /api/v1/tasks/aa-2/reopen"),
		"aa-3": problemAnswer(404, "no such task", "GET /api/v1/tasks"),
		"aa-4": problemAnswer(400, "bad request", "fix the request"),
		"aa-5": problemAnswer(500, "boom", ""),
		"aa-7": problemAnswer(409, "task is already closed", ""),
		"aa-8": problemAnswer(404, "no such task", ""),
		"aa-9": problemAnswer(401, "bad key", ""),
	})}
	code, out, errs := runClose(t, c, "aa-1", "aa-2", "aa-3", "aa-4", "aa-5", "aa-6", "aa-7", "aa-8", "aa-9", "--resolution", "dropped")
	wantOut := "ok aa-1 closed (dropped)\nok aa-6 closed (dropped)\n"
	// A next is worded by the CLI only when the answer carried one.
	wantErr := "error aa-2: task is already closed → vh task show aa-2\n" +
		"error aa-3: no such task → vh task ls\n" +
		"error aa-4: bad request → fix the request\n" +
		"error aa-5: boom\n" +
		"error aa-7: task is already closed\n" +
		"error aa-8: no such task\n" +
		"error aa-9: bad key\n" +
		"error: 7 of 9 not closed: aa-2, aa-3, aa-4, aa-5, aa-7, aa-8, aa-9\n"
	if code != ExitError || out != wantOut || errs != wantErr {
		t.Errorf("got %d\nstdout %q\nstderr %q", code, out, errs)
	}
	if want := []string{"aa-1", "aa-2", "aa-3", "aa-4", "aa-5", "aa-6", "aa-7", "aa-8", "aa-9"}; !slices.Equal(c.paths, want) {
		t.Errorf("requests %v, want %v in the order given", c.paths, want)
	}
}

func TestSeveralCloseDefaultsToCompletedAndAppliesFlagsToEveryRef(t *testing.T) {
	c := &closeAnswers{answer: byRef(nil)}
	code, out, _ := runClose(t, c, "aa-1", "aa-2")
	if code != ExitOK || out != "ok aa-1 closed (completed)\nok aa-2 closed (completed)\n" {
		t.Fatalf("got %d %q", code, out)
	}
	c = &closeAnswers{answer: byRef(nil)}
	code, out, _ = runClose(t, c, "--for", "operator", "aa-1", "--resolution=superseded", "aa-2")
	if code != ExitOK || out != "ok aa-1 closed (superseded)\nok aa-2 closed (superseded)\n" {
		t.Fatalf("got %d %q", code, out)
	}
	for i := range c.paths {
		if c.behalf[i] != "operator" || c.bodies[i] != `{"resolution":"superseded"}` {
			t.Errorf("request %d: Board-On-Behalf-Of %q body %q", i, c.behalf[i], c.bodies[i])
		}
	}
}

func TestSeveralCloseFoldsRefsEqualIgnoringCase(t *testing.T) {
	c := &closeAnswers{answer: byRef(nil)}
	code, out, _ := runClose(t, c, "board-1", "BOARD-1")
	if code != ExitOK || out != "ok task aa-1 closed\n" || !slices.Equal(c.paths, []string{"board-1"}) {
		t.Errorf("board-1 BOARD-1: %d %q %v, want the single-ref output and one request", code, out, c.paths)
	}
	c = &closeAnswers{answer: byRef(nil)}
	code, out, _ = runClose(t, c, "aa-2", "AA-1", "Aa-2", "aa-1", "aa-3")
	if code != ExitOK || !slices.Equal(c.paths, []string{"aa-2", "AA-1", "aa-3"}) ||
		out != "ok aa-2 closed (completed)\nok AA-1 closed (completed)\nok aa-3 closed (completed)\n" {
		t.Errorf("got %d %q %v, want the first spelling of each ref kept in place", code, out, c.paths)
	}
	ulid := "01JABCDEFGHJKMNPQRSTVWXYZ0"
	c = &closeAnswers{answer: byRef(map[string]func(http.ResponseWriter){ulid: problemAnswer(409, "closed", "")})}
	code, _, errs := runClose(t, c, "aa-1", ulid)
	if code != ExitConflict || !slices.Equal(c.paths, []string{"aa-1", ulid}) || !strings.HasPrefix(errs, "error "+ulid+": closed") {
		t.Errorf("short ref and ULID: %d %v %q, want two requests", code, c.paths, errs)
	}
}

func TestSeveralCloseChecksTheGrammarBeforeAnyRequest(t *testing.T) {
	bad := []string{
		"nonsense", "aa-", "aa_1", "01JABCDEFGHJKMNPQRSTVWXYZ", "L7",
		"aa-0",                         // a task number starts at 1
		"a-1",                          // a slug is at least two characters
		"aa-1x",                        // a number is digits only
		strings.Repeat("a", 41) + "-1", // a slug is at most forty characters
		"UUUUUUUUUUUUUUUUUUUUUUUUUU",   // U is not a ULID character
		"8ZZZZZZZZZZZZZZZZZZZZZZZZZ",   // a ULID's first character is at most 7
	}
	for _, bad := range bad {
		c := &closeAnswers{answer: byRef(nil)}
		code, out, errs := runClose(t, c, "aa-1", bad, "aa-2")
		if code != ExitUsage || out != "" || len(c.paths) != 0 || !strings.Contains(errs, `"`+bad+`"`) {
			t.Errorf("%q: %d %q %q with %d requests, want exit 2, no stdout, the ref named, nothing sent", bad, code, out, errs, len(c.paths))
		}
	}
}

func TestOneRefAfterTheFoldStaysTheSingleRefCommand(t *testing.T) {
	c := &closeAnswers{answer: byRef(map[string]func(http.ResponseWriter){"nonsense": problemAnswer(404, "no such task", "")})}
	code, out, errs := runClose(t, c, "nonsense", "NONSENSE")
	if code != ExitNotFound || out != "" || errs != "no such task → vh task ls\n" || len(c.paths) != 1 {
		t.Errorf("got %d %q %q with %d requests", code, out, errs, len(c.paths))
	}
}

func TestSeveralCloseSendsOneRequestPerRefWithItsOwnKey(t *testing.T) {
	c := &closeAnswers{answer: byRef(nil)}
	code, _, _ := runClose(t, c, "aa-1", "aa-2", "aa-3")
	if code != ExitOK || len(c.keys) != 3 {
		t.Fatalf("got %d with %d requests", code, len(c.keys))
	}
	seen := map[string]bool{}
	for _, k := range c.keys {
		if k == "" || seen[k] {
			t.Errorf("keys %q, want three distinct non-empty keys", c.keys)
		}
		seen[k] = true
	}
}

func TestSeveralCloseResendsADroppedAnswerWithTheSameKeyBeforeTheNextRef(t *testing.T) {
	drop := func(ref string, n int, w http.ResponseWriter, _ *http.Request) {
		if ref == "aa-1" && n == 0 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
			return
		}
		_, _ = w.Write([]byte(taskJSON(1)))
	}
	c := &closeAnswers{answer: drop}
	code, out, errs := runClose(t, c, "aa-1", "aa-2")
	if code != ExitOK || errs != "" || out != "ok aa-1 closed (completed)\nok aa-2 closed (completed)\n" {
		t.Fatalf("got %d %q %q", code, out, errs)
	}
	if want := []string{"aa-1", "aa-1", "aa-2"}; !slices.Equal(c.paths, want) {
		t.Fatalf("requests %v, want %v", c.paths, want)
	}
	if c.keys[0] == "" || c.keys[0] != c.keys[1] || c.keys[2] == "" || c.keys[2] == c.keys[0] {
		t.Errorf("keys %q, want the first ref's key twice and a different one for the second", c.keys)
	}
}

func TestCommonExit(t *testing.T) {
	cases := []struct {
		codes []int
		want  int
	}{
		{nil, ExitOK},
		{[]int{6}, 6},
		{[]int{6, 6, 6}, 6},
		{[]int{4, 4}, 4},
		{[]int{5, 5}, 5},
		{[]int{1, 1}, 1},
		{[]int{4, 6}, 1},
		{[]int{6, 6, 4}, 1},
		{[]int{5, 1}, 1},
	}
	for _, c := range cases {
		if got := commonExit(c.codes); got != c.want {
			t.Errorf("commonExit(%v) = %d, want %d", c.codes, got, c.want)
		}
	}
}

func TestDedupeRefs(t *testing.T) {
	cases := []struct{ in, want []string }{
		{[]string{"board-1", "BOARD-1"}, []string{"board-1"}},
		{[]string{"BOARD-1", "board-1"}, []string{"BOARD-1"}},
		{[]string{"a-1", "b-2", "A-1", "c-3", "B-2"}, []string{"a-1", "b-2", "c-3"}},
		{[]string{"a-1", "01JABCDEFGHJKMNPQRSTVWXYZ0"}, []string{"a-1", "01JABCDEFGHJKMNPQRSTVWXYZ0"}},
	}
	for _, c := range cases {
		if got := dedupeRefs(c.in); !slices.Equal(got, c.want) {
			t.Errorf("dedupeRefs(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

// closeEntries decodes the --json array of a several-ref close.
func closeEntries(t *testing.T, out string) []map[string]any {
	t.Helper()
	var got []map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout %q is not one JSON array: %v", out, err)
	}
	return got
}

func TestSeveralCloseJSONIsOneArrayInRefOrderAndNothingOnStderr(t *testing.T) {
	c := &closeAnswers{answer: byRef(map[string]func(http.ResponseWriter){
		"aa-2": problemAnswer(409, "task is already closed", "POST /api/v1/tasks/aa-2/reopen"),
		"aa-3": problemAnswer(400, "bad request", "fix the request"),
		"aa-4": problemAnswer(409, "task is already closed", ""),
		"aa-5": problemAnswer(404, "no such task", ""),
		"aa-6": problemAnswer(404, "no such task", "GET /api/v1/tasks"),
	})}
	code, out, errs := runClose(t, c, "aa-1", "aa-2", "aa-3", "aa-4", "aa-5", "aa-6", "--json")
	if code != ExitError || errs != "" || strings.Count(out, "\n") != 1 {
		t.Fatalf("got %d stdout %q stderr %q", code, out, errs)
	}
	got := closeEntries(t, out)
	if len(got) != 6 {
		t.Fatalf("entries %v", got)
	}
	if got[0]["ref"] != "aa-1" || got[0]["ok"] != true || got[0]["status"] != float64(200) ||
		got[0]["task"].(map[string]any)["ref"] != "aa-1" || got[0]["error"] != nil || got[0]["next"] != nil {
		t.Errorf("closed entry %v", got[0])
	}
	want1 := map[string]any{"ref": "aa-2", "ok": false, "status": float64(409), "error": "task is already closed", "next": "vh task show aa-2"}
	want2 := map[string]any{"ref": "aa-3", "ok": false, "status": float64(400), "error": "bad request", "next": "fix the request"}
	// No next in the answer: no next key in the entry.
	want3 := map[string]any{"ref": "aa-4", "ok": false, "status": float64(409), "error": "task is already closed"}
	want4 := map[string]any{"ref": "aa-5", "ok": false, "status": float64(404), "error": "no such task"}
	want5 := map[string]any{"ref": "aa-6", "ok": false, "status": float64(404), "error": "no such task", "next": "vh task ls"}
	for i, want := range []map[string]any{want1, want2, want3, want4, want5} {
		if !maps.Equal(got[i+1], want) {
			t.Errorf("entry %d: %v, want %v", i+1, got[i+1], want)
		}
	}
}

func TestSeveralCloseJSONExitIsTheTextExit(t *testing.T) {
	conflict := problemAnswer(409, "already closed", "")
	for _, c := range []struct {
		table map[string]func(http.ResponseWriter)
		want  int
	}{
		{nil, ExitOK},
		{map[string]func(http.ResponseWriter){"aa-1": conflict, "aa-2": conflict}, ExitConflict},
		{map[string]func(http.ResponseWriter){"aa-1": problemAnswer(404, "no", "")}, ExitNotFound},
	} {
		code, out, errs := runClose(t, &closeAnswers{answer: byRef(c.table)}, "aa-1", "aa-2", "--json")
		if code != c.want || errs != "" || len(closeEntries(t, out)) != 2 {
			t.Errorf("%v: exit %d, want %d, stderr %q", c.table, code, c.want, errs)
		}
	}
}

func TestSeveralCloseJSONTransportErrorEntryHasStatusZero(t *testing.T) {
	answer := func(ref string, _ int, w http.ResponseWriter, _ *http.Request) {
		if ref != "aa-1" {
			_, _ = w.Write([]byte(taskJSON(2)))
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}
	code, out, errs := runClose(t, &closeAnswers{answer: answer}, "aa-1", "aa-2", "--json")
	if code != ExitError || errs != "" {
		t.Fatalf("got %d stdout %q stderr %q", code, out, errs)
	}
	got := closeEntries(t, out)
	if len(got) != 2 || got[0]["ref"] != "aa-1" || got[0]["ok"] != false || got[0]["status"] != float64(0) ||
		got[0]["task"] != nil || got[0]["next"] != nil ||
		!strings.HasPrefix(got[0]["error"].(string), "server unreachable at ") {
		t.Errorf("transport entry %v", got)
	}
	if got[1]["ref"] != "aa-2" || got[1]["ok"] != true || got[1]["status"] != float64(200) {
		t.Errorf("entry after the transport error %v", got[1])
	}
}

func TestSeveralCloseJSONUsageErrorPrintsNothingOnStdout(t *testing.T) {
	c := &closeAnswers{answer: byRef(nil)}
	code, out, errs := runClose(t, c, "aa-1", "nonsense", "--json")
	if code != ExitUsage || out != "" || len(c.paths) != 0 || !strings.Contains(errs, `"nonsense"`) {
		t.Errorf("got %d %q %q with %d requests", code, out, errs, len(c.paths))
	}
}

// closedURL is the address of a port that was bound and then let go, so
// nothing listens on it: a close sent there gets no answer at all.
func closedURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	u := srv.URL
	srv.Close()
	return u
}

// noAnswerEnv is the test environment with VH_URL set to base.
func noAnswerEnv(base string) Env {
	return envWith(map[string]string{"VH_URL": base, "VH_API_KEY": "brd_abcdefgh" + strings.Repeat("0", 44), "VH_ACTOR": "claude:test"})
}

// A ref that got no HTTP answer carries no next among several: neither the
// server-not-reached hint nor the bad-address one, in text and in JSON.
func TestSeveralCloseWithNoAnswerHasNoNext(t *testing.T) {
	noRetryPause(t)
	down := closedURL(t)
	cases := []struct{ name, base, detail string }{
		{"nothing listening", down, "server unreachable at " + down},
		{"VH_URL not an address", "http://[::1", `bad VH_URL "http://[::1"`},
	}
	for _, c := range cases {
		code, out, errs := runEnv(noAnswerEnv(c.base), "task", "close", "vf-1", "vf-2")
		want := "error vf-1: " + c.detail + "\nerror vf-2: " + c.detail + "\nerror: 2 of 2 not closed: vf-1, vf-2\n"
		if code != ExitError || out != "" || errs != want {
			t.Errorf("%s text: got %d stdout %q stderr %q, want stderr %q", c.name, code, out, errs, want)
		}
		code, out, errs = runEnv(noAnswerEnv(c.base), "task", "close", "vf-1", "vf-2", "--json")
		if code != ExitError || errs != "" {
			t.Errorf("%s json: got %d stderr %q", c.name, code, errs)
			continue
		}
		for i, e := range closeEntries(t, out) {
			want := map[string]any{"ref": []string{"vf-1", "vf-2"}[i], "ok": false, "status": float64(0), "error": c.detail}
			if !maps.Equal(e, want) {
				t.Errorf("%s json entry %d = %v, want %v", c.name, i, e, want)
			}
		}
	}
}

// One ref alone keeps the hint of a failure with no answer, byte for byte.
func TestOneRefCloseWithNoAnswerKeepsItsHint(t *testing.T) {
	noRetryPause(t)
	down := closedURL(t)
	cases := map[string]string{
		down:          "server unreachable at " + down + " → check VH_URL and that vh serve is running\n",
		"http://[::1": `bad VH_URL "http://[::1" → export VH_URL (the address of the board server)` + "\n",
	}
	for base, want := range cases {
		for _, args := range [][]string{{"task", "close", "vf-1"}, {"task", "close", "vf-1", "--json"}} {
			code, out, errs := runEnv(noAnswerEnv(base), args...)
			if code != ExitError || out != "" || errs != want {
				t.Errorf("%v at %s: got %d stdout %q stderr %q, want %q", args, base, code, out, errs, want)
			}
		}
	}
}

// In one batch a ref that got no answer has no next while a refusal whose
// answer carried one keeps the CLI's command; a 503 sent twice without a next
// in either answer has none.
func TestSeveralCloseNextFollowsEachRefsOwnAnswer(t *testing.T) {
	answer := func(ref string, _ int, w http.ResponseWriter, _ *http.Request) {
		switch ref {
		case "aa-1":
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
		case "aa-2":
			problemAnswer(409, "task is already closed", "POST /api/v1/tasks/aa-2/reopen")(w)
		case "aa-3":
			problemAnswer(503, "busy", "")(w)
		}
	}
	c := &closeAnswers{answer: answer}
	code, out, errs := runClose(t, c, "aa-1", "aa-2", "aa-3")
	lines := strings.Split(errs, "\n")
	if code != ExitError || out != "" || len(lines) != 5 ||
		!strings.HasPrefix(lines[0], "error aa-1: server unreachable at ") || strings.Contains(lines[0], "→") ||
		lines[1] != "error aa-2: task is already closed → vh task show aa-2" ||
		lines[2] != "error aa-3: busy" ||
		lines[3] != "error: 3 of 3 not closed: aa-1, aa-2, aa-3" || lines[4] != "" {
		t.Errorf("got %d stdout %q stderr %q", code, out, errs)
	}
	if want := []string{"aa-1", "aa-1", "aa-2", "aa-3", "aa-3"}; !slices.Equal(c.paths, want) {
		t.Errorf("requests %v, want %v (one resend per unanswered or 503 write)", c.paths, want)
	}
}

// A failure that stops the client being made at all (the key or the address
// not set) is a failure of every ref of a batch: one result per ref, in order,
// no request, the exit code the same failure gives for one ref alone.
func TestSeveralCloseWithNoClientFailsEveryRefInTextAndJSON(t *testing.T) {
	key := "brd_abcdefgh" + strings.Repeat("0", 44)
	cases := []struct {
		name   string
		env    map[string]string
		detail string
		exit   int
	}{
		{"no key", map[string]string{"VH_URL": "http://127.0.0.1:1", "VH_ACTOR": "claude:test"}, "VH_API_KEY is unset (BOARD_API_KEY is also accepted)", ExitAuth},
		{"no address", map[string]string{"VH_API_KEY": key, "VH_ACTOR": "claude:test"}, "VH_URL is unset (BOARD_URL is also accepted)", ExitError},
		{"neither", map[string]string{"VH_ACTOR": "claude:test"}, "VH_API_KEY is unset (BOARD_API_KEY is also accepted)", ExitAuth},
	}
	for _, c := range cases {
		for _, refs := range [][]string{{"vf-1", "vf-2"}, {"vf-3", "VF-1", "vf-1", "vf-2"}} {
			want := refs
			if len(refs) == 4 {
				want = []string{"vf-3", "VF-1", "vf-2"}
			}
			args := append([]string{"task", "close"}, refs...)
			code, out, errs := runEnv(envWith(c.env), append(args, "--resolution", "dropped")...)
			wantErr := ""
			for _, r := range want {
				wantErr += "error " + r + ": " + c.detail + "\n"
			}
			wantErr += "error: " + strconv.Itoa(len(want)) + " of " + strconv.Itoa(len(want)) + " not closed: " + strings.Join(want, ", ") + "\n"
			if code != c.exit || out != "" || errs != wantErr {
				t.Errorf("%s %v text: got %d stdout %q stderr %q, want %d stderr %q", c.name, refs, code, out, errs, c.exit, wantErr)
			}
			code, out, errs = runEnv(envWith(c.env), append(args, "--json")...)
			if code != c.exit || errs != "" || strings.Count(out, "\n") != 1 {
				t.Errorf("%s %v json: got %d stdout %q stderr %q, want %d", c.name, refs, code, out, errs, c.exit)
				continue
			}
			got := closeEntries(t, out)
			if len(got) != len(want) {
				t.Errorf("%s %v json: %v", c.name, refs, got)
				continue
			}
			for i, e := range got {
				w := map[string]any{"ref": want[i], "ok": false, "status": float64(0), "error": c.detail}
				if !maps.Equal(e, w) {
					t.Errorf("%s %v json entry %d = %v, want %v", c.name, refs, i, e, w)
				}
			}
		}
	}
}

// One ref alone keeps the single-ref failure of a missing key or address.
func TestOneRefCloseWithNoClientKeepsItsSingleFailure(t *testing.T) {
	code, out, errs := runEnv(envWith(map[string]string{"VH_URL": "http://127.0.0.1:1"}), "task", "close", "vf-1", "--json")
	if code != ExitAuth || out != "" || !strings.HasPrefix(errs, "VH_API_KEY is unset (BOARD_API_KEY is also accepted) → export VH_API_KEY") {
		t.Errorf("no key: got %d stdout %q stderr %q", code, out, errs)
	}
	code, out, errs = runEnv(envWith(map[string]string{"VH_API_KEY": "brd_abcdefgh" + strings.Repeat("0", 44)}), "task", "close", "vf-1")
	if code != ExitError || out != "" || !strings.HasPrefix(errs, "VH_URL is unset (BOARD_URL is also accepted) → export VH_URL") {
		t.Errorf("no address: got %d stdout %q stderr %q", code, out, errs)
	}
}

// truncated answers status with a body shorter than its Content-Length, so the
// client receives the status but cannot read the body.
func truncated(status int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)+100))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}
}

func jsonBody(status int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

// TestSeveralCloseJSONStatusIsTheAnswerReceivedWhateverItsBody pins that the
// status of an entry is the HTTP status of the answer that came, whether or not
// its body could be read or decoded, and that the text run exits the same.
func TestSeveralCloseJSONStatusIsTheAnswerReceivedWhateverItsBody(t *testing.T) {
	cases := []struct {
		name   string
		answer func(http.ResponseWriter)
		status float64
	}{
		{"200 body is not JSON", jsonBody(200, "not json"), 200},
		{"200 body cut short", truncated(200, `{"id":`), 200},
		{"201 body is not JSON", jsonBody(201, "<html>"), 201},
		{"409 body cut short", truncated(409, `{"detail":"x"`), 409},
		{"404 body cut short", truncated(404, `{"detail":"x"`), 404},
		{"500 body is not a problem", jsonBody(500, "boom"), 500},
		{"204 with no body", jsonBody(204, ""), 204},
		{"418 problem", problemAnswer(418, "teapot", ""), 418},
		{"451 problem", problemAnswer(451, "withheld", ""), 451},
		{"599 not a status the client knows", jsonBody(599, "odd"), 599},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			table := map[string]func(http.ResponseWriter){"aa-1": tc.answer, "aa-2": jsonBody(200, taskJSON(2))}
			code, out, errs := runClose(t, &closeAnswers{answer: byRef(table)}, "aa-1", "aa-2", "--json")
			if errs != "" {
				t.Fatalf("stderr %q", errs)
			}
			got := closeEntries(t, out)
			if len(got) != 2 || got[0]["ok"] != false || got[0]["status"] != tc.status || got[0]["task"] != nil {
				t.Errorf("entry %v, want status %v", got[0], tc.status)
			}
			if got[1]["ok"] != true || got[1]["status"] != float64(200) {
				t.Errorf("next entry %v", got[1])
			}
			textCode, _, _ := runClose(t, &closeAnswers{answer: byRef(table)}, "aa-1", "aa-2")
			if textCode != code {
				t.Errorf("text exit %d, json exit %d", textCode, code)
			}
		})
	}
}

// TestSeveralCloseJSONStatusAfterAResend pins the status of a ref whose first
// answer was a 502: the one of the resend's answer, and the 502 when the resend
// got none.
func TestSeveralCloseJSONStatusAfterAResend(t *testing.T) {
	drop := func(w http.ResponseWriter) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}
	cases := []struct {
		name   string
		second func(http.ResponseWriter)
		status float64
	}{
		{"resend body is not JSON", jsonBody(200, "no"), 200},
		{"resend body cut short", truncated(200, `{"id"`), 200},
		{"resend is refused", problemAnswer(409, "closed", ""), 409},
		{"resend gets no answer", drop, 502},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			answer := func(ref string, n int, w http.ResponseWriter, _ *http.Request) {
				if ref == "aa-1" && n == 0 {
					jsonBody(502, "bad gateway")(w)
					return
				}
				if ref == "aa-1" {
					tc.second(w)
					return
				}
				_, _ = w.Write([]byte(taskJSON(2)))
			}
			c := &closeAnswers{answer: answer}
			_, out, _ := runClose(t, c, "aa-1", "aa-2", "--json")
			got := closeEntries(t, out)
			if got[0]["ok"] != false || got[0]["status"] != tc.status {
				t.Errorf("entry %v, want status %v", got[0], tc.status)
			}
			if c.paths[0] != "aa-1" || c.paths[1] != "aa-1" || c.paths[len(c.paths)-1] != "aa-2" {
				t.Errorf("requests %v, want aa-1 sent again before aa-2", c.paths)
			}
		})
	}
}

// TestSeveralCloseJSONNoAnswerStaysStatusZero pins that a ref no answer came
// for, even after a resend, has status 0.
func TestSeveralCloseJSONNoAnswerStaysStatusZero(t *testing.T) {
	answer := func(ref string, _ int, w http.ResponseWriter, _ *http.Request) {
		if ref == "aa-1" {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		_, _ = w.Write([]byte(taskJSON(2)))
	}
	_, out, _ := runClose(t, &closeAnswers{answer: answer}, "aa-1", "aa-2", "--json")
	if got := closeEntries(t, out); got[0]["status"] != float64(0) || got[1]["status"] != float64(200) {
		t.Errorf("entries %v", got)
	}
}

// TestSeveralCloseJSONSuccessStatusIsTheAnswerReceived pins that a closed
// ref's entry reports the 2xx status that actually came, not a fixed 200: on a
// first answer and on the resend after a 502, 503 or 504, with the task
// document kept and the text run exiting the same.
func TestSeveralCloseJSONSuccessStatusIsTheAnswerReceived(t *testing.T) {
	cases := []struct {
		name   string
		first  int
		second int
		status float64
	}{
		{"202 at once", 202, 0, 202},
		{"201 at once", 201, 0, 201},
		{"203 at once", 203, 0, 203},
		{"200 at once", 200, 0, 200},
		{"203 after a 503", 503, 203, 203},
		{"202 after a 502", 502, 202, 202},
		{"201 after a 504", 504, 201, 201},
		{"200 after a 503", 503, 200, 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			answer := func(ref string, n int, w http.ResponseWriter, _ *http.Request) {
				if ref == "aa-1" && n == 0 && tc.second != 0 {
					jsonBody(tc.first, "busy")(w)
					return
				}
				if ref == "aa-1" {
					jsonBody(lastAnswered(tc.first, tc.second), taskJSON(1))(w)
					return
				}
				_, _ = w.Write([]byte(taskJSON(2)))
			}
			c := &closeAnswers{answer: answer}
			code, out, errs := runClose(t, c, "aa-1", "aa-2", "--json")
			if code != ExitOK || errs != "" {
				t.Fatalf("exit %d, stderr %q", code, errs)
			}
			got := closeEntries(t, out)
			if len(got) != 2 || got[0]["ok"] != true || got[0]["status"] != tc.status || got[0]["task"] == nil {
				t.Errorf("entry %v, want ok with status %v and the task", got[0], tc.status)
			}
			if got[1]["ok"] != true || got[1]["status"] != float64(200) {
				t.Errorf("next entry %v", got[1])
			}
			wantSent := 2
			if tc.second != 0 {
				wantSent = 3
			}
			if len(c.paths) != wantSent {
				t.Errorf("requests %v, want %d", c.paths, wantSent)
			}
			textCode, text, _ := runClose(t, &closeAnswers{answer: answer}, "aa-1", "aa-2")
			if textCode != code || !strings.Contains(text, "ok aa-1 closed (completed)") {
				t.Errorf("text exit %d (json %d), stdout %q", textCode, code, text)
			}
		})
	}
}

// TestSeveralCloseJSONStatusIsTheLastAnswerOfTwo pins the status of a ref
// answered 503 then refused, or 504 then given an unreadable 2xx: the second
// answer's, never the first's.
func TestSeveralCloseJSONStatusIsTheLastAnswerOfTwo(t *testing.T) {
	cases := []struct {
		name   string
		first  int
		second func(http.ResponseWriter)
		status float64
	}{
		{"503 then 409", 503, problemAnswer(409, "already closed", ""), 409},
		{"504 then 202 not JSON", 504, jsonBody(202, "<html>"), 202},
		{"503 then 503", 503, jsonBody(503, "busy"), 503},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			answer := func(ref string, n int, w http.ResponseWriter, _ *http.Request) {
				if ref == "aa-1" && n == 0 {
					jsonBody(tc.first, "busy")(w)
					return
				}
				if ref == "aa-1" {
					tc.second(w)
					return
				}
				_, _ = w.Write([]byte(taskJSON(2)))
			}
			_, out, _ := runClose(t, &closeAnswers{answer: answer}, "aa-1", "aa-2", "--json")
			if got := closeEntries(t, out); got[0]["ok"] != false || got[0]["status"] != tc.status {
				t.Errorf("entry %v, want status %v", got[0], tc.status)
			}
		})
	}
}

func TestLastAnswered(t *testing.T) {
	for _, tc := range []struct{ first, second, want int }{
		{0, 0, 0}, {502, 0, 502}, {0, 201, 201}, {503, 202, 202}, {504, 409, 409},
	} {
		if got := lastAnswered(tc.first, tc.second); got != tc.want {
			t.Errorf("lastAnswered(%d, %d) = %d, want %d", tc.first, tc.second, got, tc.want)
		}
	}
}

func redirect(status int, location string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Location", location)
		w.WriteHeader(status)
	}
}

// TestSeveralCloseJSONStatusIsTheLastAnswerThroughRedirects pins that a
// redirect the client follows (its policy as it stands) reports the status of
// the Response it ends on: a refusal's or a success's, never the redirect's.
// A send's first request is the one without a Referer (the client sets one on
// every redirect).
func TestSeveralCloseJSONStatusIsTheLastAnswerThroughRedirects(t *testing.T) {
	drop := func(w http.ResponseWriter) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}
	cases := []struct {
		name          string
		first, resend func(http.ResponseWriter)
		ok            bool
		status        float64
	}{
		{"307 followed to a 409", redirect(307, "/api/v1/tasks/zz-9/close"), nil, false, 409},
		{"308 followed to a 202", redirect(308, "/api/v1/tasks/zz-8/close"), nil, true, 202},
		{"503 resent and followed to a 409", jsonBody(503, "busy"), redirect(307, "/api/v1/tasks/zz-9/close"), false, 409},
		{"503 resent into no answer", jsonBody(503, "busy"), drop, false, 503},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sends := 0
			answer := func(ref string, _ int, w http.ResponseWriter, r *http.Request) {
				switch ref {
				case "zz-9":
					problemAnswer(409, "already closed", "")(w)
				case "zz-8":
					jsonBody(202, taskJSON(1))(w)
				case "aa-1":
					if r.Header.Get("Referer") == "" {
						sends++
					}
					if sends > 1 {
						tc.resend(w)
						return
					}
					tc.first(w)
				default:
					_, _ = w.Write([]byte(taskJSON(2)))
				}
			}
			code, out, errs := runClose(t, &closeAnswers{answer: answer}, "aa-1", "aa-2", "--json")
			if errs != "" {
				t.Fatalf("stderr %q", errs)
			}
			got := closeEntries(t, out)
			if len(got) != 2 || got[0]["ok"] != tc.ok || got[0]["status"] != tc.status {
				t.Errorf("entry %v, want ok %v status %v", got[0], tc.ok, tc.status)
			}
			if got[1]["ok"] != true || got[1]["status"] != float64(200) {
				t.Errorf("next entry %v", got[1])
			}
			sends = 0
			textCode, _, _ := runClose(t, &closeAnswers{answer: answer}, "aa-1", "aa-2")
			if textCode != code {
				t.Errorf("text exit %d, json exit %d", textCode, code)
			}
		})
	}
}

// tripFunc is a RoundTripper the test writes: it hands the client exactly the
// Response (or the error) it returns.
type tripFunc func(*http.Request) (*http.Response, error)

func (f tripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// answerOf is a Response with status and body, as a transport returns it.
func answerOf(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

// failingBody is a body whose read fails after the status came.
type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("connection reset") }
func (failingBody) Close() error             { return nil }

// TestSendStatusIsTheStatusCodeOfTheResponseTheClientReturned pins rule 1 of
// the status field at the client: send reports resp.StatusCode of the last
// *http.Response the HTTP client handed back (whatever the number, and
// whether or not its body could be read), the first attempt's when the resend
// got none, and 0 when no attempt got one. The resend carries the same key.
func TestSendStatusIsTheStatusCodeOfTheResponseTheClientReturned(t *testing.T) {
	noRetryPause(t)
	refused := errors.New("dial tcp: connection refused")
	cases := []struct {
		name    string
		answers []func() (*http.Response, error)
		status  int
		ok      bool
	}{
		{"200 with a task", []func() (*http.Response, error){func() (*http.Response, error) { return answerOf(200, taskJSON(1)), nil }}, 200, true},
		{"299 with a task", []func() (*http.Response, error){func() (*http.Response, error) { return answerOf(299, taskJSON(1)), nil }}, 299, true},
		{"422 refusal", []func() (*http.Response, error){func() (*http.Response, error) { return answerOf(422, `{"detail":"no"}`), nil }}, 422, false},
		{"999 refusal", []func() (*http.Response, error){func() (*http.Response, error) { return answerOf(999, "?"), nil }}, 999, false},
		{"201 whose body cannot be read", []func() (*http.Response, error){func() (*http.Response, error) {
			return &http.Response{StatusCode: 201, Header: http.Header{}, Body: failingBody{}}, nil
		}}, 201, false},
		{"refused", []func() (*http.Response, error){
			func() (*http.Response, error) { return nil, refused },
			func() (*http.Response, error) { return nil, refused },
		}, 0, false},
		{"refused then 202", []func() (*http.Response, error){
			func() (*http.Response, error) { return nil, refused },
			func() (*http.Response, error) { return answerOf(202, taskJSON(1)), nil },
		}, 202, true},
		{"503 then 418", []func() (*http.Response, error){
			func() (*http.Response, error) { return answerOf(503, "busy"), nil },
			func() (*http.Response, error) { return answerOf(418, `{"detail":"teapot"}`), nil },
		}, 418, false},
		{"504 then refused", []func() (*http.Response, error){
			func() (*http.Response, error) { return answerOf(504, "late"), nil },
			func() (*http.Response, error) { return nil, refused },
		}, 504, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var keys []string
			trip := tripFunc(func(r *http.Request) (*http.Response, error) {
				keys = append(keys, r.Header.Get("Idempotency-Key"))
				if len(keys) > len(tc.answers) {
					t.Fatalf("request %d, want at most %d", len(keys), len(tc.answers))
				}
				return tc.answers[len(keys)-1]()
			})
			c := &client{base: "http://board.test", key: "k", http: &http.Client{Transport: trip}}
			var raw json.RawMessage
			status, err := c.send(context.Background(), "POST", "/api/v1/tasks/aa-1/close", nil, map[string]any{}, &raw)
			if status != tc.status || (err == nil) != tc.ok {
				t.Errorf("status %d err %v, want status %d ok %v", status, err, tc.status, tc.ok)
			}
			if len(keys) != len(tc.answers) {
				t.Errorf("%d requests, want %d", len(keys), len(tc.answers))
			}
			if keys[0] == "" || (len(keys) == 2 && keys[1] != keys[0]) {
				t.Errorf("keys %q, want one key, the same on the resend", keys)
			}
		})
	}
}

// h2OnlyBoard is a board that speaks only HTTP/2 without TLS: the client's
// HTTP/1.1 request is not one it answers.
func h2OnlyBoard(t *testing.T) (*closeAnswers, string) {
	t.Helper()
	c := &closeAnswers{answer: byRef(nil)}
	srv := httptest.NewUnstartedServer(c)
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetUnencryptedHTTP2(true)
	srv.Start()
	t.Cleanup(srv.Close)
	return c, srv.URL
}

// One ref, alone or left by the fold of several, is the command it was before
// several refs were allowed: against an endpoint that answers only HTTP/2 its
// client gets no answer, and its text, its --json and its exit are those of any
// request that got none (the hint kept, nothing on stdout, exit 1).
func TestOneRefCloseAgainstAnHTTP2OnlyEndpointKeepsItsHintInBothModes(t *testing.T) {
	noRetryPause(t)
	c, base := h2OnlyBoard(t)
	want := "server unreachable at " + base + " → check VH_URL and that vh serve is running\n"
	cases := [][]string{
		{"vf-1"},
		{"vf-1", "--json"},
		{"vf-1", "VF-1"},
		{"vf-1", "VF-1", "--json"},
		{"VF-1", "vf-1", "Vf-1", "--resolution", "dropped"},
		{"vf-1", "Vf-1", "--json", "--resolution", "dropped"},
	}
	for _, args := range cases {
		code, out, errs := runEnv(noAnswerEnv(base), append([]string{"task", "close"}, args...)...)
		if code != ExitError || out != "" || errs != want {
			t.Errorf("%v: got %d stdout %q stderr %q, want exit 1, no stdout, stderr %q", args, code, out, errs, want)
		}
	}
	if len(c.paths) != 0 {
		t.Errorf("the HTTP/2-only board served %v, want nothing: the client speaks HTTP/1.1", c.paths)
	}
}

// Several refs against the same endpoint report each without an answer; a
// fold to one ref is not that: the line of the single command stays.
func TestSeveralCloseAgainstAnHTTP2OnlyEndpointStaysPerRefAndFoldedOneDoesNot(t *testing.T) {
	noRetryPause(t)
	_, base := h2OnlyBoard(t)
	detail := "server unreachable at " + base
	code, out, errs := runEnv(noAnswerEnv(base), "task", "close", "vf-1", "vf-2")
	want := "error vf-1: " + detail + "\nerror vf-2: " + detail + "\nerror: 2 of 2 not closed: vf-1, vf-2\n"
	if code != ExitError || out != "" || errs != want {
		t.Errorf("text: got %d stdout %q stderr %q, want stderr %q", code, out, errs, want)
	}
	code, out, errs = runEnv(noAnswerEnv(base), "task", "close", "vf-1", "vf-2", "--json")
	entries := closeEntries(t, out)
	if code != ExitError || errs != "" || len(entries) != 2 {
		t.Fatalf("json: got %d stdout %q stderr %q", code, out, errs)
	}
	for i, e := range entries {
		w := map[string]any{"ref": []string{"vf-1", "vf-2"}[i], "ok": false, "status": float64(0), "error": detail}
		if !maps.Equal(e, w) {
			t.Errorf("json entry %d = %v, want %v", i, e, w)
		}
	}
}
