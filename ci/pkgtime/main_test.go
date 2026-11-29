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

func check(junit string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run([]string{"-junit", junit, "-budgets", "budgets.json"}, &out, &errb)
	return code, out.String(), errb.String()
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
	if code := run([]string{"-junit", fixture(t, "race-at.xml", budget), "-budgets", "budgets-race.json", "-race"}, &out, &errb); code != 0 || !strings.HasPrefix(out.String(), "ok   internal/server:") {
		t.Errorf("at the race budget: code %d, out %q; want 0 and an ok line", code, out.String())
	}
	out.Reset()
	if code := run([]string{"-junit", fixture(t, "race-over.xml", budget+1), "-budgets", "budgets-race.json", "-race"}, &out, &errb); code != 0 ||
		!strings.HasPrefix(out.String(), "advisory: over race budget:") || !strings.Contains(out.String(), "internal/server") || strings.Contains(out.String(), "FAIL") {
		t.Errorf("one second over the race budget: code %d, out %q; want 0 and an advisory line, no FAIL", code, out.String())
	}
}

func TestARaceBuildWithNoTestsuiteStillFails(t *testing.T) {
	p := filepath.Join(t.TempDir(), "none.xml")
	if err := os.WriteFile(p, []byte(`<testsuites><testsuite name="github.com/n-orlov/village-hall/internal/store" time="1"/></testsuites>`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{"-junit", p, "-budgets", "budgets-race.json", "-race"}, &out, &errb); code != 1 || !strings.Contains(out.String(), "FAIL internal/server: no testsuite") {
		t.Errorf("code %d, out %q; want 1 and a missing-testsuite FAIL line", code, out.String())
	}
}

func TestThereIsNoHardOverrunModeLeft(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"-junit", fixture(t, "x.xml", 1), "-budgets", "budgets.json", "-advisory"}, &out, &errb); code != 2 {
		t.Errorf("-advisory: code %d, want 2 (an unknown flag: advisory is the only mode, so there is nothing to switch on)", code)
	}
}

func TestAPackageAtItsBudgetPasses(t *testing.T) {
	code, out, errs := check(fixture(t, "at.xml", committedBudget(t)))
	if code != 0 || errs != "" || !strings.HasPrefix(out, "ok   internal/server:") {
		t.Fatalf("code %d, out %q, err %q; want 0 and an ok line for internal/server", code, out, errs)
	}
}

// A plain overrun is advisory, by operator ruling: the CI node is shared.
func TestAPackageOneSecondOverItsBudgetPassesAndSaysItIsAdvisory(t *testing.T) {
	code, out, _ := check(fixture(t, "over.xml", committedBudget(t)+1))
	if code != 0 || !strings.HasPrefix(out, "advisory: over budget:") || !strings.Contains(out, "internal/server") ||
		!strings.Contains(out, "41 s") || strings.Contains(out, "FAIL") {
		t.Fatalf("code %d, out %q; want 0 and an advisory line naming internal/server and 41 s, no FAIL", code, out)
	}
}

func TestAPackageWithNoTestsuiteFails(t *testing.T) {
	p := filepath.Join(t.TempDir(), "none.xml")
	if err := os.WriteFile(p, []byte(`<testsuites><testsuite name="github.com/n-orlov/village-hall/internal/store" time="1"/></testsuites>`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := check(p)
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
