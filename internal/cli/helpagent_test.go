package cli

import (
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/help-agent.golden from the embedded protocol text")

const goldenPath = "testdata/help-agent.golden"

func TestHelpAgentPrintsTheEmbeddedProtocolAndMatchesTheGolden(t *testing.T) {
	code, out, errs := runEnv(envWith(nil), "help", "agent")
	if code != ExitOK || errs != "" {
		t.Fatalf("got %d %q", code, errs)
	}
	if !strings.HasPrefix(out, "vh protocol v8\n") {
		t.Fatalf("the text is not headed vh protocol v8: %q", firstLine(out))
	}
	if *update {
		if err := os.WriteFile(goldenPath, []byte(out), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	if out != string(want) {
		t.Fatalf("the text differs from %s: review the change, bump the version in the header when an agent would have to behave differently, then run go test -update\n--- got\n%s", goldenPath, out)
	}
}

func firstLine(s string) string { l, _, _ := strings.Cut(s, "\n"); return l }

func TestHelpAgentTextFitsTheLineBudget(t *testing.T) {
	lines := strings.Split(strings.TrimSuffix(ProtocolText(), "\n"), "\n")
	if len(lines) > 65 {
		t.Errorf("the text has %d lines, the budget is 65", len(lines))
	}
	for i, l := range lines {
		if n := len([]rune(l)); n > 100 {
			t.Errorf("line %d has %d columns, the budget is 100: %q", i+1, n, l)
		}
	}
}

func TestHelpAgentTextCoversIdentityWhoamiAndInitiatives(t *testing.T) {
	text := ProtocolText()
	for _, want := range []string{"VH_URL", "VH_API_KEY", "VH_ACTOR", "VH_WAY_BACK", "`vh whoami`", "`vh init ls", "`vh task ls "} {
		if !strings.Contains(text, want) {
			t.Errorf("the text does not mention %s", want)
		}
	}
}

func TestHelpAgentTextCoversTasksLeasesConflictsAndClosing(t *testing.T) {
	text := ProtocolText()
	for _, want := range []string{"`vh task done <ref>`", "`vh task reopen <ref>`", "`vh lease ack L5`", "`vh now --resources ", "CONFLICT", "exit 7", "`vh task close <ref> --for operator`", "never close"} {
		if !strings.Contains(text, want) {
			t.Errorf("the text does not mention %s", want)
		}
	}
}

func TestHelpAgentTextNamesTaskMoveAndReadyListing(t *testing.T) {
	text := ProtocolText()
	for _, want := range []string{
		"`vh task ls --ready`", "backlog order", "`vh task move <ref> --top`", "--bottom", "--before <ref>", "--after <ref>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the text does not mention %s", want)
		}
	}
}

func TestHelpAgentTextDescribesNotices(t *testing.T) {
	text := ProtocolText()
	for _, want := range []string{
		"NOTICES", "outage, freeze or reboot that affects others", "`vh start <task> \"<what, until>\" --notice`",
		"`vh ping` renews it while the situation holds", "`vh finish <task> \"<outcome>\"` ends it when over", "Read `notices` at check-in",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the text does not mention %s", want)
		}
	}
}

func TestHelpAgentTextNamesOnlyCommandsAndFlagsThisBuildHas(t *testing.T) {
	if p := UnknownReferences(ProtocolText(), Commands()); len(p) != 0 {
		t.Fatalf("the text names what does not exist: %v", p)
	}
	if len(commandSpan.FindAllString(ProtocolText(), -1)) < 5 {
		t.Fatal("the text names almost no command, so the check proves nothing")
	}
}

func TestUnknownReferencesFindsAnUnknownCommandAndAnUnknownFlag(t *testing.T) {
	text := "run `vh frobnicate <task>` or `vh init ls --nope` or `vh whoami` or `vh init ls --all`"
	got := UnknownReferences(text, Commands())
	if len(got) != 2 || !strings.Contains(got[0], `unknown command "vh frobnicate"`) || !strings.Contains(got[1], "unknown flag --nope") {
		t.Fatalf("got %v", got)
	}
}

func TestCommandsListsTheFlagsOfEachCommand(t *testing.T) {
	tree := Commands()
	if got := strings.Join(tree["help agent"], " "); got != "--version" {
		t.Errorf("help agent flags %q", got)
	}
	if got := strings.Join(tree["init ls"], " "); got != "--all --closed-within --json --limit --status --tag" {
		t.Errorf("init ls flags %q", got)
	}
	if _, ok := tree["whoami"]; !ok {
		t.Error("whoami is not in the tree")
	}
}

