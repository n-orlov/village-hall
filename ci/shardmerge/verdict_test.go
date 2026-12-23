package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// decided runs -second on node for the shard of dir, as the first run's node
// does.
func decided(t *testing.T, repo, dir, plan, id string) {
	t.Helper()
	file := filepath.Join(secondDir(dir, id), selectedName)
	var out, errs bytes.Buffer
	if code := run([]string{"-repo", repo, "-dir", dir, "-plan", plan, "-second", id, "-select", file, "-node", "node-a"}, &out, &errs); code != 0 {
		t.Fatalf("exit %d: %s%s", code, out.String(), errs.String())
	}
}

// judged runs -verdict as the second run's node does.
func judged(t *testing.T, dir, plan, id string) (string, int) {
	t.Helper()
	var out, errs bytes.Buffer
	code := run([]string{"-dir", dir, "-plan", plan, "-verdict", id, "-node", "node-b"}, &out, &errs)
	if errs.Len() > 0 {
		t.Log(errs.String())
	}
	return out.String(), code
}

// timed is a failed Go testcase of m/a that took seconds and printed what.
func timed(name, seconds, what string) string {
	return `<testcase classname="m/a" name="` + name + `" time="` + seconds + `"><failure message="Failed">=== RUN   ` +
		name + "\n    x_test.go:3: " + what + "\n--- FAIL: " + name + " (" + seconds + "s)\n</failure></testcase>"
}

func took(name, seconds string) string {
	return `<testcase classname="m/a" name="` + name + `" time="` + seconds + `"></testcase>`
}

// twoFailures is a go shard of package m/a whose TestA, by its subtest, and
// TestB failed on node-a, decided for a second opinion.
func twoFailures(t *testing.T) (dir, plan string) {
	t.Helper()
	repo := t.TempDir()
	write(t, repo, "go.mod", "module m\n")
	write(t, repo, "a/other_test.go", "package a\n\nfunc TestC(t *testing.T) {}\n")
	write(t, repo, "a/a_test.go", "package a\n\nfunc TestA(t *testing.T) {}\n")
	write(t, repo, "a/b_test.go", "package a\n\nfunc TestB(t *testing.T) {}\n")
	dir, plan = t.TempDir(), writePlan(t, "go-01")
	write(t, dir, "status-go-01.txt", "failed\n")
	write(t, dir, "junit-go-01.xml", junit(suite("m/a",
		timed("TestA/one", "1.5", "want 1, got\t2"),
		`<testcase classname="m/a" name="TestA" time="1.6"><failure message="Failed">=== RUN   TestA`+"\n--- FAIL: TestA (1.6s)\n</failure></testcase>",
		timed("TestB", "2.0", "slow node"),
		took("TestC", "0.1"))))
	cover(t, dir, "go-01", "a")
	decided(t, repo, dir, plan, "go-01")
	return dir, plan
}

// ranAgain leaves what the second run of the shard leaves.
func ranAgain(t *testing.T, dir, id, status string, suites ...string) {
	t.Helper()
	write(t, secondDir(dir, id), "junit-"+id+".xml", junit(suites...))
	write(t, secondDir(dir, id), "status-"+id+".txt", status+"\n")
	cover(t, secondDir(dir, id), id, "b")
}

func table(t *testing.T, dir, id string) []string {
	t.Helper()
	return strings.Split(strings.TrimSuffix(read(t, dir, "second-opinion-"+id+".tsv"), "\n"), "\n")
}

