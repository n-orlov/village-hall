package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// plainBudget is the plain build's budget for internal/server: raised once, by
// operator ruling, because the CI node is shared and its load adds about 30%.
const plainBudget = 40

func committedBudget(t *testing.T) float64 { return budgetIn(t, "budgets.json") }

func budgetIn(t *testing.T, file string) float64 {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var limits map[string]float64
	if err := json.Unmarshal(b, &limits); err != nil {
		t.Fatal(err)
	}
	v, ok := limits["internal/server"]
	if !ok {
		t.Fatal("budgets.json has no budget for internal/server")
	}
	return v
}

// fixture writes a Suite junit whose internal/server testsuite took seconds.
func fixture(t *testing.T, name string, seconds float64) string {
	t.Helper()
	doc := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<testsuites tests="2" failures="0" errors="0" time="%f">
	<testsuite tests="1" failures="0" time="900.000000" name="github.com/n-orlov/village-hall/internal/store" timestamp="2026-11-23T05:27:52Z">
		<testcase classname="github.com/n-orlov/village-hall/internal/store" name="TestSlow" time="900.000000"></testcase>
	</testsuite>
	<testsuite tests="1" failures="0" time="%f" name="github.com/n-orlov/village-hall/internal/server" timestamp="2026-11-23T05:27:52Z">
		<testcase classname="github.com/n-orlov/village-hall/internal/server" name="TestOne" time="%f"></testcase>
	</testsuite>
</testsuites>
`, seconds+900, seconds, seconds)
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// samples writes a load samples file with one row per load1 value, in the
// format ci/loadsample.sh writes.
func samples(t *testing.T, load1 ...string) string {
	t.Helper()
	var b strings.Builder
	for i, l := range load1 {
		fmt.Fprintf(&b, "2026-11-30T10:%02d:00Z load1=%s busy=50.0 iowait=0.1\n", i, l)
	}
	p := filepath.Join(t.TempDir(), "load-samples-suite.txt")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// trusted is a samples file with no row over the ceiling of 12.
func trusted(t *testing.T) string { return samples(t, "3.5", "12", "7.25") }

func check(t *testing.T, junit string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run([]string{"-junit", junit, "-budgets", "budgets.json", "-load", trusted(t)}, &out, &errb)
	return code, out.String(), errb.String()
}

// twoPackages is a junit with internal/server and internal/store both at
// seconds, and a budgets file holding both at 40 s.
func twoPackages(t *testing.T, seconds float64) (junit, budgets string) {
	t.Helper()
	dir := t.TempDir()
	junit = filepath.Join(dir, "two.xml")
	doc := fmt.Sprintf(`<testsuites><testsuite name="github.com/n-orlov/village-hall/internal/server" time="%g"/><testsuite name="github.com/n-orlov/village-hall/internal/store" time="%g"/></testsuites>`, seconds, seconds)
	budgets = filepath.Join(dir, "budgets.json")
	if err := os.WriteFile(junit, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(budgets, []byte(`{"internal/server": 40, "internal/store": 40}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return junit, budgets
}

