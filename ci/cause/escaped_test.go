package cause

import (
	"encoding/xml"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The Suite and report stages' own records for a build ci/flakygate.sh fails,
// made by the tools that make them in CI: JUnit written with Go's encoding/xml
// (as gotestsum and Godog write it, an apostrophe as &#39;, a double quote as
// &#34;), leg-divergence.txt from ci/legcompare, unit-failure-suite.txt from
// ci/unitrun.sh, and the cause from ci/cause.sh.

type jFailure struct {
	Message string `xml:"message,attr"`
}

type jCase struct {
	XMLName   xml.Name  `xml:"testcase"`
	ClassName string    `xml:"classname,attr,omitempty"`
	Name      string    `xml:"name,attr"`
	Failure   *jFailure `xml:"failure,omitempty"`
}

type jSuite struct {
	XMLName xml.Name `xml:"testsuite"`
	Name    string   `xml:"name,attr"`
	Cases   []jCase
}

type jSuites struct {
	XMLName xml.Name `xml:"testsuites"`
	Suites  []jSuite
}

func writeJUnit(t *testing.T, path string, suite jSuite) {
	t.Helper()
	b, err := xml.MarshalIndent(jSuites{Suites: []jSuite{suite}}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append([]byte(xml.Header), b...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func failed(red bool) *jFailure {
	if red {
		return &jFailure{Message: "Failed"}
	}
	return nil
}

// subtest is the name go test gives a scenario run as a TestFeatures subtest
// (goRewrite, gofy_test.go).
func subtest(title string) string {
	return "TestFeatures/" + goRewrite(title)
}

// scenario is one feature scenario's outcome on the SQLite and Postgres legs.
type scenario struct {
	title          string
	sqlite, postgr bool // red on that leg
}

var (
	legcompareOnce sync.Once
	legcompareBin  string
	legcompareErr  error
)

// legcompare builds ci/legcompare once, into a directory of its own.
func legcompare(t *testing.T) string {
	t.Helper()
	legcompareOnce.Do(func() {
		dir, err := os.MkdirTemp("", "legcompare")
		if err != nil {
			legcompareErr = err
			return
		}
		legcompareBin = filepath.Join(dir, "legcompare")
		out, err := exec.Command("go", "build", "-o", legcompareBin, "../legcompare").CombinedOutput()
		if err != nil {
			legcompareErr = errors.New(string(out))
		}
	})
	if legcompareErr != nil {
		t.Fatalf("build ci/legcompare: %v", legcompareErr)
	}
	return legcompareBin
}

// runTool runs a command in dir and returns its exit status and stdout.
func runTool(t *testing.T, dir string, name string, args ...string) (int, string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var out strings.Builder
	cmd.Stdout = &out
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, out.String()
	case errors.As(err, &ee):
		return ee.ExitCode(), out.String()
	}
	t.Fatalf("%s: %v", name, err)
	return 0, ""
}

// suiteRecordsAs writes what a Suite unit that failed on these scenarios
// leaves in its results directory, through the CI tools themselves, and
// returns that directory with ci/flakygate.sh's exit status on it. Godog's
// JUnit names a scenario by godogTitle[title] when it has an entry there (an
// outline row numbered by Godog while gotestsum numbers it its own way), else
// by the title.
func suiteRecordsAs(t *testing.T, scenarios []scenario, godogTitle map[string]string) (string, int) {
	t.Helper()
	return suiteRecordsNamed(t, scenarios, godogTitle, subtest)
}

// suiteRecordsNamed is suiteRecordsAs with go test's name of each scenario
// given by goName instead of computed.
func suiteRecordsNamed(t *testing.T, scenarios []scenario, godogTitle map[string]string, goName func(title string) string) (string, int) {
	t.Helper()
	dir := t.TempDir()
	leg := func(file string, red func(scenario) bool) {
		agg := false
		var cases []jCase
		for _, s := range scenarios {
			agg = agg || red(s)
			cases = append(cases, jCase{ClassName: pkg, Name: goName(s.title), Failure: failed(red(s))})
		}
		cases = append([]jCase{{ClassName: pkg, Name: "TestFeatures", Failure: failed(agg)}}, cases...)
		writeJUnit(t, filepath.Join(dir, file), jSuite{Name: pkg, Cases: cases})
	}
	leg("junit-features-gotestsum.xml", func(s scenario) bool { return s.sqlite })
	leg("junit-features-postgres-gotestsum.xml", func(s scenario) bool { return s.postgr })
	// Godog's JUnit names a scenario by its title, no classname. ci/suite.sh
	// has Godog write it on the SQLite leg alone, so it holds that leg's
	// outcomes.
	var godog []jCase
	for _, s := range scenarios {
		name := s.title
		if g, ok := godogTitle[s.title]; ok {
			name = g
		}
		godog = append(godog, jCase{Name: name, Failure: failed(s.sqlite)})
	}
	writeJUnit(t, filepath.Join(dir, "junit-features.xml"), jSuite{Name: "board", Cases: godog})
	return dir, gateRecords(t, dir)
}

// gateRecords runs the CI tools a failed Suite unit runs after its features
// pass, on the JUnit files in dir: ci/legcompare on the two legs' gotestsum
// files into leg-divergence.txt, ci/unitrun.sh's failure summary, the unit's
// timing row and ci/flakygate.sh, whose exit status it returns.
func gateRecords(t *testing.T, dir string) int {
	t.Helper()
	abs := func(p string) string {
		a, err := filepath.Abs(p)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	rc, divergence := runTool(t, dir, legcompare(t),
		"sqlite="+filepath.Join(dir, "junit-features-gotestsum.xml"),
		"postgres="+filepath.Join(dir, "junit-features-postgres-gotestsum.xml"))
	if rc != 1 {
		t.Fatalf("ci/legcompare: exit %d, want 1 for a divergence", rc)
	}
	write(t, dir, "leg-divergence.txt", divergence)
	if rc, _ := runTool(t, dir, "sh", abs("../unitrun.sh"), "Suite", "60", dir, "--", "sh", "-c", "exit 1"); rc != 1 {
		t.Fatalf("ci/unitrun.sh: exit %d, want the command's own 1", rc)
	}
	write(t, dir, "distributed/timing.md", timingHead+row("Suite", "fail", 1, "fail:1")+row("Lint", "pass", 1, "pass"))
	gate, _ := runTool(t, dir, "sh", abs("../flakygate.sh"), dir)
	return gate
}

// TestCauseFlakygateEscapedTitles: a divergent scenario whose title holds a
// character JUnit escapes is still the scenario the divergence names, so the
// Suite failure it caused is flaky; a scenario red on both legs is still a test.
func TestCauseFlakygateEscapedTitles(t *testing.T) {
	const (
		finish = "--done under another actor's live lease is a conflict that changes nothing" // cli_finish.feature:87
		since  = "events lists everything and --since E<n> keeps the later events"            // events
		stop   = "stop never ends another actor's lease and still raises the ask"
	)
	cases := map[string]struct {
		scenarios []scenario
		want      string
	}{
		// The finding's case: an apostrophe, &#39; in gotestsum's JUnit.
		"apostrophe": {[]scenario{{finish, false, true}, {"a plain scenario passes", false, false}}, "flaky"},
		// Further cases of the same rule.
		"angle brackets":               {[]scenario{{since, true, false}}, "flaky"},
		"double quotes":                {[]scenario{{`start "mine" under a lease named "theirs" is refused`, false, true}}, "flaky"},
		"ampersand and apostrophe":     {[]scenario{{"notes & asks keep the actor's order", false, true}}, "flaky"},
		"a tab and a non-ASCII letter": {[]scenario{{"the café\tnote keeps its tab", false, true}}, "flaky"},
		"two divergent escaped titles": {[]scenario{{finish, false, true}, {since, true, false}}, "flaky"},
		// A scenario red on both legs is a test failure, escaped or not.
		"an escaped scenario red on both legs beside the divergence": {[]scenario{{finish, false, true}, {stop, true, true}}, "test, flaky"},
		"a title that differs only by its apostrophe":                {[]scenario{{"the actor's lease ends", false, true}, {"the actors lease ends", true, true}}, "test, flaky"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := suiteCauseOf(t, c.scenarios, nil); got != "cause: "+c.want+"\n" {
				t.Fatalf("ci/cause.sh printed %q, want cause: %s", got, c.want)
			}
		})
	}
}

// TestUnitRunDecodesXMLReferences: ci/unitrun.sh names a failing test as its
// writer named it, with every XML reference decoded once.
func TestUnitRunDecodesXMLReferences(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "junit-refs.xml", `<testsuites><testsuite name="s">`+
		`<testcase classname="p" name="actor&#39;s &#34;q&#34; &#x27;h&#X27; caf&#xE9; &#233; &#x1F600; &lt;n&gt; &quot;n&quot; &apos;n&apos;"><failure/></testcase>`+
		`<testcase classname="p" name="kept &amp;#39; &amp;amp; &#0; &#xD800; &#1114112; &bogus; a&b"><error/></testcase>`+
		`</testsuite></testsuites>`)
	abs, err := filepath.Abs("../unitrun.sh")
	if err != nil {
		t.Fatal(err)
	}
	if rc, _ := runTool(t, dir, "sh", abs, "Suite", "60", dir, "--", "sh", "-c", "exit 1"); rc != 1 {
		t.Fatalf("ci/unitrun.sh: exit %d, want 1", rc)
	}
	b, err := os.ReadFile(filepath.Join(dir, "unit-failure-suite.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`  junit-refs.xml: p :: actor's "q" 'h' café é 😀 <n> "n" 'n'` + "\n",
		`  junit-refs.xml: p :: kept &#39; &amp; &#0; &#xD800; &#1114112; &bogus; a&b` + "\n",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("summary lacks %q:\n%s", want, b)
		}
	}
}

// TestCauseFlakygateComparesRecordsAsWritten: the summary and the list
// already hold each name decoded once (ci/unitrun.sh, ci/legcompare), so
// ci/cause.sh decodes nothing again. A record that holds a reference spelled
// out names the scenario whose title spells it out, never the one with the
// character the reference stands for.
func TestCauseFlakygateComparesRecordsAsWritten(t *testing.T) {
	suite := timingHead + row("Suite", "fail", 1, "fail:1")
	for name, c := range map[string]struct{ divergence, failing, want string }{
		"the same apostrophe":            {"TestFeatures/another_actor's_lease", pkg + " :: TestFeatures/another_actor's_lease", "flaky"},
		"the same spelled-out reference": {"TestFeatures/Copy_&#39;_into_the_note", pkg + " :: TestFeatures/Copy_&#39;_into_the_note", "flaky"},
		"summary spells out &#39;":       {"TestFeatures/another_actor's_lease", pkg + " :: TestFeatures/another_actor&#39;s_lease", "test, flaky"},
		"summary spells out &#x27;":      {"TestFeatures/another_actor's_lease", pkg + " :: TestFeatures/another_actor&#x27;s_lease", "test, flaky"},
		"list spells out &#34;":          {"TestFeatures/start_&#34;mine&#34;", pkg + ` :: TestFeatures/start_"mine"`, "test, flaky"},
		"summary spells out &#xE9;":      {"TestFeatures/the_café_note", pkg + " :: TestFeatures/the_caf&#xE9;_note", "test, flaky"},
		"list spells out &amp;":          {"TestFeatures/notes_&amp;_asks", pkg + " :: TestFeatures/notes_&_asks", "test, flaky"},
		"a reference to another letter":  {"TestFeatures/another_actor's_lease", pkg + " :: TestFeatures/another_actor&#116;s_lease", "test, flaky"},
	} {
		t.Run(name, func(t *testing.T) {
			got := derive(t, map[string]string{
				"distributed/timing.md":  suite,
				"leg-divergence.txt":     "DIVERGENT " + pkg + " " + c.divergence + ": sqlite=green postgres=red\n",
				"unit-failure-suite.txt": suiteSummary("junit-features-postgres-gotestsum.xml: " + c.failing),
			})
			if got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
}

// TestCauseFlakygateSpelledOutReferences: through the CI tools themselves, a
// title that spells out an XML reference and the title with the character it
// stands for are two scenarios. The divergent one alone is flaky; the other
// red on both legs is a test failure, whichever of the two diverges.
func TestCauseFlakygateSpelledOutReferences(t *testing.T) {
	cases := map[string]struct {
		scenarios []scenario
		want      string
	}{
		// The finding's case.
		"the apostrophe diverges, its spelled-out &#39; red on both": {[]scenario{{"Copy ' into the note", false, true}, {"Copy &#39; into the note", true, true}}, "test, flaky"},
		// Further cases of the same rule.
		"the spelled-out &#39; diverges, the apostrophe red on both": {[]scenario{{"Copy &#39; into the note", false, true}, {"Copy ' into the note", true, true}}, "test, flaky"},
		"a double quote and its spelled-out &#34;":                   {[]scenario{{`start "mine" is refused`, true, false}, {"start &#34;mine&#34; is refused", true, true}}, "test, flaky"},
		"an ampersand and its spelled-out &amp;":                     {[]scenario{{"notes & asks keep order", false, true}, {"notes &amp; asks keep order", true, true}}, "test, flaky"},
		"a letter and its spelled-out &#xE9;":                        {[]scenario{{"the café note", false, true}, {"the caf&#xE9; note", true, true}}, "test, flaky"},
		"a bracket and its spelled-out &lt;":                         {[]scenario{{"keeps E<n> later", false, true}, {"keeps E&lt;n> later", true, true}}, "test, flaky"},
		// A spelled-out title is still its own scenario when it diverges alone.
		"the sole divergence spells out &#39;":     {[]scenario{{"Copy &#39; into the note", false, true}, {"Copy ' into the note", false, false}}, "flaky"},
		"the sole divergence spells out &amp;#39;": {[]scenario{{"Copy &amp;#39; into the note", true, false}}, "flaky"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := suiteCauseOf(t, c.scenarios, nil); got != "cause: "+c.want+"\n" {
				t.Fatalf("ci/cause.sh printed %q, want cause: %s", got, c.want)
			}
		})
	}
}
