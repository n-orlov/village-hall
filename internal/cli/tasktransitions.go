package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/n-orlov/village-hall/internal/domain"
)

// resolutions are the four ways a task closes; completed is the default.
var resolutions = []string{"completed", "dropped", "superseded", "duplicate"}

// operatorActor is the one actor `vh task close --for` names.
const operatorActor = "operator"

// transitionVerbs is the word the `ok` line ends with, by command.
var transitionVerbs = map[string]string{"done": "done", "reopen": "reopened", "close": "closed"}

// transitionFlags is the flag table of a transition command.
func transitionFlags(cmd string) []flagSpec {
	switch cmd {
	case "done":
		return taskDoneFlags
	case "reopen":
		return taskReopenFlags
	default:
		return taskCloseFlags
	}
}

// transitionBody is the request body of a transition and the --for actor of a
// close: close and done carry flags, the other moves send no body.
func transitionBody(cmd string, p parsedArgs) (any, string, error) {
	switch cmd {
	case "close":
		return closeBody(p)
	case "done":
		return doneBody(p), "", nil
	}
	return nil, "", nil
}

// closeBody reads --resolution (default completed) and --for. A resolution
// outside the four, or a --for other than operator, is an error worded for the
// flag.
func closeBody(p parsedArgs) (map[string]any, string, error) {
	res := last(p.values["--resolution"])
	if res == "" {
		res = "completed"
	}
	if !slices.Contains(resolutions, res) {
		return nil, "", fmt.Errorf("--resolution: invalid resolution %q: want completed, dropped, superseded or duplicate", res)
	}
	who := last(p.values["--for"])
	if who != "" && who != operatorActor {
		return nil, "", fmt.Errorf("--for: invalid actor %q: want operator", who)
	}
	return map[string]any{"resolution": res}, who, nil
}

// taskTransition runs `vh task done|reopen|close <ref>`.
func taskTransition(cmd string, args []string, stdout, stderr io.Writer, env Env) int {
	p, ok := parseArgs(args, transitionFlags(cmd))
	if !ok || !transitionArity(cmd, len(p.pos)) {
		return usageLine(stderr, TaskUsage)
	}
	body, who, err := transitionBody(cmd, p)
	if err != nil {
		return badFlagValue(stderr, err)
	}
	if refs := closeRefs(cmd, p.pos); len(refs) > 1 {
		return closeSeveral(refs, body.(map[string]any), who, p.has("--json"), stdout, stderr, env)
	}
	c, err := newClient(env)
	if err != nil {
		return report(stderr, err)
	}
	c.onBehalf = who
	ctx, stop := clientContext()
	defer stop()
	ref := p.pos[0]
	var raw json.RawMessage
	if err := c.do(ctx, "POST", "/api/v1/tasks/"+url.PathEscape(ref)+"/"+cmd, nil, body, &raw); err != nil {
		return report(stderr, transitionFailure(err, cmd, ref))
	}
	return printTaskWrite(p, raw, transitionVerbs[cmd], stdout, stderr)
}

// transitionFailure words the next action of a refused transition: an unknown
// task exits 4 with task ls, a status that does not allow the move exits 6
// with task show.
func transitionFailure(err error, cmd, ref string) error {
	var ae *apiError
	if !errors.As(err, &ae) {
		return err
	}
	switch ae.Status {
	case http.StatusNotFound:
		return withNext(err, ae.Status, "vh task ls")
	case http.StatusConflict:
		if cmd == "done" && strings.HasPrefix(ae.Next, "wait for L") {
			return conflictError(ae, ae.Next)
		}
		return conflictError(ae, "vh task show "+ref)
	}
	return err
}

// transitionArity is whether a transition takes that many positional arguments:
// the ref (for close, one or more), and for done an optional outcome after it.
func transitionArity(cmd string, n int) bool {
	return n == 1 || (cmd == "close" && n > 1) || (cmd == "done" && n == 2)
}