func TestProtocolVersionIsTheNumberInTheHeader(t *testing.T) {
	if v := ProtocolVersion(); v != 8 {
		t.Fatalf("version %d", v)
	}
	defer func(old string) { protocolText = old }(protocolText)
	for text, want := range map[string]int{"vh protocol v12\nx": 12, "protocol v1\n": -1, "board protocol v3\n": -1, "vh protocol v\n": -1, "": -1, "vh protocol v99999999999999999999\n": -1} {
		protocolText = text
		if got := ProtocolVersion(); got != want {
			t.Errorf("%q gave %d, want %d", text, got, want)
		}
	}
}

func TestHelpAgentVersionPrintsJustTheNumberAndRecordsNothing(t *testing.T) {
	f := &fakeBoard{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	code, out, errs := runEnv(f.env(srv), "help", "agent", "--version")
	if code != ExitOK || out != "8\n" || errs != "" || len(f.requests) != 0 {
		t.Fatalf("got %d %q %q with %d requests", code, out, errs, len(f.requests))
	}
}

func TestHelpAgentRecordsTheVersionAsRead(t *testing.T) {
	f := &fakeBoard{handler: func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"actor":"claude:test","protocol_seen":0}`))
	}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	code, out, errs := runEnv(f.env(srv), "help", "agent")
	if code != ExitOK || out != ProtocolText() || errs != "" {
		t.Fatalf("got %d %q", code, errs)
	}
	if len(f.requests) != 1 {
		t.Fatalf("%d requests, want 1", len(f.requests))
	}
	r := f.requests[0]
	if r.Method != http.MethodPut || r.URL.Path != "/api/v1/actors/me/protocol-seen" || f.bodies[0] != `{"version":8}` {
		t.Fatalf("request %s %s %q", r.Method, r.URL.Path, f.bodies[0])
	}
	if r.Header.Get("Board-Actor") != "claude:test" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer brd_") {
		t.Fatalf("headers %v", r.Header)
	}
}

func TestHelpAgentStillPrintsWhenTheServerCannotBeUsed(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	refused := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer refused.Close()
	for name, env := range map[string]Env{
		"unreachable": envWith(map[string]string{"BOARD_URL": url, "BOARD_API_KEY": "brd_x", "BOARD_ACTOR": "a"}),
		"no key":      envWith(map[string]string{"BOARD_URL": url}),
		"no url":      envWith(map[string]string{"BOARD_API_KEY": "brd_x"}),
		"key refused": envWith(map[string]string{"BOARD_URL": refused.URL, "BOARD_API_KEY": "brd_x", "BOARD_ACTOR": "a"}),
	} {
		code, out, errs := runEnv(env, "help", "agent")
		if code != ExitOK || out != ProtocolText() || errs != "" {
			t.Errorf("%s: got %d %q %q", name, code, out, errs)
		}
	}
}

func TestHelpUsageErrors(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"help", "other"}, {"help", "agent", "--bogus"}, {"help", "agent", "extra"}, {"help", "agent", "--version=1"}} {
		code, out, errs := runEnv(envWith(nil), args...)
		if code != ExitUsage || out != "" || errs != HelpAgentUsage+"\n" {
			t.Errorf("%v: got %d %q %q", args, code, out, errs)
		}
	}
}

func TestHelpAgentTextCoversAsksNotesAndAttention(t *testing.T) {
	text := ProtocolText()
	for _, want := range []string{"`vh block <task> ", "(--stop, the default)", "--poll 10m", "exit 0 answered", "3 still", "`vh answer ", "--relay", "`vh note ", "`vh catchup`", "`vh attention`", "`vh note show "} {
		if !strings.Contains(text, want) {
			t.Errorf("the text does not mention %s", want)
		}
	}
}

// v7 keeps everything v6 covers (SPEC §8.6): the output rule that a write
// confirms itself on one "ok" line, beside the error rule, and that a note
// records what happened (the notice-or-note point), survive every rewording
// made to fit the line budget. Both output rules are the single-item rules
// (§8.1), so the sentence holding them says it is about one item, and the arrow
// with the next action is there only when the error has a next action.
func TestHelpAgentTextKeepsTheV6OutputAndNoteRules(t *testing.T) {
	text := strings.Join(strings.Fields(ProtocolText()), " ")
	for _, want := range []string{
		"On one item, a write prints one line starting \"ok\" and an error is one line on stderr: do the next action after its arrow, if it has one.",
		"`vh note \"<summary>\" --task <ref> --body -` records what happened",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the text does not say %q", want)
		}
	}
}

