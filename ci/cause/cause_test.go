// Package cause tests ci/cause.sh, the tool the Jenkinsfile's report step runs
// to put one cause on a failed build's description (SPEC §15.4, docs/ci.md). The
// script runs on the agent with a POSIX shell, grep and awk only, so these tests
// run it the same way: with a PATH that holds those tools and nothing else (no
// go, no docker) and DOCKER_HOST naming a socket that does not exist.
package cause

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// script is ci/cause.sh, from this package's directory.
var script = filepath.Join("..", "cause.sh")

// bareEnv is an environment whose PATH holds only the tools ci/cause.sh may use,
// linked into a directory of their own, with no Docker reachable.
func bareEnv(t *testing.T) []string {
	t.Helper()
	bin := t.TempDir()
	for _, tool := range []string{"sh", "awk", "grep", "tr"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		if err := os.Symlink(p, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"PATH=" + bin, "DOCKER_HOST=unix://" + filepath.Join(bin, "no-docker.sock")}
}

// runScript runs ci/cause.sh with args in bareEnv and returns its exit status,
// stdout and stderr.
func runScript(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	cmd := exec.Command(sh, append([]string{script}, args...)...)
	cmd.Env = bareEnv(t)
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, out.String(), errb.String()
	case errors.As(err, &ee):
		return ee.ExitCode(), out.String(), errb.String()
	}
	t.Fatalf("ci/cause.sh: %v", err)
	return 0, "", ""
}

const timingHead = "| unit | result | attempt | node | queue (min) | run (min) | outcome |\n" +
	"|------|--------|---------|------|-------------|-----------|---------|\n"

func row(unit, result string, attempt int, outcome string) string {
	return "| " + unit + " | " + result + " | " + strconv.Itoa(attempt) + " | int21h-ws | 0.1 | 1.0 | " + outcome + " |\n"
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

const trustedFail = "load: trusted (max load1 3, over 4 samples, ceiling 12)\n" +
	"FAIL internal/server: 45 s of test time, over its budget of 40 s under trusted load (max load1 3)\n"

// fixtures: one failed build's records for each cause.
var fixtures = map[string]map[string]string{
	"test": {
		"distributed/timing.md": timingHead + row("Suite", "fail", 1, "fail:1") + row("Lint", "pass", 1, "pass"),
	},
	"timing": {
		"distributed/timing.md": timingHead + row("Suite", "pass", 1, "pass") + row("Quality", "fail", 1, "fail:3"),
		"pkgtime.txt":           trustedFail,
		"quality-gates-rc.txt":  "0\n",
	},
	"flaky": {
		"distributed/timing.md": timingHead + row("Suite", "pass", 1, "pass") + row("Quality", "pass", 1, "pass"),
		"flaky-go.txt":          "TestSomething\n",
	},
	"infra": {
		"distributed/timing.md": timingHead + row("E2E", "fail", 1, "infra:no-node") + row("E2E", "fail", 2, "infra:docker") +
			row("E2E", "fail", 3, "infra:agent-lost") + row("Lint", "pass", 1, "pass"),
	},
}

func derive(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		write(t, dir, name, text)
	}
	rc, out, errb := runScript(t, dir)
	if rc != 0 || errb != "" {
		t.Fatalf("ci/cause.sh: exit %d, stderr %q", rc, errb)
	}
	if out == "" {
		return ""
	}
	cause, ok := strings.CutPrefix(out, "cause: ")
	if !ok || strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
		t.Fatalf("ci/cause.sh printed %q, want one \"cause: <cause>\" line", out)
	}
	return strings.TrimSuffix(cause, "\n")
}

func TestCause(t *testing.T) {
	for _, want := range []string{"test", "timing", "flaky", "infra"} {
		t.Run(want, func(t *testing.T) {
			if got := derive(t, fixtures[want]); got != want {
				t.Fatalf("derived cause %q, want %q", got, want)
			}
		})
	}
}

// merge is the records of every fixture named, later names over earlier ones
// for a file two of them hold (distributed/timing.md is joined by the callers).
func merge(files ...map[string]string) map[string]string {
	m := map[string]string{}
	for _, f := range files {
		for k, v := range f {
			m[k] = v
		}
	}
	return m
}