// doneBody is the POST body of task done: the outcome when one is given and
// force when --force is. Neither given sends no body.
func doneBody(p parsedArgs) map[string]any {
	body := map[string]any{}
	if len(p.pos) == 2 {
		body["outcome"] = p.pos[1]
	}
	if p.has("--force") {
		body["force"] = true
	}
	if len(body) == 0 {
		return nil
	}
	return body
}

// closeRefs is the refs a close names once equal ones are folded; other
// transitions name one ref and get none here.
func closeRefs(cmd string, pos []string) []string {
	if cmd != "close" {
		return nil
	}
	return dedupeRefs(pos)
}

// dedupeRefs folds refs equal ignoring letter case into the first of them and
// keeps the order given. A short ref and a ULID of one task stay two refs.
func dedupeRefs(refs []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		k := strings.ToLower(r)
		if !seen[k] {
			seen[k] = true
			out = append(out, r)
		}
	}
	return out
}

// closeSeveral closes two or more refs, one request each in the order given.
// Every ref is checked against the ref grammar of SPEC §8.2 (the board's own
// domain.ParseTaskRef) before the first request; a
// malformed one is a usage error naming it and closes nothing. A failed ref
// does not stop the ones after it: stdout has an ok line per closed ref, stderr
// an error line per failed one and, last, a summary naming them.
func closeSeveral(refs []string, body map[string]any, who string, asJSON bool, stdout, stderr io.Writer, env Env) int {
	if bad, ok := firstMalformedRef(refs); ok {
		_, _ = fmt.Fprintf(stderr, "vh: %q: not a task ref: want <initiative>-<n> or a ULID\n", bad)
		return ExitUsage
	}
	c, cerr := newActingClient(env, who)
	ctx, stop := clientContext()
	defer stop()
	var failed []string
	var codes []int
	var entries []closeEntry
	for _, ref := range refs {
		status, raw, err := closeOne(ctx, c, cerr, ref, body)
		if err != nil {
			failed = append(failed, ref)
			codes = append(codes, failureExit(err))
		}
		entries = append(entries, closeResult(ref, status, raw, err))
		if !asJSON {
			printCloseLine(ref, body["resolution"], err, stdout, stderr)
		}
	}
	if asJSON {
		out, _ := json.Marshal(entries)
		_, _ = fmt.Fprintln(stdout, string(out))
		return commonExit(codes)
	}
	if len(failed) == 0 {
		return ExitOK
	}
	_, _ = fmt.Fprintf(stderr, "error: %d of %d not closed: %s\n", len(failed), len(refs), strings.Join(failed, ", "))
	return commonExit(codes)
}

// newActingClient is newClient with the actor a --for names set on it.
func newActingClient(env Env, who string) (*client, error) {
	c, err := newClient(env)
	if err == nil {
		c.onBehalf = who
	}
	return c, err
}

// firstMalformedRef is the first ref that is not a task ref, and whether there
// is one.
func firstMalformedRef(refs []string) (string, bool) {
	for _, r := range refs {
		if _, err := domain.ParseTaskRef(r); err != nil {
			return r, true
		}
	}
	return "", false
}

// closeOne closes one ref of a batch: the HTTP status of the answer (0 when
// none), the raw body and the failure worded for a ref among several. cerr is
// the failure of making the client, which every ref of the batch then shares.
func closeOne(ctx context.Context, c *client, cerr error, ref string, body map[string]any) (int, json.RawMessage, error) {
	if cerr != nil {
		return 0, nil, commandWideFailure(cerr)
	}
	var raw json.RawMessage
	status, err := c.send(ctx, "POST", "/api/v1/tasks/"+url.PathEscape(ref)+"/close", nil, body, &raw)
	if err != nil {
		err = severalFailure(err, transitionFailure(err, "close", ref))
	}
	return status, raw, err
}

