package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The commit of the fixtures: two Go packages, a feature file with an outline
// of two rows and one scenario for Postgres alone, a spec file the plan splits
// in two, and a Vitest file.
const (
	checkedPlan = `{"build": "main #1", "shards": [
		{"id": "go-01", "kind": "go", "members": ["./a"]},
		{"id": "go-02", "kind": "go", "members": ["./b"]},
		{"id": "features-sqlite-01", "kind": "features-sqlite", "members": ["features/f.feature"]},
		{"id": "features-postgres-01", "kind": "features-postgres", "members": ["features/f.feature"]},
		{"id": "e2e-01", "kind": "e2e", "members": ["e2e/x.spec.ts"], "tests": ["group › one \\u0007"]},
		{"id": "e2e-02", "kind": "e2e", "members": ["e2e/x.spec.ts"], "rest": true}
	]}`
	checkedInventory = `{"module": "m",
		"go": {"m/a": {"TestA": 1, "TestSkipped": 1}, "m/b": {"TestB": 1}},
		"scenarios": {
			"sqlite": {"features/f.feature": {"feature": "F", "tests": {"rows": 2}}},
			"postgres": {"features/f.feature": {"feature": "F", "tests": {"rows": 2, "only postgres": 1}}}},
		"playwright": {"chromium": {"x.spec.ts": {"group › one ": 1, "two": 1}}},
		"vitest": {"src/v.test.ts": {"v > adds": 1}}}`
)

// The reports the shards of the fixtures leave.
var (
	goOne        = suite("m/a", pass("TestA"), pass("TestA/sub"), `<testcase name="TestSkipped"><skipped/></testcase>`)
	goTwo        = suite("m/b", pass("TestB"))
	rows         = []string{pass("rows #1"), pass("rows #2")}
	postgresRows = append([]string{pass("only postgres")}, rows...)
	specOne      = specSuite("x.spec.ts",
		`<testcase name="group › one " classname="x.spec.ts"><flakyFailure message="first try">t</flakyFailure></testcase>`)
	specTwo = specSuite("x.spec.ts", pass("two"))
)

func specSuite(file string, cases ...string) string {
	return strings.Replace(suite(file, cases...), `<testsuite `, `<testsuite hostname="chromium" `, 1)
}

// fixtureRun is the results directory of a build of the fixtures' commit in
// which every shard passed, and its plan and inventory.
func fixtureRun(t *testing.T) (dir, plan, inventory string) {
	t.Helper()
	dir, config := t.TempDir(), t.TempDir()
	write(t, config, "shards.json", checkedPlan)
	write(t, config, "inventory.json", checkedInventory)
	green(t, dir, "go-01", []string{"a"}, goOne)
	green(t, dir, "go-02", []string{"b"}, goTwo)
	godog(t, dir, "features-sqlite-01", "green", "F", rows...)
	godog(t, dir, "features-postgres-01", "green", "F", postgresRows...)
	for id, specs := range map[string]string{"e2e-01": specOne, "e2e-02": specTwo} {
		write(t, dir, "junit-"+id+".xml", junit(specs))
		write(t, dir, "status-"+id+".txt", "green\n")
	}
	write(t, dir, vitestReport, junit(suite("src/v.test.ts", pass("v &gt; adds"))))
	write(t, dir, "status-vitest.txt", "green\n")
	return dir, filepath.Join(config, "shards.json"), filepath.Join(config, "inventory.json")
}

// checked merges the directory's results and compares them with the inventory.
func checked(t *testing.T, dir, plan, inventory string) (string, int) {
	t.Helper()
	merged(t, dir, plan)
	var out, errs bytes.Buffer
	code := run([]string{"-dir", dir, "-plan", plan, "-inventory", inventory}, &out, &errs)
	if errs.Len() > 0 {
		t.Log(errs.String())
	}
	return out.String(), code
}