// helpSentences is the protocol text split into sentences, whitespace folded.
func helpSentences() []string {
	text := strings.Join(strings.Fields(ProtocolText()), " ")
	var out []string
	for _, s := range strings.SplitAfter(text, ". ") {
		out = append(out, strings.TrimSpace(s))
	}
	return out
}

// The one-line write and error rules are the single-item rules (SPEC §8.1, §8.6):
// no sentence states either one unqualified, no sentence promises an arrow for
// an error with no next action, and the several-ref close says what
// it prints instead, with the summary line only when a ref failed and a repeated
// ref counted once. Both note aliases and the posting-path refusal of a one-word
// summary are named, all inside the 65-line, 100-column budget.
func TestHelpAgentTextQualifiesTheOutputRulesForSeveralRefsAndNamesBothNoteAliases(t *testing.T) {
	text := strings.Join(strings.Fields(ProtocolText()), " ")
	for _, want := range []string{
		"Several refs (`vh task close <ref> <ref> --for operator`; repeats count once) print `ok` per closed ref, " +
			"`error <ref>: ...` per failed one and, if any failed, `error: k of n not closed` last.",
		"`vh note ls` (or `list`) lists notes",
		"a one-word summary like ls is refused, not posted",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the text does not say %q", want)
		}
	}
	for _, s := range helpSentences() {
		low := strings.ToLower(s)
		if (strings.Contains(low, "prints one line") || strings.Contains(low, "is one line on stderr")) &&
			!strings.Contains(low, "on one item") {
			t.Errorf("a one-line rule is not limited to one item: %q", s)
		}
		if strings.Contains(s, "not closed`") && !strings.Contains(s, "if any failed") {
			t.Errorf("the summary line is not limited to a failure: %q", s)
		}
		if strings.Contains(low, "arrow") && !strings.Contains(low, "if it has one") {
			t.Errorf("the arrow is not limited to an error that has a next action: %q", s)
		}
	}
	if p := UnknownReferences(ProtocolText(), Commands()); len(p) != 0 {
		t.Errorf("the text names what does not exist: %v", p)
	}
	if n := strings.Count(ProtocolText(), "\n"); n > 65 {
		t.Errorf("%d lines, the budget is 65", n)
	}
	if !strings.HasPrefix(ProtocolText(), "vh protocol v8\n") {
		t.Error("the text is not headed v8")
	}
}