// TestCauseNamesEveryCause: the line names every cause that applies, in the
// fixed order test, timing, flaky, infra joined by ", ", and a single cause
// prints as the one word. Each pair that can occur has its own fixture.
func TestCauseNamesEveryCause(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		// A listed divergence explains the Suite unit's failure; the Lint
		// unit's own command error is no list's.
		{"flaky with an independent command error", map[string]string{
			"distributed/timing.md":  timingHead + row("Suite", "fail", 1, "fail:1") + row("Lint", "fail", 1, "fail:2"),
			"leg-divergence.txt":     divergent,
			"unit-failure-suite.txt": suiteFailure("board/features :: TestFeatures", "board/features :: TestFeatures/A_booked_slot_clashes"),
		}, "test, flaky"},
		// The same pair inside the one unit: ci/suite.sh recorded the legs
		// disagreeing and, beside it, a report converter that failed, which
		// no list explains.
		{"flaky with a command error in the same unit", map[string]string{
			"distributed/timing.md":  timingHead + row("Suite", "fail", 1, "fail:1"),
			"leg-divergence.txt":     divergent,
			"unit-failure-suite.txt": suiteFailure("board/features :: TestFeatures", "board/features :: TestFeatures/A_booked_slot_clashes"),
			"suite-failures.txt":     "scenarios postgres\ndivergence\nerror: junit2allure on junit-go.xml\n",
		}, "test, flaky"},
		{"a timing failure with a flaky list", merge(fixtures["timing"], map[string]string{
			"flaky-go.txt": "TestSomething\n",
		}), "timing, flaky"},
		{"a command error with an infra ending", map[string]string{
			"distributed/timing.md": timingHead + row("Suite", "fail", 1, "fail:1") +
				row("E2E", "fail", 1, "infra:no-node") + row("E2E", "fail", 2, "infra:docker") + row("E2E", "fail", 3, "infra:agent-lost"),
		}, "test, infra"},
		{"the single test", fixtures["test"], "test"},
		{"the single timing", fixtures["timing"], "timing"},
		{"the single flaky", fixtures["flaky"], "flaky"},
		{"the single infra", fixtures["infra"], "infra"},
		{"all four, in order", merge(fixtures["timing"], map[string]string{
			"distributed/timing.md": timingHead + row("Lint", "fail", 1, "fail:2") + row("Quality", "fail", 1, "fail:3") +
				row("E2E", "fail", 1, "infra:no-node") + row("E2E", "fail", 2, "infra:docker") + row("E2E", "fail", 3, "infra:agent-lost"),
			"flaky-go.txt": "TestSomething\n",
		}), "test, timing, flaky, infra"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := derive(t, c.files); got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
}

// TestCauseReadsTheSuiteFailureRecord: the Suite unit's failure is the leg
// divergence's consequence only while every reason ci/suite.sh recorded is the
// divergence itself or a leg failing on named scenarios; any other reason is a
// command error, a test cause beside the flaky one.
func TestCauseReadsTheSuiteFailureRecord(t *testing.T) {
	base := map[string]string{
		"distributed/timing.md":  timingHead + row("Suite", "fail", 1, "fail:1"),
		"leg-divergence.txt":     divergent,
		"unit-failure-suite.txt": suiteFailure("board/features :: TestFeatures", "board/features :: TestFeatures/A_booked_slot_clashes"),
	}
	cases := map[string]struct {
		record string
		want   string
	}{
		"no record (older results)":            {"", "flaky"},
		"the divergence alone":                 {"divergence\n", "flaky"},
		"a leg's scenarios and the divergence": {"scenarios postgres\ndivergence\n", "flaky"},
		"an empty record":                      {"\n", "flaky"},
		"a converter error beside them":        {"scenarios postgres\ndivergence\nerror: junit2allure on junit-go.xml\n", "test, flaky"},
		"the Go package matrix beside them":    {"error: Go package matrix\ndivergence\n", "test, flaky"},
		"legcompare could not compare":         {"scenarios postgres\nerror: ci/legcompare exit 2\n", "test, flaky"},
		"a leg with no scenario location":      {"error: features/ on the postgres leg, no scenario location\ndivergence\n", "test, flaky"},
		"a scenarios line of no leg":           {"scenarios\ndivergence\n", "test, flaky"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			files := merge(base, map[string]string{})
			if c.record != "" {
				files["suite-failures.txt"] = c.record
			}
			if got := derive(t, files); got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
}

// perfFiles: a failed Perf unit whose perf.json ci/perf/judge wrote with
// timing_breach as given (true: it failed under trusted load on measured latency
// or throughput breaches alone), the unit ending on the judge's budget status 3.
func perfFiles(timingBreach string) map[string]string {
	return map[string]string{
		"distributed/timing.md": timingHead + row("Perf", "fail", 1, "fail:3"),
		"perf-harness-rc.txt":   "0\n",
		"perf.json": "{\n  \"passed\": false,\n  \"load_case\": \"trusted\",\n  \"max_load1\": 3,\n  \"timing_breach\": " +
			timingBreach + "\n}\n",
	}
}

func TestCauseTimingBoundaries(t *testing.T) {
	base := fixtures["timing"]
	with := func(name, text string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		if text == "" {
			delete(m, name)
		} else {
			m[name] = text
		}
		return m
	}
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"the gates failed too is a test":     {with("quality-gates-rc.txt", "1\n"), "test"},
		"no gates record is a test":          {with("quality-gates-rc.txt", ""), "test"},
		"an untrusted advisory is a test":    {with("pkgtime.txt", "load: untrusted (max load1 13)\nadvisory: over budget under load 13: x\n"), "test"},
		"load unknown is a test":             {with("pkgtime.txt", "load: unknown\nFAIL load unknown: no samples file\n"), "test"},
		"a passing quality unit is no cause": {with("distributed/timing.md", timingHead+row("Quality", "pass", 1, "pass")), ""},
		"perf timing breach":                 {perfFiles("true"), "timing"},
		"perf failure, no timing breach":     {perfFiles("false"), "test"},
		"perf.json without the record":       {map[string]string{"distributed/timing.md": timingHead + row("Perf", "fail", 1, "fail:3"), "perf-harness-rc.txt": "0\n", "perf.json": `{"passed": false}`}, "test"},
		"a perf timing breach, perf passed":  {map[string]string{"distributed/timing.md": timingHead + row("Perf", "pass", 1, "pass"), "perf.json": `{"timing_breach": true}`}, ""},
		"a test beside a timing failure":     {with("distributed/timing.md", timingHead+row("Quality", "fail", 1, "fail:3")+row("Suite", "fail", 1, "fail:2")), "test, timing"},
		"two infra attempts are no cause":    {map[string]string{"distributed/timing.md": timingHead + row("E2E", "fail", 1, "infra:docker") + row("E2E", "fail", 2, "infra:docker")}, ""},
		"an empty flaky list is no cause":    {map[string]string{"flaky-go.txt": "\n"}, ""},
		"leg divergence is flaky":            {map[string]string{"leg-divergence.txt": "scenario\n"}, "flaky"},
		"no records":                         {nil, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := derive(t, c.files); got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
}

// divergent is a leg-divergence.txt as ci/legcompare writes it.
const divergent = "DIVERGENT board/features TestFeatures/A_booked_slot_clashes: sqlite=green postgres=red\n"

// suiteFailure is the unit-failure-suite.txt ci/unitrun.sh writes for a Suite
// unit whose command failed, naming the failing tests as given.
func suiteFailure(tests ...string) string {
	out := "unit Suite: failed with exit status 1 after 20 min 0 s\n"
	if len(tests) == 0 {
		return out + "failing tests: none named (junit-*.xml files read: 3)\n"
	}
	out += "failing tests: " + strconv.Itoa(len(tests)) + "\n"
	for _, t := range tests {
		out += "  junit-features-postgres-gotestsum.xml: " + t + "\n"
	}
	return out
}

// TestCauseFlakygateConsequences: a build failed by ci/flakygate.sh's lists is
// flaky even though the Suite (or E2E) unit's own command failed because of the
// same list; a failure the lists do not name stays a test cause.
func TestCauseFlakygateConsequences(t *testing.T) {
	failed := func(unit, outcome string) string {
		return timingHead + row(unit, "fail", 1, outcome) + row("Lint", "pass", 1, "pass")
	}
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		// The finding's own case: the Suite and report stages' records.
		"suite failed on a leg divergence, summary names the scenario": {map[string]string{
			"distributed/timing.md":  failed("Suite", "fail:1"),
			"leg-divergence.txt":     divergent,
			"unit-failure-suite.txt": suiteFailure("board/features :: TestFeatures", "board/features :: TestFeatures/A_booked_slot_clashes"),
		}, "flaky"},
		"suite failed on a leg divergence, no summary": {map[string]string{
			"distributed/timing.md": failed("Suite", "fail:1"),
			"leg-divergence.txt":    divergent,
		}, "flaky"},
		"suite failed on a leg divergence, no failing test named": {map[string]string{
			"distributed/timing.md":  failed("Suite", "fail:1"),
			"leg-divergence.txt":     divergent,
			"unit-failure-suite.txt": suiteFailure(),
		}, "flaky"},
		// Further cases of the same rule.
		// Godog's JUnit testcase carries no classname, so ci/unitrun.sh names
		// it by the scenario alone.
		// Godog writes its JUnit on the SQLite leg, naming the scenario by
		// its title; gotestsum names the same run's subtest.
		"godog name of the scenario, not the subtest's": {map[string]string{
			"distributed/timing.md": failed("Suite", "fail:1"),
			"leg-divergence.txt":    "DIVERGENT board/features TestFeatures/A_booked_slot_clashes: sqlite=red postgres=green\n",
			"unit-failure-suite.txt": "unit Suite: failed with exit status 1 after 20 min 0 s\nfailing tests: 2\n" +
				"  junit-features-gotestsum.xml: board/features :: TestFeatures/A_booked_slot_clashes\n" +
				"  junit-features.xml: A booked slot clashes\n",
		}, "flaky"},
		"e2e failed on a flaky playwright test it names": {map[string]string{
			"distributed/timing.md": failed("E2E", "fail:1"),
			"flaky-playwright.txt":  "tasks.spec.ts :: a task can be reopened\n",
			"unit-failure-e2e.txt":  suiteFailure("tasks.spec.ts :: a task can be reopened"),
		}, "flaky"},
		"flaky list and a failed unit with no divergence, no summary": {map[string]string{
			"distributed/timing.md": failed("E2E", "fail:1"),
			"flaky-go.txt":          "TestSomething\n",
		}, "test, flaky"},
		"divergence beside an unlisted failing test": {map[string]string{
			"distributed/timing.md":  failed("Suite", "fail:1"),
			"leg-divergence.txt":     divergent,
			"unit-failure-suite.txt": suiteFailure("board/features :: TestFeatures/A_booked_slot_clashes", "web :: renders the header"),
		}, "test, flaky"},
		"divergence beside a truncated failure list": {map[string]string{
			"distributed/timing.md":  failed("Suite", "fail:1"),
			"leg-divergence.txt":     divergent,
			"unit-failure-suite.txt": suiteFailure("board/features :: TestFeatures/A_booked_slot_clashes") + "  ... and 40 more in the junit files\n",
		}, "test, flaky"},
		"divergence, suite cut by its bound": {map[string]string{
			"distributed/timing.md":  failed("Suite", "fail:timeout"),
			"leg-divergence.txt":     divergent,
			"unit-failure-suite.txt": suiteFailure("board/features :: TestFeatures/A_booked_slot_clashes"),
		}, "test, flaky"},
		"divergence beside another unit's own failure": {map[string]string{
			"distributed/timing.md": failed("Web UI", "fail:1"),
			"leg-divergence.txt":    divergent,
		}, "test, flaky"},
		"divergence, another unit named an unlisted test": {map[string]string{
			"distributed/timing.md":   failed("Web UI", "fail:1"),
			"leg-divergence.txt":      divergent,
			"unit-failure-web-ui.txt": suiteFailure("web :: renders the header"),
		}, "test, flaky"},
		"flaky list, suite failed with nothing named": {map[string]string{
			"distributed/timing.md":  failed("Suite", "fail:1"),
			"flaky-go.txt":           "TestSomething\n",
			"unit-failure-suite.txt": suiteFailure(),
		}, "test, flaky"},
		"divergence with a suite failure and a trusted-load timing failure": {map[string]string{
			"distributed/timing.md":  timingHead + row("Suite", "fail", 1, "fail:1") + row("Quality", "fail", 1, "fail:3"),
			"pkgtime.txt":            trustedFail,
			"quality-gates-rc.txt":   "0\n",
			"leg-divergence.txt":     divergent,
			"unit-failure-suite.txt": suiteFailure("board/features :: TestFeatures"),
		}, "timing, flaky"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := derive(t, c.files); got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
}

func TestTheScriptPrintsOneCauseLine(t *testing.T) {
	dir := t.TempDir()
	for name, text := range fixtures["infra"] {
		write(t, dir, name, text)
	}
	if rc, out, errb := runScript(t, dir); rc != 0 || out != "cause: infra\n" {
		t.Fatalf("infra records with no docker and no go on PATH: rc %d, stdout %q, stderr %q", rc, out, errb)
	}
	if rc, out, _ := runScript(t, t.TempDir()); rc != 0 || out != "" {
		t.Fatalf("no records: rc %d, stdout %q", rc, out)
	}
	if rc, _, errb := runScript(t); rc != 2 || !strings.Contains(errb, "usage") {
		t.Fatalf("no argument: rc %d, stderr %q", rc, errb)
	}
	if rc, _, errb := runScript(t, dir, "stray"); rc != 2 || !strings.Contains(errb, "usage") {
		t.Fatalf("a stray argument: rc %d, stderr %q", rc, errb)
	}
}

// pkg is the features package as gotestsum and ci/legcompare name it.
const pkg = "github.com/n-orlov/village-hall/features"

// suiteSummary is the unit-failure-suite.txt ci/unitrun.sh writes for a Suite
// unit whose command failed, from "<junit file>: <failing test>" lines in the
// order it reads the files.
func suiteSummary(lines ...string) string {
	out := "unit Suite: failed with exit status 1 after 20 min 0 s\nfailing tests: " + strconv.Itoa(len(lines)) + "\n"
	for _, l := range lines {
		out += "  " + l + "\n"
	}
	return out
}

// TestCauseFlakygateNamesTheSameTest: a failing test is a consequence of
// ci/flakygate.sh's lists only when a list names that very test. A name that
// merely contains, or is contained in, a listed name is another test, and so is
// the same name under another classname.
func TestCauseFlakygateNamesTheSameTest(t *testing.T) {
	const (
		finish    = "--json prints the response with the ended lease, the note and done" // cli_finish.feature:55
		block     = "--json prints the response with the ended lease"                    // cli_block.feature:56
		finishSub = "TestFeatures/--json_prints_the_response_with_the_ended_lease,_the_note_and_done"
		blockSub  = "TestFeatures/--json_prints_the_response_with_the_ended_lease"
	)
	suite := timingHead + row("Suite", "fail", 1, "fail:1") + row("Lint", "pass", 1, "pass")
	divergence := func(sub string) string {
		return "DIVERGENT " + pkg + " " + sub + ": sqlite=red postgres=green\n"
	}
	cases := map[string]struct {
		divergence, summary, want string
	}{
		// The divergence alone, as the Suite and report stages record it: Godog's
		// own JUnit, gotestsum's view of the leg, and the aggregate.
		"divergence only": {divergence(finishSub), suiteSummary(
			"junit-features-gotestsum.xml: "+pkg+" :: TestFeatures",
			"junit-features-gotestsum.xml: "+pkg+" :: "+finishSub,
			"junit-features.xml: "+finish,
		), "flaky"},
		// The finding's case: the shorter cli_block scenario red on both legs.
		"an unlisted scenario whose title prefixes the divergent one": {divergence(finishSub), suiteSummary(
			"junit-features-gotestsum.xml: "+pkg+" :: TestFeatures",
			"junit-features-gotestsum.xml: "+pkg+" :: "+blockSub,
			"junit-features-gotestsum.xml: "+pkg+" :: "+finishSub,
			"junit-features-postgres-gotestsum.xml: "+pkg+" :: TestFeatures",
			"junit-features-postgres-gotestsum.xml: "+pkg+" :: "+blockSub,
			"junit-features.xml: "+block,
			"junit-features.xml: "+finish,
		), "test, flaky"},
		// The same rule the other way round: the divergent scenario is the
		// shorter one, and the longer scenario failing on both legs contains it.
		"an unlisted scenario whose title contains the divergent one": {divergence(blockSub), suiteSummary(
			"junit-features-gotestsum.xml: "+pkg+" :: "+blockSub,
			"junit-features-gotestsum.xml: "+pkg+" :: "+finishSub,
			"junit-features-postgres-gotestsum.xml: "+pkg+" :: "+finishSub,
			"junit-features.xml: "+finish,
		), "test, flaky"},
		"gotestsum alone names a scenario that contains the divergent one": {divergence(blockSub), suiteSummary(
			"junit-features-gotestsum.xml: "+pkg+" :: "+blockSub,
			"junit-features-gotestsum.xml: "+pkg+" :: "+finishSub,
			"junit-features-postgres-gotestsum.xml: "+pkg+" :: "+finishSub,
		), "test, flaky"},
		"only godog names the unlisted scenario": {divergence(finishSub), suiteSummary(
			"junit-features-gotestsum.xml: "+pkg+" :: "+finishSub,
			"junit-features.xml: "+block,
			"junit-features.xml: "+finish,
		), "test, flaky"},
		// An aborted pass's marker is no scenario the divergence names.
		"the aborted-pass marker beside a divergence": {divergence(finishSub), suiteSummary(
			"junit-features-aborted.xml: features :: TestFeatures",
			"junit-features-gotestsum.xml: "+pkg+" :: "+finishSub,
		), "test, flaky"},
		"a go test of the same name in another package": {divergence(finishSub), suiteSummary(
			"junit-features-gotestsum.xml: "+pkg+" :: "+finishSub,
			"junit-go.xml: github.com/n-orlov/village-hall/internal/cli :: "+finishSub,
		), "test, flaky"},
		// Outline rows: gotestsum numbers the second row #01, Godog #2.
		"the divergent outline row": {divergence("TestFeatures/a_bad_field_is_400#01"), suiteSummary(
			"junit-features-gotestsum.xml: "+pkg+" :: TestFeatures/a_bad_field_is_400#01",
			"junit-features.xml: a bad field is 400 #2",
		), "flaky"},
		"another row of the divergent outline": {divergence("TestFeatures/a_bad_field_is_400#01"), suiteSummary(
			"junit-features-gotestsum.xml: "+pkg+" :: TestFeatures/a_bad_field_is_400#01",
			"junit-features.xml: a bad field is 400 #2",
			"junit-features.xml: a bad field is 400 #1",
		), "test, flaky"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := derive(t, map[string]string{
				"distributed/timing.md":  suite,
				"leg-divergence.txt":     c.divergence,
				"unit-failure-suite.txt": c.summary,
			})
			if got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
	// A flaky test is the same test only under the same classname.
	for name, c := range map[string]struct{ failing, want string }{
		"same spec file":    {"tasks.spec.ts :: a task can be reopened", "flaky"},
		"another spec file": {"archive.spec.ts :: a task can be reopened", "test, flaky"},
		"a longer title":    {"tasks.spec.ts :: a task can be reopened twice", "test, flaky"},
	} {
		t.Run("flaky list, "+name, func(t *testing.T) {
			got := derive(t, map[string]string{
				"distributed/timing.md": timingHead + row("E2E", "fail", 1, "fail:1"),
				"flaky-playwright.txt":  "tasks.spec.ts :: a task can be reopened\n",
				"unit-failure-e2e.txt":  "unit E2E: failed with exit status 1 after 9 min 0 s\nfailing tests: 1\n  junit-playwright.xml: " + c.failing + "\n",
			})
			if got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
	// A list line with no classname names that test in any file, and still
	// only that test: a longer title that contains it is another one.
	for name, c := range map[string]struct{ failing, want string }{
		"bare line, the same title": {"tasks.spec.ts :: a task can be reopened", "flaky"},
		"bare line, a longer title": {"tasks.spec.ts :: a task can be reopened twice", "test, flaky"},
	} {
		t.Run("flaky list, "+name, func(t *testing.T) {
			got := derive(t, map[string]string{
				"distributed/timing.md": timingHead + row("E2E", "fail", 1, "fail:1"),
				"flaky-playwright.txt":  "a task can be reopened\n",
				"unit-failure-e2e.txt":  "unit E2E: failed with exit status 1 after 9 min 0 s\nfailing tests: 1\n  junit-playwright.xml: " + c.failing + "\n",
			})
			if got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
}

// TestCauseBudgetRecordBesideAnIndependentFailure: a trusted budget record
// explains a unit's failure only when the unit ended on the gate's own budget
// verdict, status 3. Every fixture carries the trusted record (pkgtime's FAIL
// line with the gates at 0, or perf.json's timing_breach with the harness at 0)
// and, beside it, a failure the record cannot explain: an attempt timeout,
// another exit status (the gate's own 1, any failure that is no budget verdict,
// a write error among them), a failing harness or a failure line of another
// kind in the gate's own output.
func TestCauseBudgetRecordBesideAnIndependentFailure(t *testing.T) {
	quality := func(outcome, pkgtime string) map[string]string {
		return map[string]string{
			"distributed/timing.md": timingHead + row("Quality", "fail", 1, outcome),
			"pkgtime.txt":           pkgtime,
			"quality-gates-rc.txt":  "0\n",
		}
	}
	perf := func(outcome, harnessRC string) map[string]string {
		f := perfFiles("true")
		f["distributed/timing.md"] = timingHead + row("Perf", "fail", 1, outcome)
		if harnessRC == "" {
			delete(f, "perf-harness-rc.txt")
		} else {
			f["perf-harness-rc.txt"] = harnessRC
		}
		return f
	}
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		// The unit's attempt ran out its bound (fail:timeout).
		"perf attempt timeout beside a timing breach":   {perf("fail:timeout", "0\n"), "test"},
		"quality attempt timeout beside a trusted FAIL": {quality("fail:timeout", trustedFail), "test"},
		"perf with the breach on the judge's status":    {perf("fail:3", "0\n"), "timing"},
		"quality with the breach on pkgtime's status":   {quality("fail:3", trustedFail), "timing"},
		// The gate's own 1: it failed on something other than the budget
		// verdict (perf.json it could not write back, a missing testsuite whose
		// line the record lost), whatever the record says.
		"perf exit 1 beside a timing breach":   {perf("fail:1", "0\n"), "test"},
		"quality exit 1 beside a trusted FAIL": {quality("fail:1", trustedFail), "test"},
		// Another exit status than the gate's own: a command error.
		"perf exit 2 beside a timing breach":         {perf("fail:2", "0\n"), "test"},
		"quality exit 2 beside a trusted FAIL":       {quality("fail:2", trustedFail), "test"},
		"quality killed (137) beside a trusted FAIL": {quality("fail:137", trustedFail), "test"},
		// The harness itself failed (or left no record of its status).
		"perf harness failed beside a timing breach": {perf("fail:3", "1\n"), "test"},
		"perf harness exit 3 beside a timing breach": {perf("fail:3", "3\n"), "test"},
		"perf without a harness record":              {perf("fail:3", ""), "test"},
		"quality gates exit 3 beside a trusted FAIL": {func() map[string]string {
			f := quality("fail:3", trustedFail)
			f["quality-gates-rc.txt"] = "3\n"
			return f
		}(), "test"},
		// pkgtime's own output holds a failure that is no budget verdict.
		"quality: a package with no testsuite as well": {quality("fail:3", trustedFail+
			"FAIL internal/store: no testsuite in junit-go.xml, so its test time is unknown (budget 40 s)\n"), "test"},
		"quality: load unknown as well": {quality("fail:3", trustedFail+
			"FAIL load unknown: no rows, so whether an overrun is the package's or the node's cannot be judged\n"), "test"},
		// An independent test failure in another unit is a cause beside timing.
		"timing breach, another unit's test failed": {func() map[string]string {
			f := perf("fail:3", "0\n")
			f["distributed/timing.md"] = timingHead + row("E2E", "fail", 1, "fail:1") + row("Perf", "fail", 1, "fail:3")
			return f
		}(), "test, timing"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := derive(t, c.files); got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
}
