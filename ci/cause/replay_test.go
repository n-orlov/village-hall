package cause

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// replayPkg is the package of the Godog driver under testdata/replay, as go
// test (and so gotestsum) names it in the classname of every scenario.
const replayPkg = "github.com/n-orlov/village-hall/ci/cause/testdata/replay"

var (
	replayOnce sync.Once
	replayBin  string
	replayErr  error
)

// replayBinary builds the Godog driver's test binary once.
func replayBinary(t *testing.T) string {
	t.Helper()
	replayOnce.Do(func() {
		dir, err := os.MkdirTemp("", "replay")
		if err != nil {
			replayErr = err
			return
		}
		replayBin = filepath.Join(dir, "replay.test")
		out, err := exec.Command("go", "test", "-c", "-o", replayBin, "./testdata/replay").CombinedOutput()
		if err != nil {
			replayErr = errors.New(string(out))
		}
	})
	if replayErr != nil {
		t.Fatalf("build testdata/replay: %v", replayErr)
	}
	return replayBin
}

// testEvent is one line of go test -json (test2json) output.
type testEvent struct {
	Action string
	Test   string
}

// replayLeg runs the feature files of features on one leg through the Godog
// driver under go tool test2json, as go test -json runs it for gotestsum, and
// writes gotestsum's JUnit of the run to junit: one <testcase> per test go
// test names (TestFeatures and each scenario subtest), classname the package,
// with a <failure> when the test failed. With godogJUnit set, Godog's own
// JUnit formatter writes there as well (ci/suite.sh's SQLite leg).
func replayLeg(t *testing.T, features, leg, junit, godogJUnit string) {
	t.Helper()
	cmd := exec.Command("go", "tool", "test2json", "-t", "-p", replayPkg, replayBinary(t), "-test.v=test2json", "-test.run", "^TestFeatures$")
	cmd.Env = append(os.Environ(), "REPLAY_FEATURES="+features, "REPLAY_LEG="+leg, "REPLAY_GODOG_JUNIT="+godogJUnit)
	cmd.Dir = features
	var out strings.Builder
	cmd.Stdout = &out
	var ee *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &ee) {
		t.Fatalf("replay on %s: %v", leg, err)
	}
	var order []string
	result := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		var ev testEvent
		if json.Unmarshal([]byte(line), &ev) != nil || ev.Test == "" {
			continue
		}
		if ev.Action == "run" && result[ev.Test] == "" {
			order = append(order, ev.Test)
			result[ev.Test] = "run"
		}
		if ev.Action == "pass" || ev.Action == "fail" || ev.Action == "skip" {
			result[ev.Test] = ev.Action
		}
	}
	if len(order) < 2 {
		t.Fatalf("replay on %s ran no scenario:\n%s", leg, out.String())
	}
	var cases []jCase
	for _, name := range order {
		cases = append(cases, jCase{ClassName: replayPkg, Name: name, Failure: failed(result[name] == "fail")})
	}
	writeJUnit(t, junit, jSuite{Name: replayPkg, Cases: cases})
}

// replayCause makes a failed Suite unit's records from real Godog runs of the
// feature files given (name to text) on the SQLite and Postgres legs, then
// runs ci/legcompare, ci/unitrun.sh, ci/flakygate.sh and ci/cause.sh on them,
// and returns the cause line with leg-divergence.txt and Godog's JUnit.
func replayCause(t *testing.T, files map[string]string) (cause, divergence, godog string) {
	t.Helper()
	// Godog splits its -format value at commas, and t.TempDir names a
	// directory after the test, commas and all: these are named plainly.
	dir, features := plainTempDir(t), plainTempDir(t)
	for name, text := range files {
		write(t, features, name, text)
	}
	replayLeg(t, features, "sqlite", filepath.Join(dir, "junit-features-gotestsum.xml"), filepath.Join(dir, "junit-features.xml"))
	replayLeg(t, features, "postgres", filepath.Join(dir, "junit-features-postgres-gotestsum.xml"), "")
	if gate := gateRecords(t, dir); gate != 1 {
		t.Fatalf("ci/flakygate.sh: exit %d, want 1 on a leg divergence", gate)
	}
	rc, out, errb := runScript(t, dir)
	if rc != 0 || errb != "" {
		t.Fatalf("ci/cause.sh: exit %d, stderr %q", rc, errb)
	}
	d, _ := os.ReadFile(filepath.Join(dir, "leg-divergence.txt"))
	g, _ := os.ReadFile(filepath.Join(dir, "junit-features.xml"))
	s, _ := os.ReadFile(filepath.Join(dir, "unit-failure-suite.txt"))
	t.Logf("leg-divergence.txt:\n%s\nunit-failure-suite.txt:\n%s", d, s)
	return out, string(d), string(g)
}

// plainTempDir is a temporary directory with no comma in its path.
func plainTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "replay")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// scenarioText is one Gherkin scenario red on the comma-separated legs given
// ("none" for green on both).
func scenarioText(title, legs string) string {
	return "  Scenario: " + title + "\n    Then it is red on \"" + legs + "\"\n\n"
}

// outlineText is one Gherkin scenario outline with a row per legs value.
func outlineText(title string, legs ...string) string {
	s := "  Scenario Outline: " + title + "\n    Then it is red on \"<legs>\"\n\n    Examples:\n      | legs |\n"
	for _, l := range legs {
		s += "      | " + l + " |\n"
	}
	return s + "\n"
}

