package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const pkg = "example.com/m/pkg"

// goCase is a testcase of `gotestsum`: a failed one holds the output of its test.
func goCase(classname, name, output string) string {
	open := `<testcase classname="` + classname + `" name="` + name + `">`
	if output == "" {
		return open + "</testcase>"
	}
	return open + `<failure message="Failed">` + output + "</failure></testcase>"
}

func goFail(classname, name string) string {
	return goCase(classname, name, "=== RUN   "+name+"\n--- FAIL: "+name+" (0.00s)\n")
}

func goFails(n int) []string {
	cases := []string{goCase(pkg, "TestPasses", "")}
	for i := range n {
		cases = append(cases, goFail(pkg, "Test"+strconv.Itoa(i)))
	}
	return cases
}

// secondOf runs -second on a shard with these result files, and gives what it
// said, the selection file's lines (nil when it wrote none) and the part file.
func secondOf(t *testing.T, repo, plan, id string, files map[string]string) (said string, lines []string, part string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		write(t, dir, name, body)
	}
	file := filepath.Join(dir, "selected")
	// Left of an earlier decision.
	write(t, dir, "selected", "stale\n")
	write(t, dir, "selected.part.json", "stale")
	var out, errs bytes.Buffer
	args := []string{"-repo", repo, "-dir", dir, "-plan", plan, "-second", id, "-select", file}
	if code := run(args, &out, &errs); code != 0 {
		t.Fatalf("exit %d: %s%s", code, out.String(), errs.String())
	}
	content := func(name string) string {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		return string(data)
	}
	if s := content("selected"); s != "" {
		lines = strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	}
	return out.String(), lines, content("selected.part.json")
}

func TestSecondOpinionDecision(t *testing.T) {
	report := func(cases ...string) map[string]string {
		return map[string]string{"status-go-01.txt": "failed\n", "junit-go-01.xml": junit(suite(pkg, cases...))}
	}
	with := func(files map[string]string, name, body string) map[string]string {
		files = maps.Clone(files)
		files[name] = body
		return files
	}
	for name, c := range map[string]struct {
		files  map[string]string
		second int // the failed tests it runs again, 0 for red at once
		say    string
	}{
		"0 failed tests":  {report(goFails(0)...), 0, "without naming a failed test"},
		"1 failed test":   {report(goFails(1)...), 1, "1 failed test(s)"},
		"10 failed tests": {report(goFails(10)...), 10, "10 failed test(s)"},
		"11 failed tests": {report(goFails(11)...), 0, "11 tests failed, more than 10"},
		"a build error": {map[string]string{
			"status-go-01.txt": "failed\n",
			"junit-go-01.xml":  junit(suite(pkg, goFail(pkg, "TestA")), suite(pkg+"2", goCase("", "TestMain", "FAIL "+pkg+"2 [build failed]\n"))),
		}, 0, "build error"},
		"a failure naming no test": {report(goCase("", "TestMain", "leaked a goroutine\nFAIL\n")), 0, "without naming a test"},
		"a panic": {report(goFail(pkg, "TestA"), goCase(pkg, "TestB", "--- FAIL: TestB (0.00s)\npanic: nil map\n")), 0,
			"ended its test binary"},
		"a binary that exited": {report(goCase(pkg, "TestB", "=== RUN   TestB\n")), 0, "ended its test binary"},
		"a gate failure":       {with(report(goFails(1)...), "gate-go-01.txt", "no coverage data\n"), 0, "no coverage data"},
		"a shard that did not end": {map[string]string{"junit-go-01.xml": junit(suite(pkg, goFail(pkg, "TestA")))}, 0,
			"did not end"},
		"a green shard": {with(report(goFails(1)...), "status-go-01.txt", "green\n"), 0, "it is green"},
		"no report":     {map[string]string{"status-go-01.txt": "failed\n"}, 0, "left no junit-go-01.xml"},
	} {
		said, lines, _ := secondOf(t, ".", writePlan(t, "go-01"), "go-01", c.files)
		if !strings.Contains(said, c.say) {
			t.Errorf("%s: it says %q, want %q", name, said, c.say)
		}
		if c.second == 0 {
			if lines != nil || !strings.HasPrefix(said, "no second opinion") {
				t.Errorf("%s: want red at once, got %q and the selection %q", name, said, lines)
			}
		} else if len(lines) != 1 || strings.Count(strings.Split(lines[0], "\t")[1], "^Test") != c.second {
			t.Errorf("%s: want %d tests selected, got %q", name, c.second, lines)
		}
	}
}