// commandWideFailure is the failure every ref of a batch has when no client
// can be made (the key or the address is not set): it has no answer and so no
// next, and exits as the same failure does for one ref alone (the key: 5, the
// address: 1).
func commandWideFailure(err error) error {
	var ae *apiError
	if errors.As(err, &ae) {
		return &noAnswer{detail: ae.Detail, exit: ae.exitCode()}
	}
	var hint *hintError
	if errors.As(err, &hint) {
		return &noAnswer{detail: hint.Detail, exit: ExitError}
	}
	return &noAnswer{detail: err.Error(), exit: ExitError}
}

// noAnswer is a failure of one ref that no server answer came with, and the
// exit code it gives alone.
type noAnswer struct {
	detail string
	exit   int
}

func (e *noAnswer) Error() string { return e.detail }

// severalFailure is the failure of one ref among several: the exit code the
// ref would give alone (the one of worded, as for a single ref), and a next
// action only when the server's answer carried one. The command the CLI words
// for it (task show, task ls, the key check) is kept in that case; an answer
// without a next gets none, in the text line and in the JSON entry alike,
// instead of one the CLI made up. A failure with no answer at all (the server
// not reached, VH_URL not an address) is no answer carrying a next: it keeps
// its detail and drops the CLI's hint.
func severalFailure(answer, worded error) error {
	var hint *hintError
	if errors.As(worded, &hint) {
		return errors.New(hint.Detail)
	}
	var got, ae *apiError
	if !errors.As(answer, &got) || !errors.As(worded, &ae) || got.Served != "" || ae.Next == "" {
		return worded
	}
	return &apiError{Status: ae.Status, Detail: ae.Detail, Exit: ae.exitCode(), ExpiredAt: ae.ExpiredAt}
}

// closeEntry is one element of the --json array of a several-ref close: the
// ref, whether it closed, the HTTP status of the answer (0 when none came), the
// task document when closed, and the error and next of a refusal.
type closeEntry struct {
	Ref    string          `json:"ref"`
	OK     bool            `json:"ok"`
	Status int             `json:"status"`
	Task   json.RawMessage `json:"task,omitempty"`
	Error  string          `json:"error,omitempty"`
	Next   string          `json:"next,omitempty"`
}

// closeResult is the entry of one ref: its status is the HTTP status of the
// last answer received for it (send's), whether a success or not and whatever
// its body, and 0 when no answer came; then the task document when err is nil,
// else the detail and next of the refusal (a failure that is not an API answer
// has no next).
func closeResult(ref string, status int, raw json.RawMessage, err error) closeEntry {
	if err == nil {
		return closeEntry{Ref: ref, OK: true, Status: status, Task: raw}
	}
	var ae *apiError
	if errors.As(err, &ae) {
		return closeEntry{Ref: ref, Status: status, Error: ae.Detail, Next: ae.Next}
	}
	return closeEntry{Ref: ref, Status: status, Error: err.Error()}
}

// printCloseLine writes the text line of one ref: ok on stdout, error on stderr.
func printCloseLine(ref string, resolution any, err error, stdout, stderr io.Writer) {
	if err == nil {
		_, _ = fmt.Fprintf(stdout, "ok %s closed (%s)\n", ref, resolution)
		return
	}
	_, _ = fmt.Fprintf(stderr, "error %s: %s\n", ref, err.Error())
}

// failureExit is the exit code a failed ref would give alone.
func failureExit(err error) int {
	var na *noAnswer
	if errors.As(err, &na) {
		return na.exit
	}
	var ae *apiError
	if errors.As(err, &ae) {
		return ae.exitCode()
	}
	return ExitError
}

// commonExit is the exit code of a batch whose failures gave these codes: 0
// when none failed, the code they all share, and 1 when they differ.
func commonExit(codes []int) int {
	if len(codes) == 0 {
		return ExitOK
	}
	for _, c := range codes[1:] {
		if c != codes[0] {
			return ExitError
		}
	}
	return codes[0]
}