// What the guide says the close prints is what it prints: run against a board,
// several refs that all close print an ok line each and nothing on stderr (no
// summary), a repeated ref is closed once, a failure among them ends stderr with
// the summary, and refs that fold to one, like one ref that fails, follow the
// one-item rules: one ok line, or one stderr line, which ends with the arrow
// and the next action only when the answer has one.
func TestHelpAgentCloseOutputIsWhatTheTextSays(t *testing.T) {
	unknown := problemAnswer(404, "task aa-9 not found", "")
	lines := func(s string) []string { return strings.Split(strings.TrimSuffix(s, "\n"), "\n") }
	board := func() *closeAnswers {
		return &closeAnswers{answer: byRef(map[string]func(http.ResponseWriter){"aa-9": unknown})}
	}

	c := board()
	code, out, errs := runClose(t, c, "aa-1", "aa-2", "aa-3")
	if code != ExitOK || errs != "" || len(lines(out)) != 3 || !strings.HasPrefix(out, "ok aa-1 closed") {
		t.Errorf("all closed: %d %q %q", code, out, errs)
	}

	c = board()
	code, out, errs = runClose(t, c, "aa-1", "AA-1", "aa-2", "Aa-2")
	if code != ExitOK || errs != "" || out != "ok aa-1 closed (completed)\nok aa-2 closed (completed)\n" || len(c.paths) != 2 {
		t.Errorf("repeats: %d %q %q %v", code, out, errs, c.paths)
	}

	c = board()
	code, out, errs = runClose(t, c, "aa-1", "aa-9", "aa-2")
	el := lines(errs)
	if code != ExitNotFound || len(lines(out)) != 2 || len(el) != 2 || el[len(el)-1] != "error: 1 of 3 not closed: aa-9" {
		t.Errorf("one failed: %d %q %q", code, out, errs)
	}

	c = board()
	code, out, errs = runClose(t, c, "aa-1", "AA-1")
	if code != ExitOK || errs != "" || len(lines(out)) != 1 || !strings.HasPrefix(out, "ok") || len(c.paths) != 1 {
		t.Errorf("folded to one: %d %q %q", code, out, errs)
	}

	c = board()
	code, out, errs = runClose(t, c, "aa-9")
	if code != ExitNotFound || out != "" || len(lines(errs)) != 1 || !strings.Contains(errs, " → ") || strings.Contains(errs, "not closed") {
		t.Errorf("one ref failed: %d %q %q", code, out, errs)
	}

	// An error with no next action is one stderr line and no arrow; one with a
	// next action (the server's, or the one the CLI words itself) ends with the
	// arrow and that action. Refs that fold to one follow the same rule.
	for _, tc := range []struct {
		name   string
		answer func(http.ResponseWriter)
		args   []string
		code   int
		errs   string
	}{
		{"422 without next", problemAnswer(422, "closure policy refused this task", ""), []string{"aa-5"}, ExitError, "closure policy refused this task\n"},
		{"422 without next, folded", problemAnswer(422, "closure policy refused this task", ""), []string{"aa-5", "AA-5"}, ExitError, "closure policy refused this task\n"},
		{"400 without next", problemAnswer(400, "resolution is not allowed here", ""), []string{"aa-5"}, ExitError, "resolution is not allowed here\n"},
		{"500 without next, folded", problemAnswer(500, "boom", ""), []string{"aa-5", "aA-5"}, ExitError, "boom\n"},
		{"422 with next", problemAnswer(422, "closure policy refused this task", "vh task show aa-5"), []string{"aa-5"}, ExitError, "closure policy refused this task → vh task show aa-5\n"},
		{"409, the CLI's own next", problemAnswer(409, "task aa-5 is closed", ""), []string{"aa-5", "AA-5"}, ExitConflict, "task aa-5 is closed → vh task show aa-5\n"},
	} {
		c = &closeAnswers{answer: byRef(map[string]func(http.ResponseWriter){"aa-5": tc.answer})}
		code, out, errs = runClose(t, c, tc.args...)
		if code != tc.code || out != "" || errs != tc.errs {
			t.Errorf("%s: got %d %q %q, want %d \"\" %q", tc.name, code, out, errs, tc.code, tc.errs)
		}
	}
}

func TestHelpAgentTextIsWrittenAroundTheShortcutCommands(t *testing.T) {
	text := ProtocolText()
	for _, want := range []string{
		"`vh start <task> \"<intent>\" --res host-a --ttl 2h`", "`vh new <slug> \"<title>\" --start \"<intent>\"`",
		"`vh ping \"<progress>\"`", "`vh finish \"<outcome>\" --done`", "`vh block <task> \"<question>\"`", "`vh catchup`",
		"`vh now --resources host-a`", "`vh task reopen <ref>` first", "`vh task done --force` only when the operator says so",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the text does not mention %s", want)
		}
	}
	for _, gone := range []string{"BOARD_", "board protocol", "`vh lease start", "`vh notes "} {
		if strings.Contains(text, gone) {
			t.Errorf("the text still mentions %s", gone)
		}
	}
}

func TestHelpAgentTextHasTheSixCheckInPoints(t *testing.T) {
	text := ProtocolText()
	for _, want := range []string{
		"`vh now`", "start the task again if its lease ended or expired",
		"`vh task ls --q ", "`vh lease renew ", "--ttl", "An expired lease is the operator's cue to nudge you, the waiting agent",
		"`vh block ", "`vh finish \"paused: ", "paused:", "--notice", "not a series of", "`vh catchup --all`",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the text does not mention %s", want)
		}
	}
	if p := UnknownReferences(text, Commands()); len(p) != 0 {
		t.Errorf("the text names what does not exist: %v", p)
	}
}

func TestHelpAgentIsHeadedV8AndItsVersionIs8(t *testing.T) {
	if got := firstLine(ProtocolText()); got != "vh protocol v8" {
		t.Fatalf("header %q", got)
	}
	_, out, _ := runEnv(envWith(nil), "help", "agent", "--version")
	if out != "8\n" {
		t.Fatalf("--version printed %q", out)
	}
}