// The line numbers below are the ones the selector must give; features'
// TestSelectRowsRunsTheSelectedScenarios runs godog on the same file.
const rowsFeature = `Feature: Rows

  Scenario Outline: add <n>
    Given <n>

    Examples:
      | n |
      | 1 |
      | 2 |

  Scenario Outline: same name
    Given <n>

    Examples:
      | n |
      | 3 |
      | 4 |

    @postgres
    Examples:
      | n |
      | 5 |

  @dedicated-database
  Scenario: same name
    Given 6

  Scenario: plain
    Given 7

  Rule: ruled
    Scenario: under a rule
      Given 8
`

func scenarioCase(name, status string) string {
	return `<testcase name="` + name + `" status="` + status + `"></testcase>`
}

func TestSecondOpinionSelectors(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "features/rows.feature", rowsFeature)
	plan := filepath.Join(repo, "shards.json")
	write(t, repo, "shards.json", `{"shards": [
 {"id": "go-01", "kind": "go", "members": ["./pkg"]},
 {"id": "features-sqlite-01", "kind": "features-sqlite", "members": ["features/rows.feature"]},
 {"id": "features-postgres-01", "kind": "features-postgres", "members": ["features/rows.feature"]},
 {"id": "e2e-01", "kind": "e2e", "members": ["e2e/a.spec.ts", "e2e/b.spec.ts", "e2e/c.spec.ts"]}]}`)

	t.Run("go", func(t *testing.T) {
		_, lines, _ := secondOf(t, repo, plan, "go-01", map[string]string{
			"status-go-01.txt": "failed\n",
			"junit-go-01.xml": junit(suite(pkg,
				goFail(pkg, "TestParent/bad_one_(x|y)"), goFail(pkg, "TestParent"), goFail(pkg, "TestTop"),
				goCase(pkg, "TestParent/good", ""))),
		})
		if want := []string{pkg + "\t^TestParent$|^TestTop$"}; !slices.Equal(lines, want) {
			t.Errorf("selected %q, want %q", lines, want)
		}
	})

	// The second row of "add <n>", the second "same name" of the concurrent
	// suite, and on each leg the same report name of the serial one.
	for leg, want := range map[string][]string{
		"sqlite":   {"features/rows.feature:9", "features/rows.feature:25", "features/rows.feature:17"},
		"postgres": {"features/rows.feature:9", "features/rows.feature:25", "features/rows.feature:22"},
	} {
		t.Run("features-"+leg, func(t *testing.T) {
			id := "features-" + leg + "-01"
			// SQLite leaves the @postgres row out, so its report numbers two.
			second := "same name #2"
			if leg == "postgres" {
				second = "same name #3"
			}
			_, lines, _ := secondOf(t, repo, plan, id, map[string]string{
				"status-" + id + ".txt": "failed\n",
				"junit-" + id + ".xml": junit(suite("Rows",
					scenarioCase("add 1", "passed"), scenarioCase("add 2", "failed"), scenarioCase(second, "failed"),
					scenarioCase("plain", "skipped"))),
				"junit-" + id + "-serial.xml": junit(suite("Rows", scenarioCase("same name", "undefined"))),
				"junit-" + id + "-gotestsum.xml": junit(suite("features",
					goFail("features", "TestFeatures/add_2"), goFail("features", "TestFeatures/same_name#01"),
					goFail("features", "TestFeatures/same_name#03"), goFail("features", "TestFeatures"))),
			})
			if !slices.Equal(lines, want) {
				t.Errorf("selected %q, want %q", lines, want)
			}
		})
	}

	t.Run("a scenario under a rule", func(t *testing.T) {
		_, lines, _ := secondOf(t, repo, plan, "features-sqlite-01", map[string]string{
			"status-features-sqlite-01.txt":          "failed\n",
			"junit-features-sqlite-01.xml":           junit(suite("Rows", scenarioCase("under a rule", "pending"))),
			"junit-features-sqlite-01-gotestsum.xml": junit(suite("features", goFail("features", "TestFeatures/under_a_rule"))),
		})
		if want := []string{"features/rows.feature:32"}; !slices.Equal(lines, want) {
			t.Errorf("selected %q, want %q", lines, want)
		}
	})

	t.Run("a failure only go test saw", func(t *testing.T) {
		said, lines, _ := secondOf(t, repo, plan, "features-sqlite-01", map[string]string{
			"status-features-sqlite-01.txt": "failed\n",
			"junit-features-sqlite-01.xml":  junit(suite("Rows", scenarioCase("add 2", "failed"))),
			"junit-features-sqlite-01-gotestsum.xml": junit(suite("features",
				goFail("features", "TestFeatures/add_2"), goFail("features", "TestFeatures/plain"), goFail("features", "TestFeatures"))),
		})
		if lines != nil || !strings.Contains(said, "TestFeatures/plain failed, which the scenario report does not name") {
			t.Errorf("want red at once, got %q and %q", said, lines)
		}
	})

	// "plain/slash" is a scenario of its own, not one under "plain".
	t.Run("a failure only go test saw, named like the start of another", func(t *testing.T) {
		seen := []string{goFail("features", "TestFeatures/plain/slash"), goFail("features", "TestFeatures/plain")}
		for range 2 {
			said, lines, _ := secondOf(t, repo, plan, "features-sqlite-01", map[string]string{
				"status-features-sqlite-01.txt": "failed\n",
				"junit-features-sqlite-01.xml":  junit(suite("Rows", scenarioCase("plain/slash", "failed"))),
				"junit-features-sqlite-01-gotestsum.xml": junit(suite("features",
					seen[0], seen[1], goFail("features", "TestFeatures"))),
			})
			if lines != nil || !strings.Contains(said, "TestFeatures/plain failed, which the scenario report does not name") {
				t.Errorf("want red at once, got %q and %q", said, lines)
			}
			slices.Reverse(seen)
		}
	})

	t.Run("e2e", func(t *testing.T) {
		_, lines, part := secondOf(t, repo, plan, "e2e-01", map[string]string{
			"status-e2e-01.txt": "failed\n",
			"junit-e2e-01.xml": junit(
				suite("a.spec.ts", specCase("a.spec.ts", "list › shows", `<failure>x</failure>`), specCase("a.spec.ts", "passes", ""),
					specCase("a.spec.ts", "flaky", `<flakyFailure>x</flakyFailure>`)),
				suite("b.spec.ts", specCase("b.spec.ts", "list › shows", `<failure>x</failure><rerunFailure>x</rerunFailure>`))),
		})
		if want := []string{"e2e/a.spec.ts", "e2e/b.spec.ts"}; !slices.Equal(lines, want) {
			t.Errorf("selected the files %q, want %q", lines, want)
		}
		if want := `{"tests":["a.spec.ts › list › shows","b.spec.ts › list › shows"],"rest":false,"byFile":true}`; part != want {
			t.Errorf("the part is %s, want %s", part, want)
		}
	})
}