func wantLines(t *testing.T, out string, lines ...string) {
	t.Helper()
	got := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if strings.Join(got, "\n") != strings.Join(lines, "\n") {
		t.Errorf("the check said\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(lines, "\n"))
	}
}

func TestARetriedAndASkippedTestAreNeitherDoubledNorMissing(t *testing.T) {
	dir, plan, inventory := fixtureRun(t)
	out, code := checked(t, dir, plan, inventory)
	wantLines(t, out, "the same tests as the commit: 0 missing, 0 doubled, 0 unexpected")
	if code != 0 {
		t.Errorf("exit %d, want 0", code)
	}
}

func TestATestMissingFromTheReportOfPassedShardsIsNamed(t *testing.T) {
	dir, plan, inventory := fixtureRun(t)
	write(t, dir, "junit-go-01.xml", junit(suite("m/a", pass("TestA"))))
	write(t, dir, "junit-features-postgres-01.xml", junit(suite("F", pass("rows #1"))))
	write(t, dir, "junit-e2e-01.xml", junit())
	write(t, dir, "junit-e2e-02.xml", junit())
	write(t, dir, vitestReport, junit())
	out, code := checked(t, dir, plan, inventory)
	wantLines(t, out,
		"missing: go m/a: TestSkipped: 0 in the report, 1 expected (shard go-01 passed)",
		// Each part of the split spec is named for its own test.
		"missing: playwright chromium x.spec.ts: group › one : 0 in the report, 1 expected (shard e2e-01 passed)",
		"missing: playwright chromium x.spec.ts: two: 0 in the report, 1 expected (shard e2e-02 passed)",
		"missing: postgres F: only postgres: 0 in the report, 1 expected (shard features-postgres-01 passed)",
		"missing: postgres F: rows: 1 in the report, 2 expected (shard features-postgres-01 passed)",
		"missing: vitest src/v.test.ts: v > adds: 0 in the report, 1 expected (shard vitest passed)",
		"the same tests as the commit: 6 missing, 0 doubled, 0 unexpected")
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
}

func TestATestInTwoShardsIsNamedASubtestIncluded(t *testing.T) {
	dir, plan, inventory := fixtureRun(t)
	// go-02 ran a test and a subtest of go-01's package too, and the SQLite
	// shard's scenarios are reported by two shards.
	write(t, dir, "junit-go-02.xml", junit(goTwo, suite("m/a", pass("TestA"), pass("TestA/sub"))))
	write(t, dir, "junit-features-sqlite-01-serial.xml", junit(suite("F", rows...)))
	write(t, dir, "junit-e2e-02.xml", junit(specTwo, specOne))
	out, code := checked(t, dir, plan, inventory)
	wantLines(t, out,
		"doubled: go m/a: TestA: 2 in the report, 1 expected",
		"doubled: go m/a: TestA/sub: 2 in the report, 1 expected",
		"doubled: playwright chromium x.spec.ts: group › one : 2 in the report, 1 expected",
		"doubled: sqlite F: rows: 4 in the report, 2 expected",
		"the same tests as the commit: 0 missing, 5 doubled, 0 unexpected")
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
}

func TestASubtestAloneInTwoShardsIsNamed(t *testing.T) {
	dir, plan, inventory := fixtureRun(t)
	write(t, dir, "junit-go-02.xml", junit(goTwo, suite("m/a", pass("TestA/sub"))))
	out, code := checked(t, dir, plan, inventory)
	wantLines(t, out,
		"doubled: go m/a: TestA/sub: 2 in the report, 1 expected",
		"the same tests as the commit: 0 missing, 1 doubled, 0 unexpected")
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
}

func TestATestTheCommitHasNotIsNamed(t *testing.T) {
	dir, plan, inventory := fixtureRun(t)
	write(t, dir, "junit-go-02.xml", junit(suite("m/b", pass("TestB"), pass("TestNew"))))
	out, code := checked(t, dir, plan, inventory)
	wantLines(t, out,
		"unexpected: go m/b: TestNew: 1 in the report, 0 expected (shard go-02 passed)",
		"the same tests as the commit: 0 missing, 0 doubled, 1 unexpected")
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
}

func TestWhatAShardThatDidNotPassLacksIsExplainedByIt(t *testing.T) {
	dir, plan, inventory := fixtureRun(t)
	// go-01 failed and says TestMain; the Postgres shard left only what `go
	// test` saw; the cut spec shard left its partial file; Vitest did not end.
	write(t, dir, "junit-go-01.xml", junit(suite("m/a", fail("TestMain"))))
	write(t, dir, "status-go-01.txt", "failed\n")
	write(t, dir, "status-features-postgres-01.txt", "failed\n")
	for _, name := range []string{
		"junit-features-postgres-01.xml", "junit-e2e-01.xml", "status-e2e-01.txt", "status-vitest.txt", vitestReport,
	} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	write(t, dir, "junit-e2e-01-partial.xml", junit(suite(partialSuite, pass("group › one "))))
	out, code := checked(t, dir, plan, inventory)
	wantLines(t, out,
		"1 test(s) missing or unexpected in e2e-01, which did not pass",
		"3 test(s) missing or unexpected in features-postgres-01, which did not pass",
		"3 test(s) missing or unexpected in go-01, which did not pass",
		"1 test(s) missing or unexpected in vitest, which did not pass",
		"the same tests as the commit but for 8 in shards that did not pass: 0 missing, 0 doubled, 0 unexpected")
	if code != 0 {
		t.Errorf("exit %d, want 0: the failed shards already fail the build", code)
	}

	// A failed shard explains nothing of another's tests.
	write(t, dir, "junit-go-02.xml", junit())
	out, code = checked(t, dir, plan, inventory)
	if code != 1 || !strings.Contains(out, "missing: go m/b: TestB: 0 in the report, 1 expected (shard go-02 passed)") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

// Of a split package, the part that lists a test owns it and the rest part every
// other one, so that a part that failed explains nothing of another's.
func TestAPartOfAPackageExplainsItsOwnTestsAlone(t *testing.T) {
	dir, _, inventory := fixtureRun(t)
	split := strings.Replace(checkedPlan, `{"id": "go-01", "kind": "go", "members": ["./a"]}`,
		`{"id": "go-01", "kind": "go", "members": ["./a"], "tests": ["TestA"]}, {"id": "go-03", "kind": "go", "members": ["./a"], "rest": true}`, 1)
	plan := filepath.Join(t.TempDir(), "shards.json")
	write(t, filepath.Dir(plan), "shards.json", split)
	write(t, dir, "junit-go-01.xml", junit(suite("m/a", pass("TestA"), pass("TestA/sub"))))
	green(t, dir, "go-03", []string{"a"}, suite("m/a", `<testcase name="TestSkipped"><skipped/></testcase>`))
	out, code := checked(t, dir, plan, inventory)
	wantLines(t, out, "the same tests as the commit: 0 missing, 0 doubled, 0 unexpected")
	if code != 0 {
		t.Errorf("exit %d for a whole split run, want 0", code)
	}

	write(t, dir, "junit-go-01.xml", junit(suite("m/a", fail("TestMain"))))
	write(t, dir, "status-go-01.txt", "failed\n")
	write(t, dir, "junit-go-03.xml", junit())
	out, code = checked(t, dir, plan, inventory)
	if code != 1 || !strings.Contains(out, "missing: go m/a: TestSkipped: 0 in the report, 1 expected (shard go-03 passed)") ||
		!strings.Contains(out, "1 test(s) missing or unexpected in go-01, which did not pass") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

func TestAComparisonThatCannotBeMadeExitsTwo(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, dir, inventory string){
		"no inventory": func(t *testing.T, _, inventory string) { write(t, inventory, "../inventory.json", "") },
		"an unknown field": func(t *testing.T, _, inventory string) {
			write(t, inventory, "../inventory.json", `{"other": 1}`)
		},
		"a kind without": func(t *testing.T, _, inventory string) {
			write(t, inventory, "../inventory.json", `{"module": "m"}`)
		},
		"an unread report":  func(t *testing.T, dir, _ string) { write(t, dir, vitestReport, "<testsuites><testsuite") },
		"a report unopened": func(t *testing.T, dir, _ string) { write(t, dir, vitestReport+"/x", "") },
	} {
		dir, plan, inventory := fixtureRun(t)
		if name == "a report unopened" {
			if err := os.Remove(filepath.Join(dir, vitestReport)); err != nil {
				t.Fatal(err)
			}
		}
		spoil(t, dir, inventory)
		if out, code := checked(t, dir, plan, inventory); code != 2 {
			t.Errorf("%s: exit %d, want 2:\n%s", name, code, out)
		}
	}
}

// The inventory is another program's file: what it writes must be what the
// check reads.
func TestTheCheckReadsWhatTheInventoryToolWrites(t *testing.T) {
	repo, dir := t.TempDir(), t.TempDir()
	for name, body := range map[string]string{
		"go.mod":             "module m\n\ngo 1.26\n",
		"a/a_test.go":        "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { _ = t }\n",
		"features/f.feature": "Feature: F\n  Scenario: rows\n    Given a step\n",
		"list.xml":           junit(specSuite("x.spec.ts", pass("two"))),
		"list.json":          `[{"name": "v > adds", "file": "` + filepath.ToSlash(filepath.Join(repo, "web/src/v.test.ts")) + `"}]`,
	} {
		write(t, repo, name, body)
	}
	inventory := filepath.Join(dir, "inventory.json")
	cmd := exec.Command("go", "run", "../testinventory", "-repo", repo,
		"-playwright", filepath.Join(repo, "list.xml"), "-vitest", filepath.Join(repo, "list.json"), "-out", inventory)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	read, err := readInventory(inventory)
	if err != nil {
		t.Fatal(err)
	}
	want := map[testKey]int{
		{setGo, "", "m/a", "TestA"}:                     1,
		{setSQLite, "", "F", "rows"}:                    1,
		{setPostgres, "", "F", "rows"}:                  1,
		{setPlaywright, "chromium", "x.spec.ts", "two"}: 1,
		{setVitest, "", "src/v.test.ts", "v > adds"}:    1,
	}
	for k, n := range read.expected() {
		if want[k] != n {
			t.Errorf("%s: %d, want %d", k, n, want[k])
		}
		delete(want, k)
	}
	if len(want) != 0 {
		t.Errorf("not listed: %v", want)
	}
}

// ci/shard-check.sh is the one command: it lists the checkout it lies in and
// compares a results directory with that. npm and npx stand in, so that the
// test needs no Node packages; the Go tests and scenarios are this repository's.
func TestShardCheckListsTheCommitAndCompares(t *testing.T) {
	stubs := t.TempDir()
	write(t, stubs, "npm", "#!/bin/sh\nexit 0\n")
	write(t, stubs, "npx", `#!/bin/sh
case "$1 $2" in
    "playwright test")
        [ "$3 $4" = "--list --reporter=junit" ] || exit 1
        cp "$STUB_PLAYWRIGHT" "$PLAYWRIGHT_JUNIT_OUTPUT_NAME" ;;
    "vitest list")
        [ "$3" = --no-staticParse ] || exit 1
        here=$(pwd)
        printf '[{"name": "v > adds", "file": "%s/src/v.test.ts"}]' "$here" > "${4#--json=}" ;;
    *) exit 1 ;;
esac
`)
	for _, name := range []string{"npm", "npx"} {
		if err := os.Chmod(filepath.Join(stubs, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	script := func(spec string) (string, int) {
		dir := t.TempDir()
		write(t, stubs, "list.xml", junit(specSuite(spec, pass("a test"))))
		cmd := exec.Command("sh", "../shard-check.sh", dir)
		cmd.Env = append(os.Environ(), "PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"),
			"STUB_PLAYWRIGHT="+filepath.Join(stubs, "list.xml"))
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		switch {
		case errors.As(err, &exit):
			return string(out), exit.ExitCode()
		case err != nil:
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "test-inventory.json")); err != nil {
			t.Error(err)
		}
		return string(out), 0
	}
	// Nothing ran, so no shard passed and each lacks its own tests.
	out, code := script("a11y.spec.ts")
	if code != 0 || !strings.Contains(out, "in go-01, which did not pass") || !strings.Contains(out, ": 0 missing, 0 doubled, 0 unexpected") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	// A spec that no shard of the plan runs is nobody's to explain.
	out, code = script("no-shard.spec.ts")
	want := "missing: playwright chromium no-shard.spec.ts: a test: 0 in the report, 1 expected (no shard of the plan runs it)"
	if code != 1 || !strings.Contains(out, want) {
		t.Errorf("exit %d, want 1 and %q:\n%s", code, want, out)
	}
}
