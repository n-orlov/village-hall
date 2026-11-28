package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// CatchupUsage is the single stderr line for a malformed `vh catchup`.
const CatchupUsage = "usage: vh catchup [--all] [--json]"

var catchupFlags = []flagSpec{{"--all", false}, {"--json", false}}

// catchupView is what POST /api/v1/catchup answers: the notes it acknowledged,
// how many more there are and the answers to my asks since the last catch-up.
type catchupView struct {
	Notes     []noteView `json:"notes"`
	NotesMore int        `json:"notes_more"`
	Answers   []askView  `json:"answers"`
}

// catchupCmd runs `vh catchup`: the notes after my notes cursor, acknowledged,
// and the answers to my asks since my previous catch-up, in one request. It
// prints the `vh notes` line of each note, then the `ask --poll` answer line of
// each answer, and nothing when there is nothing new.
func catchupCmd(args []string, stdout, stderr io.Writer, env Env) int {
	p, ok := parseArgs(args, catchupFlags)
	if !ok || len(p.pos) > 0 {
		return usageLine(stderr, CatchupUsage)
	}
	c, err := newClient(env)
	if err != nil {
		return report(stderr, err)
	}
	ctx, stop := clientContext()
	defer stop()
	body := map[string]any{}
	if p.has("--all") {
		body["all"] = true
	}
	var raw json.RawMessage
	if err := c.do(ctx, "POST", "/api/v1/catchup", nil, body, &raw); err != nil {
		return report(stderr, err)
	}
	var v catchupView
	if err := json.Unmarshal(raw, &v); err != nil {
		return report(stderr, err)
	}
	if p.has("--json") {
		_, _ = fmt.Fprintln(stdout, string(raw))
	} else {
		_, _ = fmt.Fprint(stdout, catchupText(v, nowFn(), p.has("--all")))
	}
	return ExitOK
}

// catchupText is one `vh notes` line for each note, then one `ok A<n> answered
// by <actor>: <answer>` line for each answer, then `+K more → vh catchup` (`vh
// catchup --all` when all was asked, so the next call reads the same way) when
// notes are left for the next call.
func catchupText(v catchupView, now time.Time, all bool) string {
	var b strings.Builder
	for _, line := range noteLines(v.Notes, now) {
		b.WriteString(line + "\n")
	}
	for _, a := range v.Answers {
		b.WriteString(pollLine(a) + "\n")
	}
	if v.NotesMore > 0 {
		next := "vh catchup"
		if all {
			next += " --all"
		}
		fmt.Fprintf(&b, "+%d more → %s\n", v.NotesMore, next)
	}
	return b.String()
}