func specCase(file, title, children string) string {
	return `<testcase name="` + title + `" classname="` + file + `"><properties><property name="shard-plan-title-id" value="` +
		title + `"></property></properties>` + children + `</testcase>`
}

// The count of a Go shard's failed tests is read from the JUnit names alone, and
// what runs again is the top-level tests they are in.
func TestSecondOpinionCountsGoTestsByName(t *testing.T) {
	const other = pkg + "2"
	subtests := func(parent string, n int) []string {
		var cases []string
		for i := range n {
			cases = append(cases, goFail(pkg, parent+"/case_"+strconv.Itoa(i)))
		}
		return cases
	}
	for name, c := range map[string]struct {
		cases []string
		say   string
		lines []string
	}{
		"a parent of 10 failed subtests": {append(subtests("TestP", 10), goFail(pkg, "TestP")),
			"10 failed test(s)", []string{pkg + "\t^TestP$"}},
		"a parent of 11 failed subtests": {append(subtests("TestP", 11), goFail(pkg, "TestP")), "11 tests failed, more than 10", nil},
		"subtests in subtests": {append(subtests("TestP/a/b", 9), goFail(pkg, "TestP/a/b"), goFail(pkg, "TestP/a"),
			goFail(pkg, "TestP"), goFail(pkg, "TestQ/x/y")), "10 failed test(s)", []string{pkg + "\t^TestP$|^TestQ$"}},
		"names that start alike": {append(goFails(9)[1:], goFail(pkg, "TestP"), goFail(pkg, "TestPP")),
			"11 tests failed, more than 10", nil},
		"a slash in a subtest's own name": {[]string{goFail(pkg, "TestP/GET_/notes"), goFail(pkg, "TestP")},
			"1 failed test(s)", []string{pkg + "\t^TestP$"}},
		"one name in two packages": {[]string{goFail(pkg, "TestP/x"), goFail(pkg, "TestP"), goFail(other, "TestP")},
			"2 failed test(s)", []string{pkg + "\t^TestP$", other + "\t^TestP$"}},
	} {
		said, lines, _ := secondOf(t, ".", writePlan(t, "go-01"), "go-01",
			map[string]string{"status-go-01.txt": "failed\n", "junit-go-01.xml": junit(suite(pkg, c.cases...))})
		if !strings.Contains(said, c.say) || !slices.Equal(lines, c.lines) {
			t.Errorf("%s: said %q and selected %q, want %q and %q", name, said, lines, c.say, c.lines)
		}
	}
}

