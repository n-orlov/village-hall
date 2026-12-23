package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func put(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

const (
	// Test functions as `go test` takes them, and what only looks like one.
	aTest = `package a

import "testing"

func TestMain(m *testing.M)      { m.Run() }
func Test(t *testing.T)          {}
func TestOne(t *testing.T)       {}
func Test_two(t *testing.T)      {}
func Testimony(t *testing.T)     {}
func TestHelper(t *testing.T, n int) {}
func testThree(t *testing.T)     {}
func FuzzFour(f *testing.F)      {}
func BenchmarkFive(b *testing.B) {}

type s struct{}

func (s) TestMethod(t *testing.T) {}

func ExampleOne() {
	println()
	// Output:
}

func ExampleSilent() {}
`
	// A test of the package's other test package, in a file a race build leaves out.
	noRaceTest = "//go:build !race\n\npackage a_test\n\nimport \"testing\"\n\nfunc TestNotUnderRace(t *testing.T) {}\n"
	// The scenarios' wrapper is no test of its own; its neighbours are.
	featuresTest = "package features\n\nimport \"testing\"\n\nfunc TestFeatures(t *testing.T) {}\nfunc TestHarness(t *testing.T) {}\n"

	aFeature = `Feature: Rows
  Scenario Outline: a row
    Given <n>
    Examples:
      | n |
      | 1 |
      | 2 |

  @postgres
  Scenario: on Postgres alone
    Given 1

  Rule: a rule
    Scenario: a row
      Given 3
`
	playwright = `<testsuites><testsuite name="x.spec.ts" hostname="lists" tests="2">
<testcase name="group › one" classname="x.spec.ts"><skipped></skipped></testcase>
<testcase name="two` + "￾" + `" classname="x.spec.ts"><skipped></skipped></testcase>
</testsuite></testsuites>`
)

// checkout is a repository of each kind of test, and the two listings.
func checkout(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	for name, body := range map[string]string{
		"go.mod":                     "module m\n\ngo 1.26\n",
		"a/a.go":                     "package a\n",
		"a/a_test.go":                aTest,
		"a/norace_test.go":           noRaceTest,
		"a/testdata/x/x_test.go":     "package x\n\nimport \"testing\"\n\nfunc TestNever(t *testing.T) {}\n",
		"features/f_test.go":         featuresTest,
		"features/rows.feature":      aFeature,
		"features/more/deep.feature": "Feature: Deep\n  Scenario: down\n    Given 1\n",
		"list.xml":                   playwright,
	} {
		put(t, repo, name, body)
	}
	listed := []map[string]string{}
	for _, name := range []string{"v > adds 1", "v > adds 1", "v > adds 2"} {
		listed = append(listed, map[string]string{"name": name, "file": filepath.Join(repo, "web", "src", "v.test.ts")})
	}
	data, err := json.Marshal(listed)
	if err != nil {
		t.Fatal(err)
	}
	put(t, repo, "list.json", string(data))
	return repo
}

func inventoryOf(t *testing.T, repo string, extra ...string) (inventory, int, string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "inventory.json")
	var errs bytes.Buffer
	code := run(append([]string{
		"-repo", repo, "-playwright", filepath.Join(repo, "list.xml"), "-vitest", filepath.Join(repo, "list.json"), "-out", out,
	}, extra...), &errs)
	var inv inventory
	if code != 0 {
		return inv, code, errs.String()
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &inv); err != nil {
		t.Fatal(err)
	}
	return inv, code, errs.String()
}

func TestTheInventoryCountsEveryTestOfACheckout(t *testing.T) {
	repo := checkout(t)
	got, code, errs := inventoryOf(t, repo)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	deep := feature{Feature: "Deep", Tests: map[string]int{"down": 1}}
	want := inventory{
		Module: "m",
		Go: map[string]map[string]int{
			"m/a":        {"Test": 1, "TestOne": 1, "Test_two": 1, "FuzzFour": 1, "ExampleOne": 1, "TestNotUnderRace": 1},
			"m/features": {"TestHarness": 1},
		},
		Scenarios: map[string]map[string]feature{
			"sqlite": {
				"features/rows.feature":      {Feature: "Rows", Tests: map[string]int{"a row": 3}},
				"features/more/deep.feature": deep,
			},
			"postgres": {
				"features/rows.feature":      {Feature: "Rows", Tests: map[string]int{"a row": 3, "on Postgres alone": 1}},
				"features/more/deep.feature": deep,
			},
		},
		Playwright: map[string]map[string]map[string]int{"lists": {"x.spec.ts": {"group › one": 1, "two�": 1}}},
		Vitest:     map[string]map[string]int{"src/v.test.ts": {"v > adds 1": 2, "v > adds 2": 1}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("inventory\n%+v\nwant\n%+v", got, want)
	}

	raced, _, _ := inventoryOf(t, repo, "-race")
	if _, ok := raced.Go["m/a"]["TestNotUnderRace"]; ok || raced.Go["m/a"]["TestOne"] != 1 {
		t.Errorf("a race build's tests: %v", raced.Go["m/a"])
	}
}

func TestAListingThatFoundNothingIsAnError(t *testing.T) {
	for name, spoil := range map[string]struct{ file, body, says string }{
		"no spec":        {"list.xml", "<testsuites></testsuites>", "no Playwright test"},
		"no project":     {"list.xml", `<testsuites><testsuite name="x.spec.ts"></testsuite></testsuites>`, "without a project"},
		"no Vitest":      {"list.json", "[]", "no Vitest test"},
		"a file outside": {"list.json", `[{"name": "n", "file": "/elsewhere/v.test.ts"}]`, "is not below"},
		"no scenario":    {"features/rows.feature", "Feature: Rows\n", ""},
		"a broken file":  {"features/rows.feature", "not gherkin", "rows.feature"},
		"broken Go":      {"a/a_test.go", "package a\nfunc {", "a_test.go"},
	} {
		repo := checkout(t)
		put(t, repo, spoil.file, spoil.body)
		if name == "no scenario" {
			if err := os.Remove(filepath.Join(repo, "features/more/deep.feature")); err != nil {
				t.Fatal(err)
			}
			spoil.says = "scenario test"
		}
		_, code, errs := inventoryOf(t, repo)
		if code != 1 || !strings.Contains(errs, spoil.says) {
			t.Errorf("%s: exit %d, %q, want 1 and %q", name, code, errs, spoil.says)
		}
	}
	if code := run(nil, &bytes.Buffer{}); code != 2 {
		t.Errorf("no arguments: exit %d, want 2", code)
	}
}