func TestASecondRunThatPassesListsEachTestAndMakesTheShardGreen(t *testing.T) {
	dir, plan := twoFailures(t)
	ranAgain(t, dir, "go-01", "green", suite("m/a",
		took("TestA/one", "0.5"), took("TestA/two", "0.2"), took("TestA", "0.8"), took("TestB", "1.25")))
	out, code := judged(t, dir, plan, "go-01")
	wantLines(t, out,
		"passed on a second node: m/a: TestA/one (failed on node-a, passed on node-b): x_test.go:3: want 1, got 2",
		"passed on a second node: m/a: TestB (failed on node-a, passed on node-b): x_test.go:3: slow node")
	if code != 0 {
		t.Errorf("exit %d, want 0", code)
	}
	want := []string{
		"test\tfile\tfirst node\tsecond node\toutcome\tfirst seconds\tsecond seconds\tfirst failure",
		"m/a: TestA/one\ta/a_test.go\tnode-a\tnode-b\tpassed\t1.500\t0.500\tx_test.go:3: want 1, got 2",
		"m/a: TestB\ta/b_test.go\tnode-a\tnode-b\tpassed\t2.000\t1.250\tx_test.go:3: slow node",
	}
	if got := table(t, dir, "go-01"); !slices.Equal(got, want) {
		t.Errorf("table\n%q\nwant\n%q", got, want)
	}

	out, code = merged(t, dir, plan)
	if code != 0 || !strings.Contains(out, "1/1 shards passed") {
		t.Errorf("exit %d: %s", code, out)
	}
	if got := read(t, dir, passedAgainFile); got != "go-01\n" {
		t.Errorf("%s holds %q, want the shard", passedAgainFile, got)
	}
	// Each test once, the parent too, none failed, and the passed subtests the
	// first run did not report are not added.
	got := tests(t, dir, "junit-go.xml")
	if len(got) != 4 || got["m/a/m/a/TestA"] != 1 || got["m/a/m/a/TestA/one"] != 1 || got["m/a/m/a/TestB"] != 1 {
		t.Errorf("the merged report holds %v", got)
	}
	if report := read(t, dir, "junit-go.xml"); strings.Contains(report, "<failure") || !strings.Contains(report, `failures="0"`) {
		t.Errorf("a failure is left:\n%s", report)
	}
	// What the second run covered counts too.
	union := covered(textfmtOf(t, filepath.Join(dir, "covdata-go-01")))
	for block := range covered(textfmtOf(t, filepath.Join(secondDir(dir, "go-01"), "covdata-go-01"))) {
		union[block] = true
	}
	if got := covered(read(t, dir, "coverage-merged.out")); len(got) != len(union) {
		t.Errorf("merged profile covers %d blocks, want %d", len(got), len(union))
	}
}

func TestATestThatFailsAgainKeepsTheShardRedWithBothFailures(t *testing.T) {
	dir, plan := twoFailures(t)
	ranAgain(t, dir, "go-01", "failed", suite("m/a",
		took("TestA/one", "0.5"), took("TestA", "0.8"), timed("TestB", "3.0", "wrong again")))
	out, code := judged(t, dir, plan, "go-01")
	wantLines(t, out,
		"passed on a second node: m/a: TestA/one (failed on node-a, passed on node-b): x_test.go:3: want 1, got 2",
		"failed again: m/a: TestB (on node-a: x_test.go:3: slow node) (on node-b: x_test.go:3: wrong again)")
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	// A row of each outcome.
	rows := table(t, dir, "go-01")
	if len(rows) != 3 || !strings.Contains(rows[1], "\tpassed\t") ||
		rows[2] != "m/a: TestB\ta/b_test.go\tnode-a\tnode-b\tfailed again\t2.000\t3.000\tx_test.go:3: slow node" {
		t.Errorf("table %q", rows)
	}

	out, code = merged(t, dir, plan)
	if code != 1 || !strings.Contains(out, "shard go-01 did not pass: failed") {
		t.Errorf("exit %d: %s", code, out)
	}
	// The first failure of the test that failed again stays in the report, the
	// second one in the second run's; the others' are cleared.
	report := read(t, dir, "junit-go.xml")
	if strings.Count(report, "<failure") != 1 || !strings.Contains(report, "slow node") || !strings.Contains(report, `failures="1"`) {
		t.Errorf("the merged report:\n%s", report)
	}
	if !strings.Contains(read(t, dir, "second/go-01/junit-go-01.xml"), "wrong again") {
		t.Error("the second failure is gone")
	}
}