// The selected `go test` runs of a shard run every failed test and no top-level
// test that did not fail: not one of the same name in another package, nor one
// whose name starts alike. The passed subtests of a selected test run again.
func TestGoSelectionRunsOnlyTheFailedTopLevelTests(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "go.mod", "module scratch\n\ngo 1.24\n")
	const body = `
import "testing"

func TestTop(t *testing.T)    { t.Run("any", func(*testing.T) {}) }
func TestTopper(*testing.T)   {}
func TestShared(*testing.T)   {}
func TestOther(t *testing.T)  { t.Run("TestShared", func(*testing.T) {}) }
func TestParent(t *testing.T) {
	t.Run("good", func(*testing.T) {})
	t.Run("bad one (x|y)/z", func(*testing.T) {})
	t.Run("bad one (x|y)/z", func(*testing.T) {})
	t.Run("deep", func(t *testing.T) { t.Run("er", func(*testing.T) {}) })
}
`
	write(t, repo, "a/a_test.go", "package a\n"+body)
	write(t, repo, "b/b_test.go", "package b\n"+body)
	failed := []string{
		"scratch/a TestParent", "scratch/a TestParent/bad_one_(x|y)/z#01", "scratch/a TestTop",
		"scratch/b TestParent", "scratch/b TestParent/deep", "scratch/b TestParent/deep/er", "scratch/b TestShared",
	}
	var cases []string
	for _, f := range failed {
		p, name, _ := strings.Cut(f, " ")
		cases = append(cases, goFail(p, name))
	}
	_, lines, _ := secondOf(t, repo, writePlan(t, "go-01"), "go-01",
		map[string]string{"status-go-01.txt": "failed\n", "junit-go-01.xml": junit(suite("scratch/a", cases...))})
	ran := goTestsRun(t, repo, lines)
	for _, f := range failed {
		if !slices.Contains(ran, f) {
			t.Errorf("the failed test %q did not run", f)
		}
	}
	top := slices.DeleteFunc(slices.Clone(ran), func(r string) bool {
		_, name, _ := strings.Cut(r, " ")
		return strings.Contains(name, "/")
	})
	want := []string{"scratch/a TestParent", "scratch/a TestTop", "scratch/b TestParent", "scratch/b TestShared"}
	if !slices.Equal(top, want) {
		t.Errorf("ran the top-level tests %q, want %q", top, want)
	}
}

