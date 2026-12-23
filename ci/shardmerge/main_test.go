package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// writePlan writes a plan of the named shards, each of the kind its id begins with.
func writePlan(t *testing.T, ids ...string) string {
	t.Helper()
	var shards []string
	for _, id := range ids {
		kind := id[:strings.LastIndex(id, "-")]
		shards = append(shards, `{"id": "`+id+`", "kind": "`+kind+`", "members": ["x"]}`)
	}
	dir := t.TempDir()
	write(t, dir, "shards.json", `{"build": "main #1", "shards": [`+strings.Join(shards, ",")+`]}`)
	return filepath.Join(dir, "shards.json")
}

func suite(name string, cases ...string) string {
	return `<testsuite name="` + name + `" tests="` + strconv.Itoa(len(cases)) + `" time="1.5">` + strings.Join(cases, "") + `</testsuite>`
}

func junit(suites ...string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>` + "\n<testsuites>" + strings.Join(suites, "\n") + "</testsuites>\n"
}

func pass(name string) string { return `<testcase name="` + name + `"></testcase>` }

func fail(name string) string {
	return `<testcase name="` + name + `"><failure message="boom">boom</failure></testcase>`
}

// coverProgram is a program of three functions, built once with -cover; which
// of them a run covers is its arguments' choice.
var coverProgram struct {
	once sync.Once
	dir  string
	bin  string
	err  error
}

func TestMain(m *testing.M) {
	code := m.Run()
	if coverProgram.dir != "" {
		_ = os.RemoveAll(coverProgram.dir)
	}
	os.Exit(code)
}

func buildCoverProgram() (dir, bin string, err error) {
	dir, err = os.MkdirTemp("", "shardmerge-cover")
	if err != nil {
		return "", "", err
	}
	source := `package main

import "os"

func a() { println("a") }

func b() { println("b") }

func c() { println("c") }

func main() {
	for _, arg := range os.Args[1:] {
		switch arg {
		case "a":
			a()
		case "b":
			b()
		case "c":
			c()
		}
	}
}
`
	for name, body := range map[string]string{"go.mod": "module example.test/cover\n\ngo 1.22\n", "main.go": source} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			return dir, "", err
		}
	}
	bin = filepath.Join(dir, "cover")
	cmd := exec.Command("go", "build", "-cover", "-o", bin, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		return dir, "", errors.New(string(out))
	}
	return dir, bin, nil
}

// cover leaves in dir/covdata-<id> what a run of the program with args covers.
func cover(t *testing.T, dir, id string, args ...string) {
	t.Helper()
	p := &coverProgram
	p.once.Do(func() { p.dir, p.bin, p.err = buildCoverProgram() })
	if p.err != nil {
		t.Fatal(p.err)
	}
	covdata := filepath.Join(dir, "covdata-"+id)
	if err := os.MkdirAll(covdata, 0o750); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(p.bin, args...)
	cmd.Env = append(os.Environ(), "GOCOVERDIR="+covdata)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// green leaves in dir what a go shard that passed leaves.
func green(t *testing.T, dir, id string, args []string, suites ...string) {
	t.Helper()
	write(t, dir, "junit-"+id+".xml", junit(suites...))
	write(t, dir, "status-"+id+".txt", "green\n")
	cover(t, dir, id, args...)
}

func merged(t *testing.T, dir, plan string) (string, int) {
	t.Helper()
	var out, errs bytes.Buffer
	code := run([]string{"-dir", dir, "-plan", plan}, &out, &errs)
	if errs.Len() > 0 {
		t.Log(errs.String())
	}
	return out.String(), code
}

// tests counts the testcases of a merged file as "suite/classname/name", and
// checks the totals of its root.
func tests(t *testing.T, dir, name string) map[string]int {
	t.Helper()
	var doc struct {
		Tests    int `xml:"tests,attr"`
		Failures int `xml:"failures,attr"`
		Suites   []struct {
			Name  string `xml:"name,attr"`
			Cases []struct {
				Name      string    `xml:"name,attr"`
				ClassName string    `xml:"classname,attr"`
				Failure   *struct{} `xml:"failure"`
			} `xml:"testcase"`
		} `xml:"testsuite"`
	}
	if err := xml.Unmarshal([]byte(read(t, dir, name)), &doc); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	cases, failures := 0, 0
	for _, s := range doc.Suites {
		for _, c := range s.Cases {
			counts[s.Name+"/"+c.ClassName+"/"+c.Name]++
			cases++
			if c.Failure != nil {
				failures++
			}
		}
	}
	if doc.Tests != cases || doc.Failures != failures {
		t.Errorf("%s: root says %d tests, %d failures; it holds %d and %d", name, doc.Tests, doc.Failures, cases, failures)
	}
	return counts
}

// covered is the set of blocks a profile says were run.
func covered(profile string) map[string]bool {
	set := map[string]bool{}
	for _, line := range strings.Split(profile, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[2] != "0" {
			set[fields[0]] = true
		}
	}
	return set
}

func textfmtOf(t *testing.T, covdata string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "p.out")
	if said, err := exec.Command("go", "tool", "covdata", "textfmt", "-i="+covdata, "-o="+out).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, said)
	}
	return read(t, filepath.Dir(out), "p.out")
}

func TestThreeShardsMergeIntoOneReportAndTheUnionOfTheirCoverage(t *testing.T) {
	dir := t.TempDir()
	plan := writePlan(t, "go-01", "go-02", "go-03")
	green(t, dir, "go-01", []string{"a"}, suite("m/pkg1", pass("TestOne"), pass("TestSame")))
	green(t, dir, "go-02", []string{"b"}, suite("m/pkg2", pass("TestTwo"), pass("TestSame")))
	green(t, dir, "go-03", []string{"c"}, suite("m/pkg3", pass("TestThree")), suite("m/pkg4", pass("TestFour/sub")))
	write(t, dir, "junit-vitest.xml", junit())

	// Twice: a second merge of the same directory adds nothing.
	for range 2 {
		out, code := merged(t, dir, plan)
		if code != 0 || out != "3/3 shards passed\n" {
			t.Fatalf("exit %d, output %q", code, out)
		}
	}

	want := map[string]int{
		"m/pkg1//TestOne": 1, "m/pkg1//TestSame": 1, "m/pkg2//TestTwo": 1, "m/pkg2//TestSame": 1,
		"m/pkg3//TestThree": 1, "m/pkg4//TestFour/sub": 1,
	}
	for _, name := range []string{"junit-go.xml", "junit-merged/junit-go.xml"} {
		if got := tests(t, dir, name); !maps.Equal(got, want) {
			t.Errorf("%s holds %v, want each of %v", name, got, want)
		}
	}

	union := map[string]bool{}
	for _, id := range []string{"go-01", "go-02", "go-03"} {
		maps.Copy(union, covered(textfmtOf(t, filepath.Join(dir, "covdata-"+id))))
	}
	got := covered(read(t, dir, "coverage-merged.out"))
	if !maps.Equal(got, union) {
		t.Errorf("merged profile covers %v, want the union %v", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(union)))
	}
	for _, id := range []string{"go-01", "go-02", "go-03"} {
		if one := covered(textfmtOf(t, filepath.Join(dir, "covdata-"+id))); len(one) >= len(union) {
			t.Errorf("%s alone covers the union, so the fixture proves nothing", id)
		}
	}
	summary := read(t, dir, "coverage-summary.txt")
	if !strings.Contains(summary, "example.test/cover ") || !strings.Contains(summary, "\nTOTAL ") || !strings.Contains(summary, "100.0%") {
		t.Errorf("coverage summary:\n%s", summary)
	}
}

func TestAShardWithNoResultsIsNamedAndNotPassed(t *testing.T) {
	dir := t.TempDir()
	plan := writePlan(t, "go-01", "go-02", "go-03")
	green(t, dir, "go-01", []string{"a"}, suite("m/pkg1", pass("TestOne")))
	green(t, dir, "go-02", []string{"b"}, suite("m/pkg2", pass("TestTwo")))
	out, code := merged(t, dir, plan)
	want := "shard go-03 did not pass: no results\nthe Vitest lane left no results\n2/3 shards passed\n"
	if code != 1 || out != want {
		t.Fatalf("exit %d, output %q, want 1 and %q", code, out, want)
	}
}

func TestAShardPassesOnlyOnItsOwnWordAndWithItsResults(t *testing.T) {
	dir := t.TempDir()
	plan := writePlan(t, "go-01", "go-02", "go-03", "go-04", "go-05", "e2e-01")
	one := suite("m/p", pass("T"))
	green(t, dir, "go-01", []string{"a"}, one)
	write(t, dir, "status-go-01.txt", "failed\n")
	green(t, dir, "go-02", []string{"a"}, one)
	if err := os.Remove(filepath.Join(dir, "status-go-02.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "junit-go-03.xml", junit(one))
	write(t, dir, "status-go-03.txt", "green\n")
	write(t, dir, "status-go-04.txt", "green\n")
	green(t, dir, "go-05", []string{"a"}, one)
	write(t, dir, "junit-go-05.xml", "<testsuites><testsuite name=\"cut")
	write(t, dir, "junit-e2e-01.xml", "<html></html>")
	write(t, dir, "status-e2e-01.txt", "green\n")
	out, code := merged(t, dir, plan)
	for _, line := range []string{
		"shard go-01 did not pass: failed\n",
		"shard go-02 did not pass: no verdict: it did not end\n",
		"shard go-03 did not pass: green, but it left no coverage data\n",
		"shard go-04 did not pass: green, but its JUnit file is missing\n",
		"shard go-05 did not pass: green, but junit-go-05.xml cannot be read: ",
		"shard e2e-01 did not pass: green, but junit-e2e-01.xml cannot be read: not a JUnit file\n",
		"\n0/6 shards passed\n",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("output lacks %q:\n%s", line, out)
		}
	}
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
}

// godog is a features shard's results: Godog's own file, where a scenario is
// under its feature, and gotestsum's view of the same run.
func godog(t *testing.T, dir, id, status, feature string, cases ...string) {
	t.Helper()
	write(t, dir, "junit-"+id+".xml", junit(suite(feature, cases...)))
	var subtests []string
	for _, c := range cases {
		subtests = append(subtests, strings.Replace(c, `name="`, `classname="m/features" name="TestFeatures/`, 1))
	}
	write(t, dir, "junit-"+id+"-gotestsum.xml", junit(suite("m/features", subtests...)))
	write(t, dir, "status-"+id+".txt", status+"\n")
	cover(t, dir, id, "a")
}

func shardMergeScript(t *testing.T, dir, plan string) (string, int) {
	t.Helper()
	cmd := exec.Command("sh", "../shard-merge.sh", dir, plan)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return string(out), exit.ExitCode()
	case err != nil:
		t.Fatal(err)
	}
	return string(out), 0
}

func TestAScenarioGreenOnSQLiteAndRedOnPostgresInOtherShardsIsALegDivergence(t *testing.T) {
	plan := writePlan(t, "features-sqlite-01", "features-sqlite-02", "features-postgres-01")
	for _, c := range []struct {
		name, status, scenario, divergence string
		exit                               int
	}{
		{"agreeing legs", "green", pass("raise an ask"), "", 0},
		{"red on postgres", "failed", fail("raise an ask"), "DIVERGENT Asks raise an ask: sqlite=green postgres=red\n", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			// The same name under another feature is another scenario.
			godog(t, dir, "features-sqlite-01", "green", "Notes", pass("raise an ask"))
			godog(t, dir, "features-sqlite-02", "green", "Asks", pass("raise an ask"))
			godog(t, dir, "features-postgres-01", c.status, "Asks", c.scenario)
			out, code := shardMergeScript(t, dir, plan)
			if code != c.exit {
				t.Fatalf("exit %d, want %d:\n%s", code, c.exit, out)
			}
			if got := read(t, dir, "leg-divergence.txt"); got != c.divergence {
				t.Errorf("leg-divergence.txt %q, want %q", got, c.divergence)
			}
			if !strings.Contains(out, c.divergence) {
				t.Errorf("the output does not name the divergence:\n%s", out)
			}
			count := map[string]string{"green": "3/3 shards passed", "failed": "2/3 shards passed"}[c.status]
			if !strings.Contains(out, count) {
				t.Errorf("output lacks %q:\n%s", count, out)
			}
		})
	}
}

func TestFeatureShardsMergeByLeg(t *testing.T) {
	dir := t.TempDir()
	plan := writePlan(t, "features-sqlite-01", "features-sqlite-02", "features-postgres-01")
	godog(t, dir, "features-sqlite-01", "green", "Asks &amp; answers", pass("one"))
	write(t, dir, "junit-features-sqlite-01-serial.xml", junit(suite("Health", pass("two"))))
	// Godog wrote nothing: the run was killed.
	godog(t, dir, "features-sqlite-02", "failed", "Notes", fail("three"))
	write(t, dir, "junit-features-sqlite-02.xml", "")
	godog(t, dir, "features-postgres-01", "green", "Asks &amp; answers", pass("one"))
	merged(t, dir, plan)

	want := map[string]int{
		"Asks & answers/Asks & answers/one": 1, "Health/Health/two": 1, "m/features/m/features/TestFeatures/three": 1,
	}
	if got := tests(t, dir, "junit-merged/junit-features.xml"); !maps.Equal(got, want) {
		t.Errorf("SQLite leg holds %v, want %v", got, want)
	}
	if got := tests(t, dir, "junit-merged/junit-features-postgres.xml"); len(got) != 1 || got["Asks & answers/Asks & answers/one"] != 1 {
		t.Errorf("Postgres leg holds %v", got)
	}
	// ci/shard-plan.sh takes its times from these.
	if got := tests(t, dir, "junit-features-gotestsum.xml"); len(got) != 2 {
		t.Errorf("SQLite subtests %v", got)
	}
	if got := tests(t, dir, "junit-features-postgres-gotestsum.xml"); len(got) != 1 {
		t.Errorf("Postgres subtests %v", got)
	}
}

func TestSpecShardsMergeACutRunsPartialResultsAndWhatPlaywrightWrote(t *testing.T) {
	dir := t.TempDir()
	plan := writePlan(t, "e2e-01", "e2e-02")
	title := "a \ufffe title \x01"
	property := `<testcase name="` + title + `"><properties><property name="shard-plan-title-id" value="x&#10;y"/></properties></testcase>`
	write(t, dir, "junit-e2e-01.xml", junit(suite("a.spec.ts", property)))
	write(t, dir, "status-e2e-01.txt", "green\n")
	// The whole of a run that ended stands in for its partial file.
	write(t, dir, "junit-e2e-01-partial.xml", junit(suite("a.spec.ts", pass("partial"))))
	write(t, dir, "junit-e2e-02-partial.xml", junit(suite("b.spec.ts", pass("done"), `<testcase name="later"><skipped/></testcase>`, `<testcase name="bad"><error/></testcase>`)))
	out, code := merged(t, dir, plan)
	if code != 1 || !strings.Contains(out, "shard e2e-02 did not pass: no verdict: it did not end\n") || !strings.Contains(out, "1/2 shards passed") {
		t.Fatalf("exit %d, output %q", code, out)
	}
	report := read(t, dir, "junit-playwright.xml")
	want := map[string]int{"a.spec.ts//a \ufffd title ?": 1, "b.spec.ts//done": 1, "b.spec.ts//later": 1, "b.spec.ts//bad": 1}
	if got := tests(t, dir, "junit-playwright.xml"); !maps.Equal(got, want) {
		t.Errorf("holds %v, want %v", got, want)
	}
	for _, part := range []string{`errors="1" skipped="1"`, `value="x&#10;y"`} {
		if !strings.Contains(report, part) {
			t.Errorf("report lacks %q:\n%s", part, report)
		}
	}
	for _, name := range []string{"junit-go.xml", "coverage-merged.out", "junit-merged"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s was written with no shard to give it", name)
		}
	}
}

// partialSpecs is the JUnit file e2e/partial-junit-reporter.ts keeps while a
// run goes on: one suite, with no time.
func partialSpecs(tests, failures int, cases ...string) string {
	counts := fmt.Sprintf(`tests="%d" failures="%d"`, tests, failures)
	return `<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
		`<testsuites name="playwright (partial: tests finished so far)" ` + counts + ">\n" +
		`<testsuite name="partial" ` + counts + ">\n" + strings.Join(cases, "\n") + "\n</testsuite>\n</testsuites>\n"
}