// A second run that says green but did not run a selected test, or skipped it,
// does not pass the shard; nor does one that is red for another test.
func TestOnlyAGreenSecondRunThatPassedEveryTestPassesTheShard(t *testing.T) {
	for name, c := range map[string]struct {
		status string
		cases  []string
		code   int
	}{
		"a test not run": {"green", []string{took("TestA/one", "1"), took("TestA", "1")}, 1},
		"a test skipped": {"green", []string{took("TestA/one", "1"), took("TestA", "1"),
			`<testcase classname="m/a" name="TestB"><skipped/></testcase>`}, 1},
		"another test red": {"failed", []string{took("TestA/one", "1"), timed("TestA/two", "1", "new"),
			took("TestB", "1")}, 0},
	} {
		dir, plan := twoFailures(t)
		ranAgain(t, dir, "go-01", c.status, suite("m/a", c.cases...))
		if out, code := judged(t, dir, plan, "go-01"); code != c.code {
			t.Errorf("%s: -verdict exits %d, want %d: %s", name, code, c.code, out)
		}
		if out, code := merged(t, dir, plan); code != 1 || !strings.Contains(out, "0/1 shards passed") {
			t.Errorf("%s: the merge says %d: %s", name, code, out)
		}
		if anyExists(dir, []string{passedAgainFile}) {
			t.Errorf("%s: the shard is listed as passed on a second node", name)
		}
	}
}

// A second run that was cut, or left no report, says nothing of any test.
func TestASecondRunThatDidNotEndHasNoVerdict(t *testing.T) {
	for name, spoil := range map[string]string{"no status": "status-go-01.txt", "no report": "junit-go-01.xml"} {
		dir, plan := twoFailures(t)
		ranAgain(t, dir, "go-01", "green", suite("m/a", took("TestA/one", "1"), took("TestB", "1")))
		if err := os.Remove(filepath.Join(secondDir(dir, "go-01"), spoil)); err != nil {
			t.Fatal(err)
		}
		out, code := judged(t, dir, plan, "go-01")
		if code != 1 || !strings.Contains(out, "no verdict on shard go-01") {
			t.Errorf("%s: exit %d: %s", name, code, out)
		}
		if _, err := os.Stat(filepath.Join(dir, "second-opinion-go-01.tsv")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: a table was written (%v)", name, err)
		}
		if out, _ := merged(t, dir, plan); !strings.Contains(out, "0/1 shards passed") {
			t.Errorf("%s: %s", name, out)
		}
	}
	// And a verdict on a shard that got no second opinion cannot be given.
	if _, code := judged(t, t.TempDir(), writePlan(t, "go-01"), "go-01"); code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
}

// The second run of a features shard numbers only the rows it ran, so its names
// need not be the first run's; and an e2e test is told by its file and title.
func TestTestsThatPassedOnASecondNodeAreCountedOnceAndNotDoubled(t *testing.T) {
	dir, plan, inventory := fixtureRun(t)
	repo := t.TempDir()
	write(t, repo, "features/f.feature", "Feature: F\n\n  Scenario Outline: rows\n    Given <n>\n\n    Examples:\n      | n |\n      | 1 |\n      | 2 |\n")
	failedRow := `<testcase name="rows #2" status="failed" time="4"><failure message="no 2"></failure></testcase>`
	godog(t, dir, "features-sqlite-01", "failed", "F", pass("rows #1"), failedRow)
	write(t, dir, "junit-features-sqlite-01-gotestsum.xml", junit(suite("m/features",
		goFail("m/features", "TestFeatures/rows#01"), goFail("m/features", "TestFeatures"))))
	spec := func(children string) string {
		return `<testcase name="two" classname="x.spec.ts" time="3"><properties><property name="shard-plan-title-id" value="two"></property></properties>` +
			children + `</testcase>`
	}
	write(t, dir, "junit-e2e-02.xml", junit(specSuite("x.spec.ts", spec(`<failure message="timed out"><![CDATA[</failure> quoted]]></failure>`))))
	write(t, dir, "status-e2e-02.txt", "failed\n")
	for _, id := range []string{"features-sqlite-01", "e2e-02"} {
		decided(t, repo, dir, plan, id)
	}
	if got := read(t, dir, "second/features-sqlite-01/selected"); got != "features/f.feature:9\n" {
		t.Fatalf("selected %q", got)
	}
	// Alone, the second row is "rows".
	godog(t, secondDir(dir, "features-sqlite-01"), "features-sqlite-01", "green", "F", `<testcase name="rows" status="passed" time="2"></testcase>`)
	ranAgain(t, dir, "e2e-02", "green", specSuite("x.spec.ts", spec("")))
	for id, want := range map[string]string{
		"features-sqlite-01": "F: rows #2\tfeatures/f.feature\tnode-a\tnode-b\tpassed\t4.000\t2.000\tno 2",
		"e2e-02":             "x.spec.ts: two\te2e/x.spec.ts\tnode-a\tnode-b\tpassed\t3.000\t3.000\ttimed out",
	} {
		if out, code := judged(t, dir, plan, id); code != 0 {
			t.Fatalf("%s: exit %d: %s", id, code, out)
		}
		if rows := table(t, dir, id); len(rows) != 2 || rows[1] != want {
			t.Errorf("%s: %q, want %q", id, rows, want)
		}
	}

	out, code := checked(t, dir, plan, inventory)
	wantLines(t, out, "the same tests as the commit: 0 missing, 0 doubled, 0 unexpected")
	if code != 0 {
		t.Errorf("exit %d, want 0", code)
	}
	out, code = merged(t, dir, plan)
	if code != 0 || !strings.Contains(out, "6/6 shards passed") {
		t.Errorf("exit %d: %s", code, out)
	}
	for _, name := range []string{sqliteMerged, sqliteGotestsum, e2eReport} {
		report := read(t, dir, name)
		if strings.Contains(report, "<failure") || strings.Contains(report, `status="failed"`) || strings.Contains(report, "quoted") {
			t.Errorf("%s keeps a failure:\n%s", name, report)
		}
	}
	if got := tests(t, dir, sqliteMerged); got["F/F/rows #1"] != 1 || got["F/F/rows #2"] != 1 || len(got) != 2 {
		t.Errorf("the SQLite report holds %v", got)
	}
}