// goTestsRun runs the lines of a Go selection in the module at dir as
// ci/shard.sh does, and gives the tests that ran, each with its package.
func goTestsRun(t *testing.T, dir string, lines []string) []string {
	t.Helper()
	var ran []string
	for _, line := range lines {
		p, pattern, _ := strings.Cut(line, "\t")
		cmd := exec.Command("go", "test", "-json", "-count=1", "-run", pattern, p) // of this test
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go test -run %q %s: %v\n%s", pattern, p, err, out)
		}
		for event := range strings.Lines(string(out)) {
			var e struct{ Action, Package, Test string }
			if err := json.Unmarshal([]byte(event), &e); err != nil {
				t.Fatal(err)
			}
			if e.Action == "run" {
				ran = append(ran, e.Package+" "+e.Test)
			}
		}
	}
	slices.Sort(ran)
	return ran
}

// The selected Playwright run holds the failed tests and no other: the part the
// selector writes, read by e2e/part-reporter.ts itself (Node strips its types),
// over a suite in which another file has a test of each failed title.
func TestE2ESelectionRunsOnlyTheFailedTests(t *testing.T) {
	sel, err := e2eSelection([]failure{{group: "a.spec.ts", name: "list › shows"}, {group: "b.spec.ts", name: "opens"}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write(t, dir, "part.json", string(sel.part))
	reporter, err := filepath.Abs("../../e2e/part-reporter.ts")
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, "run.mjs", `
import PartReporter from `+strconv.Quote("file://"+reporter)+`;
const tests = ['a.spec.ts', 'b.spec.ts', 'c.spec.ts'].flatMap((file) =>
  [['list', 'shows'], ['opens'], ['other']].map((titles) => ({ titlePath: () => ['', 'chromium', file, ...titles] })));
const excluded = new Set();
await new PartReporter().preprocess({ suite: { allTests: () => tests }, testRun: { exclude: (t) => excluded.add(t) } });
for (const t of tests) if (!excluded.has(t)) console.log(t.titlePath().slice(2).join(' › '));
`)
	cmd := exec.Command("node", filepath.Join(dir, "run.mjs"))
	cmd.Env = append(os.Environ(), "E2E_PART="+filepath.Join(dir, "part.json"))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if want := "a.spec.ts › list › shows\nb.spec.ts › opens\n"; string(out) != want {
		t.Errorf("the run keeps\n%swant\n%s", out, want)
	}
}

// What cannot be decided at all is an error, exit 2, and leaves no selection.
func TestSecondOpinionErrors(t *testing.T) {
	plan := writePlan(t, "go-01")
	for name, args := range map[string][]string{
		"no plan":        {"-plan", plan + ".none", "-second", "go-01"},
		"no shard":       {"-plan", plan, "-second", "go-02"},
		"no file to use": {"-plan", plan, "-second", "go-01", "-select", ""},
	} {
		file := filepath.Join(t.TempDir(), "selected")
		all := append([]string{"-dir", t.TempDir()}, args...)
		if !slices.Contains(all, "-select") {
			all = append(all, "-select", file)
		}
		var out, errs bytes.Buffer
		if code := run(all, &out, &errs); code != 2 || errs.Len() == 0 {
			t.Errorf("%s: exit %d, %q %q; want 2 and why", name, code, out.String(), errs.String())
		}
		if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: a selection was written (%v)", name, err)
		}
	}
}
