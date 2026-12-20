package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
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
		return closeSeveral(refs, body.(map[string]any), who, stdout, stderr, env)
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

// closeRefPattern is the grammar of a task ref on input (SPEC §8.2): the short
// ref `<initiative-slug>-<n>`, or the 26 characters of its ULID.
var closeRefPattern = regexp.MustCompile(`^(?:[A-Za-z0-9][A-Za-z0-9-]*-[0-9]+|[0-9A-Za-z]{26})$`)

// closeSeveral closes two or more refs, one request each in the order given.
// Every ref is checked against the grammar before the first request; a
// malformed one is a usage error naming it and closes nothing. A failed ref
// does not stop the ones after it: stdout has an ok line per closed ref, stderr
// an error line per failed one and, last, a summary naming them.
func closeSeveral(refs []string, body map[string]any, who string, stdout, stderr io.Writer, env Env) int {
	for _, r := range refs {
		if !closeRefPattern.MatchString(r) {
			_, _ = fmt.Fprintf(stderr, "vh: %q: not a task ref: want <initiative>-<n> or a ULID\n", r)
			return ExitUsage
		}
	}
	c, err := newClient(env)
	if err != nil {
		return report(stderr, err)
	}
	c.onBehalf = who
	ctx, stop := clientContext()
	defer stop()
	var failed []string
	var codes []int
	for _, ref := range refs {
		var raw json.RawMessage
		err := c.do(ctx, "POST", "/api/v1/tasks/"+url.PathEscape(ref)+"/close", nil, body, &raw)
		if err == nil {
			_, _ = fmt.Fprintf(stdout, "ok %s closed (%s)\n", ref, body["resolution"])
			continue
		}
		err = transitionFailure(err, "close", ref)
		_, _ = fmt.Fprintf(stderr, "error %s: %s\n", ref, err.Error())
		failed = append(failed, ref)
		codes = append(codes, failureExit(err))
	}
	if len(failed) == 0 {
		return ExitOK
	}
	_, _ = fmt.Fprintf(stderr, "error: %d of %d not closed: %s\n", len(failed), len(refs), strings.Join(failed, ", "))
	return commonExit(codes)
}

// failureExit is the exit code a failed ref would give alone.
func failureExit(err error) int {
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