// overAndMissing is a junit with internal/server at 41 s and no internal/store
// testsuite, and a budgets file holding both at 40 s.
func overAndMissing(t *testing.T) (junit, budgets string) {
	t.Helper()
	dir := t.TempDir()
	junit = filepath.Join(dir, "over-missing.xml")
	budgets = filepath.Join(dir, "budgets.json")
	if err := os.WriteFile(junit, []byte(`<testsuites><testsuite name="github.com/n-orlov/village-hall/internal/server" time="41"/></testsuites>`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(budgets, []byte(`{"internal/server": 40, "internal/store": 40}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return junit, budgets
}

func TestLoadCases(t *testing.T) {
	type tc struct {
		name     string
		junit    func(*testing.T) (string, string)
		load     func(*testing.T) string
		race     bool
		code     int
		contains []string
		absent   []string
	}
	one := func(seconds float64, budgets string) func(*testing.T) (string, string) {
		return func(t *testing.T) (string, string) { return fixture(t, "j.xml", seconds), budgets }
	}
	for _, c := range []tc{
		// 3: the run failed on the trusted budget verdict alone (ci/cause.sh's
		// timing cause reads it from the Quality unit's fail:3).
		{name: "a trusted, one package over its plain budget", junit: one(41, "budgets.json"), load: trusted, code: 3,
			contains: []string{"load: trusted (max load1 12 over 3 samples", "FAIL internal/server: 41 s of test time, over its budget of 40 s under trusted load (max load1 12)"},
			absent:   []string{"advisory"}},
		{name: "b untrusted, two packages over budget", junit: func(t *testing.T) (string, string) { return twoPackages(t, 41) },
			load: func(t *testing.T) string { return samples(t, "4", "13.5", "6") }, code: 0,
			contains: []string{"load: untrusted (max load1 13.5 over 3 samples",
				"advisory: over budget under load 13.5: internal/server took 41 s", "advisory: over budget under load 13.5: internal/store took 41 s"},
			absent: []string{"FAIL"}},
		{name: "c trusted, under budget", junit: one(39, "budgets.json"), load: trusted, code: 0,
			contains: []string{"load: trusted (max load1 12 over 3 samples", "ok   internal/server: 39 s"}, absent: []string{"FAIL", "advisory"}},
		{name: "d no samples file", junit: one(1, "budgets.json"), load: func(t *testing.T) string { return filepath.Join(t.TempDir(), "gone.txt") }, code: 1,
			contains: []string{"load: unknown (max load1 unavailable, no samples, ceiling 12)", "FAIL load unknown: no samples file"},
			absent:   []string{"load: trusted", "load: untrusted"}},
		{name: "e samples file with no rows", junit: one(1, "budgets.json"), load: func(t *testing.T) string { return samples(t) }, code: 1,
			contains: []string{"load: unknown (max load1 unavailable, no samples, ceiling 12)", "FAIL load unknown: ", "has no rows"},
			absent:   []string{"load: trusted", "load: untrusted"}},
		{name: "g trusted, two packages over budget", junit: func(t *testing.T) (string, string) { return twoPackages(t, 41) }, load: trusted, code: 3,
			contains: []string{"FAIL internal/server: 41 s", "FAIL internal/store: 41 s"}},
		// A trusted overrun beside a failure that is no budget verdict: 1, so the
		// unit's fail:1 is a test cause whatever pkgtime.txt kept of its lines.
		{name: "h trusted overrun beside a package with no testsuite", junit: overAndMissing, load: trusted, code: 1,
			contains: []string{"FAIL internal/server: 41 s of test time, over its budget of 40 s under trusted load", "FAIL internal/store: no testsuite"}},
		{name: "i overrun with no samples file", junit: one(41, "budgets.json"), load: func(t *testing.T) string { return filepath.Join(t.TempDir(), "gone.txt") }, code: 1,
			contains: []string{"FAIL load unknown: no samples file", "advisory: over budget: internal/server took 41 s"}},
		{name: "f race overrun under trusted load", junit: one(111, "budgets-race.json"), load: trusted, race: true, code: 0,
			contains: []string{"load: trusted (max load1 12 over 3 samples", "advisory: over race budget: internal/server took 111 s"}, absent: []string{"FAIL"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			junit, budgets := c.junit(t)
			args := []string{"-junit", junit, "-budgets", budgets, "-load", c.load(t)}
			if c.race {
				args = append(args, "-race")
			}
			var out, errb bytes.Buffer
			if code := run(args, &out, &errb); code != c.code {
				t.Errorf("code %d, want %d; out %q", code, c.code, out.String())
			}
			for _, w := range c.contains {
				if !strings.Contains(out.String(), w) {
					t.Errorf("output lacks %q: %q", w, out.String())
				}
			}
			for _, w := range c.absent {
				if strings.Contains(out.String(), w) {
					t.Errorf("output has %q: %q", w, out.String())
				}
			}
			// Exactly one line names the case and the maximum load1 (the
			// unknown case names the maximum as unavailable).
			var lines []string
			for _, l := range strings.Split(out.String(), "\n") {
				if strings.HasPrefix(l, "load: ") {
					lines = append(lines, l)
				}
			}
			if len(lines) != 1 || !strings.Contains(lines[0], "max load1 ") || !strings.Contains(lines[0], "ceiling 12)") {
				t.Errorf("case lines %q, want exactly one naming the case, the max load1 and the ceiling 12: %q", lines, out.String())
			}
		})
	}
}

func TestNoLoadFlagIsTheUnknownCase(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"-junit", fixture(t, "x.xml", 1), "-budgets", "budgets.json"}, &out, &errb); code != 1 || !strings.Contains(out.String(), "FAIL load unknown: no samples file") ||
		!strings.Contains(out.String(), "load: unknown (max load1 unavailable") {
		t.Errorf("code %d, out %q; want 1, the unknown case line and the unknown-case message", code, out.String())
	}
}

func TestARowWithoutLoad1IsTheUnknownCase(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.txt")
	if err := os.WriteFile(p, []byte("2026-11-30T10:00:00Z busy=1.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{"-junit", fixture(t, "x.xml", 1), "-budgets", "budgets.json", "-load", p}, &out, &errb); code != 1 || !strings.Contains(out.String(), "FAIL load unknown") {
		t.Errorf("code %d, out %q; want 1 and the unknown-case message", code, out.String())
	}
}

func TestTheCommittedBudgetIsTheOperatorRuledPlainNumber(t *testing.T) {
	if got := committedBudget(t); got != plainBudget {
		t.Errorf("internal/server's plain budget is %g s, want %d s", got, plainBudget)
	}
}

// raceBudget is the -race build's budget for internal/server: R9 e's covered
// run, raised once by operator ruling because the node is shared. It is
// advisory (operator ruling), as is the plain one: an overrun is reported,
// never a failure.
const raceBudget = 110

func TestTheRaceBudgetIsR9eNumberAndNotBelowThePlainOne(t *testing.T) {
	got := budgetIn(t, "budgets-race.json")
	if got != raceBudget || got < committedBudget(t) {
		t.Errorf("internal/server's -race budget is %g s, want %d s and not below its plain budget %g s", got, raceBudget, committedBudget(t))
	}
}

func TestARaceBuildOverTheRaceBudgetPassesAndSaysItIsAdvisory(t *testing.T) {
	budget := budgetIn(t, "budgets-race.json")
	var out, errb bytes.Buffer
	load := trusted(t)
	if code := run([]string{"-junit", fixture(t, "race-at.xml", budget), "-budgets", "budgets-race.json", "-load", load, "-race"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "\nok   internal/server:") {
		t.Errorf("at the race budget: code %d, out %q; want 0 and an ok line", code, out.String())
	}
	out.Reset()
	if code := run([]string{"-junit", fixture(t, "race-over.xml", budget+1), "-budgets", "budgets-race.json", "-load", load, "-race"}, &out, &errb); code != 0 ||
		!strings.Contains(out.String(), "\nadvisory: over race budget:") || !strings.Contains(out.String(), "internal/server") || strings.Contains(out.String(), "FAIL") {
		t.Errorf("one second over the race budget: code %d, out %q; want 0 and an advisory line, no FAIL", code, out.String())
	}
}

func TestARaceBuildWithNoTestsuiteStillFails(t *testing.T) {
	p := filepath.Join(t.TempDir(), "none.xml")
	if err := os.WriteFile(p, []byte(`<testsuites><testsuite name="github.com/n-orlov/village-hall/internal/store" time="1"/></testsuites>`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{"-junit", p, "-budgets", "budgets-race.json", "-load", trusted(t), "-race"}, &out, &errb); code != 1 || !strings.Contains(out.String(), "FAIL internal/server: no testsuite") {
		t.Errorf("code %d, out %q; want 1 and a missing-testsuite FAIL line", code, out.String())
	}
}

func TestThereIsNoHardOverrunModeLeft(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"-junit", fixture(t, "x.xml", 1), "-budgets", "budgets.json", "-load", trusted(t), "-advisory"}, &out, &errb); code != 2 {
		t.Errorf("-advisory: code %d, want 2 (an unknown flag: advisory is the only mode, so there is nothing to switch on)", code)
	}
}

func TestAPackageAtItsBudgetPasses(t *testing.T) {
	code, out, errs := check(t, fixture(t, "at.xml", committedBudget(t)))
	if code != 0 || errs != "" || !strings.Contains(out, "\nok   internal/server:") {
		t.Fatalf("code %d, out %q, err %q; want 0 and an ok line for internal/server", code, out, errs)
	}
}

// A plain overrun is advisory under untrusted load: the node, not the package.
func TestAPackageOneSecondOverItsBudgetUnderUntrustedLoadPassesAndSaysItIsAdvisory(t *testing.T) {
	var out, errb bytes.Buffer
	args := []string{"-junit", fixture(t, "over.xml", committedBudget(t)+1), "-budgets", "budgets.json", "-load", samples(t, "13")}
	code := run(args, &out, &errb)
	if code != 0 || !strings.Contains(out.String(), "advisory: over budget under load 13: internal/server") || !strings.Contains(out.String(), "41 s") || strings.Contains(out.String(), "FAIL") {
		t.Fatalf("code %d, out %q; want 0 and an advisory line naming load 13, internal/server and 41 s, no FAIL", code, out.String())
	}
}

func TestAPackageWithNoTestsuiteFails(t *testing.T) {
	p := filepath.Join(t.TempDir(), "none.xml")
	if err := os.WriteFile(p, []byte(`<testsuites><testsuite name="github.com/n-orlov/village-hall/internal/store" time="1"/></testsuites>`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := check(t, p)
	if code != 1 || !strings.Contains(out, "no testsuite") {
		t.Fatalf("code %d, out %q; want 1 and a missing-testsuite line", code, out)
	}
}

func TestASuiteWhoseNameOnlyEndsLikeThePackageIsNotIt(t *testing.T) {
	all := []suite{{Name: "github.com/x/notinternal/server", Time: 1}, {Name: "github.com/x/internal/server", Time: 2}}
	if got, ok := lookup(all, "internal/server"); !ok || got != 2 {
		t.Errorf("lookup = %g, %v, want the time 2 of github.com/x/internal/server", got, ok)
	}
	if _, ok := lookup(all[:1], "internal/server"); ok {
		t.Error("notinternal/server matched internal/server")
	}
}

func TestUsageAndInputErrorsExitTwo(t *testing.T) {
	var out, errb bytes.Buffer
	for name, args := range map[string][]string{
		"no flags":       nil,
		"no budgets":     {"-junit", "x.xml"},
		"missing junit":  {"-junit", filepath.Join(t.TempDir(), "gone.xml"), "-budgets", "budgets.json"},
		"missing budget": {"-junit", fixture(t, "a.xml", 1), "-budgets", filepath.Join(t.TempDir(), "gone.json")},
	} {
		if code := run(args, &out, &errb); code != 2 {
			t.Errorf("%s: code %d, want 2", name, code)
		}
	}
	bad := filepath.Join(t.TempDir(), "zero.json")
	if err := os.WriteFile(bad, []byte(`{"internal/server": 0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"-junit", fixture(t, "b.xml", 1), "-budgets", bad}, &out, &errb); code != 2 {
		t.Errorf("a budget of zero: code %d, want 2", code)
	}
}

// The run's lines are also written to pkgtime.txt beside the junit file, which
// ci/cause reads: a trusted-load overrun leaves its FAIL line there.
func TestTheRunsLinesAreRecordedBesideTheJunit(t *testing.T) {
	junit := fixture(t, "rec.xml", 41)
	code, out, _ := check(t, junit)
	rec, err := os.ReadFile(filepath.Join(filepath.Dir(junit), "pkgtime.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if code != 3 || string(rec) != out || !strings.Contains(string(rec), "under trusted load") {
		t.Fatalf("code %d, record %q, stdout %q", code, rec, out)
	}
}

// R4: a budgeted package with no testsuite names the shard whose lane left it
// out, by the plan.
func TestAPackageWithNoTestsuiteNamesItsShard(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	junit := write("junit.xml", `<testsuites><testsuite name="m/internal/cli" time="1"></testsuite></testsuites>`)
	budgets := write("budgets.json", `{"internal/server": 100, "internal/cli": 100}`)
	plan := write("shards.json", `{"shards": [{"id": "go-01", "members": ["./internal/cli"]}, {"id": "go-02", "members": ["./internal/server"]}]}`)
	load := write("load.txt", "load1=1\n")
	var out, errs strings.Builder
	code := run([]string{"-junit", junit, "-budgets", budgets, "-load", load, "-plan", plan}, &out, &errs)
	want := "input missing: internal/server is run by the lane of shard go-02, which failed or was cut off\n"
	if code != 1 || !strings.Contains(out.String(), want) || strings.Contains(out.String(), "shard go-01") {
		t.Errorf("exit %d, output %q, stderr %q", code, out.String(), errs.String())
	}
}