// Of two failed rows of one outline, the second run's numbers pair them in the
// order of the file; with another number of them, none passed.
func TestRowsAreToldApartByTheirOrder(t *testing.T) {
	row := func(name, status string) junitCase { return junitCase{Name: name, Status: status} }
	for name, c := range map[string]struct {
		ran    []junitCase
		passed []string
	}{
		"both pass":        {[]junitCase{row("r #1", "passed"), row("r #2", "passed")}, []string{"r #3", "r #10"}},
		"the later fails":  {[]junitCase{row("r #2", "failed"), row("r #1", "passed")}, []string{"r #3"}},
		"one row was lost": {[]junitCase{row("r", "passed")}, nil},
		"a row too many":   {[]junitCase{row("r #1", "passed"), row("r #2", "passed"), row("r #3", "passed")}, nil},
	} {
		o := opinion{passed: map[caseKey]bool{}, tests: []again{
			{firstFailure: firstFailure{Group: "F", Name: "r #10"}}, {firstFailure: firstFailure{Group: "F", Name: "r #3"}},
		}}
		ran := map[caseKey][]junitCase{}
		for _, r := range c.ran {
			ran[caseKey{group: "F", name: r.Name}] = []junitCase{r}
		}
		o.matchScenarios(ran)
		var passed []string
		for _, a := range o.tests {
			if a.passed {
				passed = append(passed, a.Name)
			}
		}
		slices.Sort(passed)
		slices.Sort(c.passed)
		if !slices.Equal(passed, c.passed) {
			t.Errorf("%s: passed %q, want %q", name, passed, c.passed)
		}
	}
}

// The build's summary lists what each shard's table holds, by test: a test that
// passed on the second node as such, one that failed there again among the
// failures.
func TestTheSummaryListsTheTestsASecondNodeRan(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "second-opinion-go-01.tsv", opinion{node: "node-a", second: "node-b", tests: []again{
		{firstFailure: firstFailure{Group: "m/a", Name: "TestA", Message: "slow node"}, passed: true},
		{firstFailure: firstFailure{Group: "m/a", Name: "TestB", Message: "want 1"}},
	}}.table())
	write(t, dir, "distributed/timing.md", "| unit | result | attempt | node | queue (min) | run (min) | outcome |\n"+
		"| go-01 | fail | 1 | node-a | 0.1 | 1.0 | fail:1 |\n"+
		"| go-01 second opinion | fail | 1 | node-b | 0.1 | 1.0 | fail:1 |\n")
	out, err := exec.Command("sh", "../summary.sh", dir).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, want := range []string{
		"#### failures\n\n- go-01 (test): m/a: TestB failed on node-a and again on node-b: want 1\n\n",
		"#### passed on a second node or on Playwright's retry\n\nOn a second node:\n\n- m/a: TestA (node-a, then node-b): slow node\n",
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the summary lacks %q:\n%s", want, out)
		}
	}
}