// jenkinsReport runs the real ci/jenkins-report.sh over dir, with an allure
// that only makes the report directory, and returns counts.txt and summary.md.
func jenkinsReport(t *testing.T, dir string) (counts, summary string) {
	t.Helper()
	script, err := filepath.Abs("../jenkins-report.sh")
	if err != nil {
		t.Fatal(err)
	}
	work, bin := t.TempDir(), t.TempDir()
	allure := "#!/bin/sh\n[ \"$1\" != generate ] || mkdir -p \"$5\"\n"
	if err := os.WriteFile(filepath.Join(bin, "allure"), []byte(allure), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", script, dir)
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "BUILD_URL=", "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ci/jenkins-report.sh: %v\n%s", err, out)
	}
	return read(t, work, "ci-summary/counts.txt"), read(t, work, "ci-summary/summary.md")
}

// A build with a cut spec shard still gets its report, whatever else is there:
// each case is what one build may leave.
func TestTheBuildReportReadsTheMergedFilesOfACutSpecShard(t *testing.T) {
	cutOf := func(spec string) string {
		return partialSpecs(2, 1,
			`<testcase name="desktop › done" classname="`+spec+`" time="0.500"></testcase>`,
			`<testcase name="desktop › bad" classname="`+spec+`" time="1.000"><failure message="boom" type="FAILURE">failed</failure></testcase>`)
	}
	cutA, cutB := cutOf("a.spec.ts"), cutOf("b.spec.ts")
	for _, c := range []struct {
		name          string
		e2e01, e2e02  string // the JUnit of the shard, "" for none
		counts, times string
	}{
		{"both ended", junit(suite("a.spec.ts", pass("one"))), junit(suite("b.spec.ts", pass("done"))), "pass=3\nfail=0\n", "| b.spec.ts | 1.5 |\n"},
		{"the last was cut", junit(suite("a.spec.ts", pass("one"))), cutB, "pass=3\nfail=1\n", "| a.spec.ts | 1.5 |\n"},
		{"the first was cut", cutA, junit(suite("b.spec.ts", pass("one"))), "pass=3\nfail=1\n", "| b.spec.ts | 1.5 |\n"},
		{"both were cut", cutA, cutB, "pass=3\nfail=2\n", "| m/pkg1 | 1.5 |\n"},
		{"one left nothing", "", cutB, "pass=2\nfail=1\n", "| m/pkg1 | 1.5 |\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			plan := writePlan(t, "go-01", "e2e-01", "e2e-02")
			green(t, dir, "go-01", []string{"a"}, suite("m/pkg1", pass("TestOne")))
			passed := 1
			for id, body := range map[string]string{"e2e-01": c.e2e01, "e2e-02": c.e2e02} {
				switch body {
				case "":
				case cutA, cutB:
					write(t, dir, "junit-"+id+"-partial.xml", body)
				default:
					write(t, dir, "junit-"+id+".xml", body)
					write(t, dir, "status-"+id+".txt", "green\n")
					passed++
				}
			}
			out, _ := shardMergeScript(t, dir, plan)
			if want := fmt.Sprintf("%d/3 shards passed\n", passed); !strings.Contains(out, want) {
				t.Errorf("output lacks %q:\n%s", want, out)
			}
			counts, summary := jenkinsReport(t, dir)
			if !strings.HasPrefix(counts, c.counts) {
				t.Errorf("counts.txt %q, want it to begin %q", counts, c.counts)
			}
			if !strings.Contains(summary, c.times) || strings.Contains(summary, "| partial |") {
				t.Errorf("want %q and no untimed suite among the slowest:\n%s", c.times, summary)
			}
		})
	}
}

