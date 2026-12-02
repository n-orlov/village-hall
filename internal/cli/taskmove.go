package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// moveTarget reads the one place `vh task move` puts a task: the POST body and
// the words that follow "moved" in the ok line (to top, to bottom, before aa-1). No flag, two flags (the
// same one twice too) or a flag whose ref is empty or is itself a flag (--before --top) is not ok.
func moveTarget(p parsedArgs) (body map[string]any, place string, ok bool) {
	var named []string
	for _, name := range []string{"--top", "--bottom", "--before", "--after"} {
		for range p.count(name) {
			named = append(named, name)
		}
	}
	if len(named) != 1 {
		return nil, "", false
	}
	switch name := named[0]; name {
	case "--top":
		return map[string]any{"top": true}, "to top", true
	case "--bottom":
		return map[string]any{"bottom": true}, "to bottom", true
	default:
		anchor := last(p.values[name])
		if anchor == "" || strings.HasPrefix(anchor, "-") {
			return nil, "", false
		}
		key := strings.TrimPrefix(name, "--")
		return map[string]any{key: anchor}, key + " " + strings.ToLower(anchor), true
	}
}

// taskMove runs `vh task move <ref> --top|--bottom|--before <ref>|--after <ref>`.
func taskMove(args []string, stdout, stderr io.Writer, env Env) int {
	p, ok := parseArgs(args, taskMoveFlags)
	if !ok || len(p.pos) != 1 {
		return usageLine(stderr, TaskUsage)
	}
	body, place, ok := moveTarget(p)
	if !ok {
		return usageLine(stderr, TaskUsage)
	}
	c, err := newClient(env)
	if err != nil {
		return report(stderr, err)
	}
	ctx, stop := clientContext()
	defer stop()
	ref := p.pos[0]
	var raw json.RawMessage
	if err := c.do(ctx, "POST", "/api/v1/tasks/"+url.PathEscape(ref)+"/move", nil, body, &raw); err != nil {
		return report(stderr, moveFailure(err, ref))
	}
	return printTaskWrite(p, raw, "moved "+place, stdout, stderr)
}

// moveFailure words the next action of a refused move. The server's own next
// is the corrective guidance and is kept whenever the answer carries one, a
// 401 included (the shared client words a 401's next itself, so the server's
// is read from Served); only an answer without a next gets the CLI's: a 401
// names VH_API_KEY, an unknown task or anchor names task ls and a task that is
// not open, or of a closed initiative, names task show. A 409 keeps exit 6, a
// 404 exit 4 and a 401 exit 5 either way.
func moveFailure(err error, ref string) error {
	var ae *apiError
	if !errors.As(err, &ae) {
		return err
	}
	exit := 0
	if ae.Status == http.StatusConflict {
		exit = ExitConflict
	}
	if ae.Served != "" {
		return &apiError{Status: ae.Status, Detail: ae.Detail, Next: ae.Served, Exit: exit, Served: ae.Served}
	}
	switch ae.Status {
	case http.StatusNotFound:
		return withNext(err, ae.Status, "vh task ls")
	case http.StatusConflict:
		return conflictError(ae, "vh task show "+strings.ToLower(ref))
	}
	return err
}
