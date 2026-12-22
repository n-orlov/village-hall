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
		"a subtest behind a sibling that passed": {report(goCase(pkg, "TestA/x", ""), goFail(pkg, "TestA/x/y"), goFail(pkg, "TestA")), 0,
			"TestA/x/y cannot run again without TestA/x, which did not fail"},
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
		want := []string{pkg + "\t" + `^TestParent$/^bad_one_\(x\|y\)$|^TestTop$` +
			"\t" + `^TestParent$/^bad_one_\(x\|y\)$/.*|^TestTop$/.*`}
		if !slices.Equal(lines, want) {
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

// The selected `go test` runs of a shard run its failed tests and, of the rest,
// only the parent a failed subtest is reached through: not a test of the same
// name in another package, a sibling subtest, a test whose name starts alike or
// a subtest that passed under a failed test.
func TestGoSelectionRunsOnlyTheFailedTests(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "go.mod", "module scratch\n\ngo 1.24\n")
	const body = `
import "testing"

func TestTop(t *testing.T) {
	t.Run("any", func(t *testing.T) { t.Run("deeper", func(*testing.T) {}) })
	t.Run("/path/of", func(*testing.T) {})
}
func TestTopper(*testing.T)   {}
func TestShared(*testing.T)   {}
func TestParent(t *testing.T) {
	t.Run("good", func(*testing.T) {})
	t.Run("bad one (x|y)/z", func(*testing.T) {})
	t.Run("bad one (x|y)/z", func(*testing.T) {})
	t.Run("bad one (x|y)/zz", func(*testing.T) {})
	t.Run("url", func(t *testing.T) { t.Run("passes", func(*testing.T) {}) })
	t.Run("url/bad", func(t *testing.T) { t.Run("passes", func(*testing.T) {}) })
	t.Run("url/good", func(*testing.T) {})
	t.Run("mid", func(t *testing.T) { t.Run("passes", func(*testing.T) {}) })
}
`
	write(t, dir, "a/a_test.go", "package a\n"+body)
	write(t, dir, "b/b_test.go", "package b\n"+body)
	const a, b = "scratch/a", "scratch/b"
	said, lines, _ := secondOf(t, ".", writePlan(t, "go-01"), "go-01", map[string]string{
		"status-go-01.txt": "failed\n",
		"junit-go-01.xml": junit(
			suite(a, goCase(a, "TestParent/good", ""), goCase(a, "TestParent/bad_one_(x|y)/z", ""),
				goFail(a, "TestParent/bad_one_(x|y)/z#01"), goCase(a, "TestParent/bad_one_(x|y)/zz", ""),
				goCase(a, "TestParent/url/passes", ""), goFail(a, "TestParent/url"), goCase(a, "TestParent/url/bad/passes", ""),
				goFail(a, "TestParent/url/bad"), goCase(a, "TestParent/url/good", ""),
				goCase(a, "TestParent/mid/passes", ""), goFail(a, "TestParent/mid"), goFail(a, "TestParent"),
				goCase(a, "TestTop/any/deeper", ""), goCase(a, "TestTop/any", ""), goCase(a, "TestTop//path/of", ""),
				goFail(a, "TestTop"), goCase(a, "TestTopper", ""), goCase(a, "TestShared", "")),
			suite(b, goFail(b, "TestShared"), goCase(b, "TestTop", ""))),
	})
	// "url" ended before "url/bad", so it is a failed test of its own.
	if !strings.Contains(said, ": 6 failed test(s)\n") || !strings.Contains(said, "  scratch/a: TestParent/url\n") {
		t.Errorf("want 6 failed tests, TestParent/url one of them:\n%s", said)
	}
	var ran []string
	for _, line := range lines {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			t.Fatalf("the line %q is not a package, what to run and what to skip", line)
		}
		pkg, pattern, skip := fields[0], fields[1], fields[2]
		// As ci/shard.sh --only runs it (ci/repocheck TestShardRunOnlyGo).
		cmd := exec.Command("go", "test", "-json", "-count=1", "-run", pattern, "-skip", "^TestFeatures$|"+skip, pkg) // of this test
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go test -run %q %s: %v\n%s", pattern, pkg, err, out)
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
	// The failed tests, and TestParent, the way to four of them.
	want := []string{
		"scratch/a TestParent",
		"scratch/a TestParent/bad_one_(x|y)/z#01",
		"scratch/a TestParent/mid",
		"scratch/a TestParent/url",
		"scratch/a TestParent/url/bad",
		"scratch/a TestTop",
		"scratch/b TestShared",
	}
	if !slices.Equal(ran, want) {
		t.Errorf("ran %q, want %q", ran, want)
	}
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