func TestAllureResultsAreMergedWithoutThePostgresLegs(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"a build": {"BOARD_CI_SHA": "abc", "BOARD_CI_GO_EXTRA_FLAGS": "-race", "BOARD_CI_RUN_URL": "http://ci/1/", "BOARD_CI_BUILD_NAME": "board #1"},
		"a run":   {"BOARD_CI_SHA": "", "BOARD_CI_GO_EXTRA_FLAGS": "", "BOARD_CI_RUN_URL": ""},
	} {
		t.Run(name, func(t *testing.T) {
			for k, v := range env {
				t.Setenv(k, v)
			}
			dir := t.TempDir()
			plan := writePlan(t, "go-01", "features-sqlite-01", "features-postgres-01", "e2e-01", "e2e-02")
			// What Playwright left of a run that was cut before ci/shard.sh moved it.
			write(t, dir, "playwright-e2e-02/allure-results/e2e-02-result.json", "{}")
			for _, id := range []string{"go-01", "features-sqlite-01", "features-postgres-01", "e2e-01"} {
				write(t, dir, "allure-results-"+id+"/"+id+"-result.json", "{}")
			}
			write(t, dir, "allure-results-e2e-01/sub/ignored", "x")
			write(t, dir, "allure-results/stale-result.json", "{}")
			merged(t, dir, plan)
			entries, err := os.ReadDir(filepath.Join(dir, "allure-results"))
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			want := []string{"e2e-01-result.json", "e2e-02-result.json", "environment.properties", "executor.json", "features-sqlite-01-result.json", "go-01-result.json"}
			if !slices.Equal(names, want) {
				t.Errorf("allure-results holds %v, want %v", names, want)
			}
			environment, executor := "git.sha=unknown\nrace=no\n", `"type":"local"`
			if env["BOARD_CI_RUN_URL"] != "" {
				environment, executor = "git.sha=abc\nrace=yes\n", `"buildName":"board #1","buildUrl":"http://ci/1/"`
			}
			if got := read(t, dir, "allure-results/environment.properties"); got != environment {
				t.Errorf("environment %q, want %q", got, environment)
			}
			if got := read(t, dir, "allure-results/executor.json"); !strings.Contains(got, executor) {
				t.Errorf("executor %q lacks %q", got, executor)
			}
		})
	}
}