// TestCauseReplaysGodogAndGoNames: through real Godog runs, go test's own
// subtest names and Godog's own JUnit, a Godog scenario is the very subtest go
// test ran it as. Go numbers a name already taken anywhere in TestFeatures
// (#01, #02, ... in the order scenarios start, across features and suites),
// and Godog numbers a title repeated in one feature #1, #2, ..., so neither
// number is derived from the other: the sole divergence is flaky whatever Go
// numbered it, and a distinct scenario red on both legs beside it is a test.
func TestCauseReplaysGodogAndGoNames(t *testing.T) {
	cases := map[string]struct {
		files      map[string]string
		want       string
		divergence string // a name leg-divergence.txt must hold, so the case is the one it says
		godog      string // a name Godog's JUnit must hold
	}{
		// The finding's first case: review_allocation (green) takes the plain
		// Go name, so the distinct "review allocation" is review_allocation#01.
		"a title Go numbers #01 after its punctuation neighbor": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("review_allocation", "none"),
			"b.feature": "Feature: b\n\n" + scenarioText("review allocation", "sqlite"),
		}, "flaky", "TestFeatures/review_allocation#01:", ""},
		// The finding's second case: publish_draft (green) runs first, so the
		// outline row Godog calls "publish draft #2" is publish_draft#02.
		"an outline row after a scenario of the same Go name": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("publish_draft", "none") + outlineText("publish draft", "none", "sqlite", "none"),
		}, "flaky", "TestFeatures/publish_draft#02:", `name="publish draft #2"`},
		// Further cases of the same rule.
		"the same title in two features, the later one diverges": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("the lease ends", "none"),
			"b.feature": "Feature: b\n\n" + scenarioText("the lease ends", "sqlite"),
		}, "flaky", "TestFeatures/the_lease_ends#01:", ""},
		// Go skips a number a literal title already holds: x, x#01, x#02.
		"a title Go numbers past a literal #01 title": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("x", "none") + scenarioText("x#01", "none"),
			"b.feature": "Feature: b\n\n" + scenarioText("x", "sqlite"),
		}, "flaky", "TestFeatures/x#02:", ""},
		"a serial suite scenario numbered after the first suite": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("the slot is booked", "none"),
			"b.feature": "Feature: b\n\n  @serial\n" + scenarioText("the slot is booked", "sqlite"),
		}, "flaky", "TestFeatures/the_slot_is_booked#01:", ""},
		"a title that ends in a number, no outline": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("issue #2", "sqlite") + scenarioText("issue", "none"),
		}, "flaky", "TestFeatures/issue_#2:", ""},
		"the sole divergence holds backslashes": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText(`the path C:\new\table is kept`, "sqlite"),
		}, "flaky", `C:\new\table`, ""},
		"the sole divergence holds an apostrophe XML escapes": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("another actor's lease is a conflict", "sqlite"),
		}, "flaky", "actor's", "&#39;"},
		// A rune Go writes as an escape (U+200B, U+00AD) and a tab, which Go
		// makes an underscore: the title Godog writes is the subtest Go ran.
		"the sole divergence holds a zero-width space": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("the lease"+string(rune(0x200b))+"ends is kept", "sqlite"),
		}, "flaky", "TestFeatures/the_lease" + `\` + "u200bends_is_kept:", ""},
		"the sole divergence holds a soft hyphen": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("the lease"+string(rune(0xad))+"ends is kept", "sqlite"),
		}, "flaky", "TestFeatures/the_lease" + `\` + "u00adends_is_kept:", ""},
		"the sole divergence holds a tab": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("the note\tkeeps its tab", "sqlite"),
		}, "flaky", "TestFeatures/the_note_keeps_its_tab:", ""},
		// A distinct scenario red on both legs is a test, whatever Go numbered.
		"the punctuation neighbor red on both legs": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("review_allocation", "sqlite,postgres"),
			"b.feature": "Feature: b\n\n" + scenarioText("review allocation", "sqlite"),
		}, "test, flaky", "TestFeatures/review_allocation#01:", ""},
		"the neighbor numbered #01 red on both legs": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("review_allocation", "sqlite"),
			"b.feature": "Feature: b\n\n" + scenarioText("review allocation", "sqlite,postgres"),
		}, "test, flaky", "TestFeatures/review_allocation:", ""},
		"another row of the outline red on both legs": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("publish_draft", "none") + outlineText("publish draft", "sqlite,postgres", "sqlite", "none"),
		}, "test, flaky", "TestFeatures/publish_draft#02:", ""},
		"the same title in another feature red on both legs": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("the lease ends", "sqlite,postgres"),
			"b.feature": "Feature: b\n\n" + scenarioText("the lease ends", "sqlite"),
		}, "test, flaky", "TestFeatures/the_lease_ends#01:", ""},
		"an apostrophe neighbor red on both legs": {map[string]string{
			"a.feature": "Feature: a\n\n" + scenarioText("the actor's lease ends", "sqlite") + scenarioText("the actor-s lease ends", "sqlite,postgres"),
		}, "test, flaky", "the_actor's_lease_ends:", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, divergence, godog := replayCause(t, c.files)
			if !strings.Contains(divergence, c.divergence) {
				t.Errorf("leg-divergence.txt lacks %q:\n%s", c.divergence, divergence)
			}
			if !strings.Contains(godog, c.godog) {
				t.Errorf("Godog's JUnit lacks %q:\n%s", c.godog, godog)
			}
			if got != "cause: "+c.want+"\n" {
				t.Fatalf("ci/cause.sh printed %q, want cause: %s", got, c.want)
			}
		})
	}
}