// The waiting guidance names the operator, not the agent, as the one who acts
// on an expired lease (SPEC §8.6 point 3), in the WAITING section, beside the
// renew command and its TTL.
func TestHelpAgentWaitingGuidanceMakesLeaseExpiryTheOperatorsCueToNudge(t *testing.T) {
	text := ProtocolText()
	_, rest, ok := strings.Cut(text, "WAITING AND ENDING A TURN\n")
	if !ok {
		t.Fatal("the text has no WAITING AND ENDING A TURN section")
	}
	section, _, _ := strings.Cut(rest, "\n\n")
	for _, want := range []string{
		"keep the lease, TTL = when you check back",
		"`vh lease renew <task> --ttl 30m --intent \"waiting on <what>\"`",
		"An expired lease is the operator's cue to nudge you, the waiting agent",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the waiting section does not say %q:\n%s", want, section)
		}
	}
	for _, wrong := range []string{"An expired lease nudges you", "nudges you"} {
		if strings.Contains(text, wrong) {
			t.Errorf("the text still says %q, which makes the lease nudge the agent", wrong)
		}
	}
	if strings.Count(text, "nudge") != 1 {
		t.Errorf("the text names the nudge %d times, want once", strings.Count(text, "nudge"))
	}
}

// Every line of the section keeps the width and line budgets after the
// operator's cue was added.
func TestHelpAgentWaitingSectionStaysInsideTheBudgets(t *testing.T) {
	lines := strings.Split(strings.TrimSuffix(ProtocolText(), "\n"), "\n")
	if len(lines) > 65 {
		t.Errorf("%d lines, budget 65", len(lines))
	}
	for i, l := range lines {
		if strings.Contains(l, "nudge") && len([]rune(l)) > 100 {
			t.Errorf("line %d is %d columns", i+1, len([]rune(l)))
		}
	}
}

// askingSection is the ASKING WELL section of the protocol text.
func askingSection(t *testing.T) string {
	t.Helper()
	_, rest, ok := strings.Cut(ProtocolText(), "ASKING WELL, with `vh block` or `vh ask`\n")
	if !ok {
		t.Fatal("the text has no ASKING WELL section")
	}
	section, _, _ := strings.Cut(rest, "CATCHUP, NOTES")
	return section
}

func TestHelpAgentTextTeachesTheFivePointsOfAskingWell(t *testing.T) {
	text := strings.Join(strings.Fields(askingSection(t)), " ")
	for _, want := range []string{
		"For a decision give 2 to 4 `--option`s, each with a one-line `--desc` naming its trade-off, and no \"Other\": the person can always write a note.",
		"`--recommend` the one you prefer, with the reason in its description; one only, unless `--multi`.",
		"`--multi` when options do not exclude each other.",
		"The question is one sentence; long context goes in `--details` as Markdown",
		"Read the picks and the note in the answer: a note can qualify or override the picks.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the section does not say %q:\n%s", want, text)
		}
	}
}

// The example is a command an agent can copy: run as it stands (the task put in
// for <task>), it raises one stop ask with both options described and one
// recommended.
func TestHelpAgentAskExampleRaisesTheAskItShows(t *testing.T) {
	_, rest, ok := strings.Cut(askingSection(t), "  `vh block <task> ")
	if !ok {
		t.Fatal("the section has no example")
	}
	example, _, ok := strings.Cut(rest, "`\n")
	if !ok {
		t.Fatal("the example is not closed")
	}
	if n := strings.Count(example, "\n"); n > 1 {
		t.Fatalf("the example is %d lines, at most two", n+1)
	}
	args := []string{"block", "aa-1"}
	for _, w := range regexp.MustCompile(`"[^"]*"|[^\s]+`).FindAllString(strings.ReplaceAll(example, "\\\n", " "), -1) {
		args = append(args, strings.Trim(w, `"`))
	}
	f := answering(201, `{"ref":"A1","task":"aa-1","state":"open"}`)
	srv := httptest.NewServer(f)
	defer srv.Close()
	if code, _, errs := runEnv(f.env(srv), args...); code != ExitOK || len(f.bodies) != 1 {
		t.Fatalf("%q: got %d %q with %d requests", args, code, errs, len(f.bodies))
	}
	for _, want := range []string{
		`"question":"Which cache?"`,
		`{"label":"redis","description":"cuts p95, our complaint; a new service","recommended":true}`,
		`{"label":"memory","description":"nothing to run; cold after each deploy"}`,
	} {
		if !strings.Contains(f.bodies[0], want) {
			t.Errorf("the request lacks %s: %s", want, f.bodies[0])
		}
	}
}