func TestResultsThatCannotBeMergedExitTwo(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	write(t, dir, "bad.json", "{")
	empty := filepath.Join(dir, "empty.json")
	write(t, dir, "empty.json", "{}")
	for name, args := range map[string][]string{
		"no directory":    {},
		"a stray word":    {"-dir", dir, "word"},
		"no plan":         {"-dir", dir, "-plan", filepath.Join(dir, "none.json")},
		"a broken plan":   {"-dir", dir, "-plan", bad},
		"an empty plan":   {"-dir", dir, "-plan", empty},
		"an unknown kind": {"-dir", dir, "-plan", writePlan(t, "mystery-01")},
	} {
		var out, errs bytes.Buffer
		if code := run(args, &out, &errs); code != 2 || errs.Len() == 0 || out.Len() != 0 {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, code, out.String(), errs.String())
		}
	}
	// Counters that are not coverage data stop the merge.
	write(t, dir, "covdata-go-01/covcounters.x", "junk")
	write(t, dir, "covdata-go-01/covmeta.x", "junk")
	var out, errs bytes.Buffer
	if code := run([]string{"-dir", dir, "-plan", writePlan(t, "go-01")}, &out, &errs); code != 2 || !strings.Contains(errs.String(), "covdata textfmt") {
		t.Errorf("broken covdata: exit %d, stderr %q", code, errs.String())
	}
	if _, code := shardMergeScript(t, filepath.Join(dir, "none"), bad); code != 2 {
		t.Errorf("the script on no directory: exit %d, want 2", code)
	}
}

// A shard that left no coverage, or never ended, is named beside the profiles,
// for the gates over them to fail naming it (ci/qualitycheck); a browser shard
// is not in the gates' profile.
func TestShardsWhoseCoverageIsMissingAreNamed(t *testing.T) {
	dir := t.TempDir()
	plan := writePlan(t, "go-01", "go-02", "go-03", "e2e-01")
	green(t, dir, "go-01", []string{"a"}, suite("m/pkg1", pass("TestOne")))
	green(t, dir, "go-02", []string{"b"}, suite("m/pkg2", pass("TestTwo")))
	green(t, dir, "go-03", []string{"c"}, suite("m/pkg3", pass("TestThree")))
	if _, code := merged(t, dir, plan); code != 1 {
		t.Fatalf("exit %d, want 1: e2e-01 left nothing", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "coverage-missing.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("every coverage is there, yet: %v", err)
	}

	// go-02 left none, and go-03 was cut off with a part of it.
	if err := os.RemoveAll(filepath.Join(dir, "covdata-go-02")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "status-go-03.txt")); err != nil {
		t.Fatal(err)
	}
	merged(t, dir, plan)
	if got := read(t, dir, "coverage-missing.txt"); got != "go-02\ngo-03\n" {
		t.Errorf("coverage-missing.txt = %q", got)
	}

	// The next merge of the directory removes a stale list.
	green(t, dir, "go-02", []string{"b"}, suite("m/pkg2", pass("TestTwo")))
	write(t, dir, "status-go-03.txt", "green\n")
	merged(t, dir, plan)
	if _, err := os.Stat(filepath.Join(dir, "coverage-missing.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a stale list is left: %v", err)
	}
}
