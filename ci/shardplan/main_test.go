package main

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func writeFile(t *testing.T, root, name, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil { //nolint:gosec // G703: a path under the test's own temp directory
		t.Fatal(err)
	}
}

type timed struct {
	name    string
	seconds float64
}

// junit is a JUnit file of one suite per entry, each holding the cases given.
func junit(suites []timed, cases ...timed) string {
	var b strings.Builder
	b.WriteString("<testsuites>")
	for _, s := range suites {
		fmt.Fprintf(&b, "<testsuite name=\"%s\" time=\"%g\">", html.EscapeString(s.name), s.seconds)
		for _, c := range cases {
			fmt.Fprintf(&b, "<testcase name=\"%s\" time=\"%g\"/>", html.EscapeString(c.name), c.seconds)
		}
		b.WriteString("</testsuite>")
		cases = nil
	}
	b.WriteString("</testsuites>")
	return b.String()
}

// fixture is a checkout and a build's JUnit files. Its `new` package, feature
// file and spec file have no recorded time.
func fixture(t *testing.T) (repo, results string) {
	t.Helper()
	repo, results = t.TempDir(), t.TempDir()
	writeFile(t, repo, "go.mod", "module example.com/fix\n\ngo 1.26\n")
	for _, pkg := range []string{"big", "a", "b", "c", "d", "new"} {
		writeFile(t, repo, pkg+"/x.go", "package "+pkg+"\n")
	}
	writeFile(t, repo, "a/x_test.go", "package a\n")
	feature := func(name string, scenarios ...string) {
		body := "Feature: " + name + "\n"
		for _, s := range scenarios {
			body += "  Scenario: " + s + "\n    Given x\n"
		}
		writeFile(t, repo, "features/"+name+".feature", body)
	}
	feature("huge", "one huge thing")
	feature("half", "shared name", "half of it")
	feature("twin", "shared name")
	feature("new", "not yet run")
	writeFile(t, repo, "features/outline.feature", "Feature: outline\n  Scenario Outline: row\n    Given <x>\n    Examples:\n      | x |\n      | 1 |\n      | 2 |\n")
	writeFile(t, repo, "e2e/playwright.config.ts", "const listSpecs = ['a11y.spec.ts', 'timeline*.spec.ts'];\n")
	for _, spec := range []string{"worker-isolation", "a11y", "timeline-rows", "now", "new"} {
		writeFile(t, repo, "e2e/"+spec+".spec.ts", "")
	}

	writeFile(t, results, goJUnit, junit([]timed{
		{"example.com/fix/big", 500}, {"example.com/fix/a", 150}, {"example.com/fix/b", 100},
		{"example.com/fix/c", 90}, {"example.com/fix/d", 80},
	}))
	writeFile(t, results, sqliteJUnit, junit([]timed{{"features", 0}},
		timed{"TestFeatures", 900},
		timed{"TestFeatures/one_huge_thing", 250},
		timed{"TestFeatures/shared_name", 90}, timed{"TestFeatures/shared_name#01", 110},
		timed{"TestFeatures/half_of_it", 20},
		timed{"TestFeatures/row", 1}, timed{"TestFeatures/row#01", 3},
	))
	writeFile(t, results, postgresJUnit, junit([]timed{{"features", 0}},
		timed{"TestFeatures/one_huge_thing", 400},
		timed{"TestFeatures/shared_name", 10},
		timed{"TestFeatures/half_of_it", 230},
		timed{"TestFeatures/row", 1},
	))
	writeFile(t, results, e2eJUnit, junit([]timed{
		{"worker-isolation.spec.ts", 1}, {"a11y.spec.ts", 300}, {"timeline-rows.spec.ts", 10},
		{"now.spec.ts", 100}, {"now.spec.ts", 40},
	}))
	return repo, results
}

func planFixture(t *testing.T) Plan {
	t.Helper()
	repo, results := fixture(t)
	writeFile(t, repo, "ci/keep", "")
	if err := run([]string{"-repo", repo, "-junit", results, "-build", "main #7"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	return readPlan(t, filepath.Join(repo, "ci", "shards.json"))
}

func readPlan(t *testing.T, path string) Plan {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var p Plan
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// rows is each shard of a kind as "class seconds members".
func rows(p Plan, kind string) []string {
	var out []string
	for _, s := range p.Shards {
		if s.Kind == kind {
			out = append(out, fmt.Sprintf("%s %g %s", s.Class, s.Seconds, strings.Join(s.Members, ",")))
		}
	}
	return out
}

func wantRows(t *testing.T, p Plan, kind string, want ...string) {
	t.Helper()
	if got := rows(p, kind); !reflect.DeepEqual(got, want) {
		t.Errorf("%s shards:\n got %q\nwant %q", kind, got, want)
	}
}

// Shards are cut to 240 recorded seconds; a Go package or feature file above it
// is a shard alone, and one with no recorded time gets the default and is in a
// shard.
func TestPlanCutsToTheTarget(t *testing.T) {
	p := planFixture(t)
	if p.Build != "main #7" || p.TargetSeconds != 240 || p.DefaultSeconds != 60 {
		t.Errorf("header: %q %v %v", p.Build, p.TargetSeconds, p.DefaultSeconds)
	}
	wantRows(t, p, kindGo,
		"light 500 ./big",
		"light 240 ./a,./c",
		"light 240 ./b,./d,./new",
	)
	wantRows(t, p, kindSQLite,
		"light 250 features/huge.feature",
		// half: 100 (the mean of the shared name) + 20; twin: 100.
		"light 224 features/half.feature,features/outline.feature,features/twin.feature",
		"light 60 features/new.feature",
	)
	wantRows(t, p, kindPostgres,
		"docker 400 features/huge.feature",
		"docker 240 features/half.feature",
		"docker 72 features/new.feature,features/outline.feature,features/twin.feature",
	)
	ids := map[string]bool{}
	for _, s := range p.Shards {
		if ids[s.ID] || !strings.HasPrefix(s.ID, s.Kind+"-") {
			t.Errorf("id %q of kind %q is doubled or misnamed", s.ID, s.Kind)
		}
		ids[s.ID] = true
	}
}

// The isolation spec is alone with two workers, the lists specs are apart from
// the others, and every other shard has one worker.
func TestPlanKeepsThePlaywrightProjectsApart(t *testing.T) {
	p := planFixture(t)
	wantRows(t, p, kindE2E,
		"docker 1 e2e/worker-isolation.spec.ts",
		"docker 300 e2e/a11y.spec.ts",
		"docker 10 e2e/timeline-rows.spec.ts",
		"docker 200 e2e/new.spec.ts,e2e/now.spec.ts",
	)
	var workers []int
	for _, s := range p.Shards {
		if s.Kind == kindE2E {
			workers = append(workers, s.Workers)
		}
	}
	if !slices.Equal(workers, []int{2, 1, 1, 1}) {
		t.Errorf("workers: %v", workers)
	}
}

// A regeneration keeps the plan's pinned list, which is written by hand, and a
// plan it cannot read is not overwritten.
func TestPlanCarriesThePinnedListOver(t *testing.T) {
	repo, results := fixture(t)
	writeFile(t, repo, "ci/keep", "")
	out := filepath.Join(repo, "ci", "shards.json")
	args := []string{"-repo", repo, "-junit", results, "-build", "b"}
	plan := func() Plan {
		t.Helper()
		if err := run(args, io.Discard); err != nil {
			t.Fatal(err)
		}
		return readPlan(t, out)
	}
	if got := plan().Pinned; got == nil || len(got) != 0 {
		t.Errorf("a new plan's pinned list: %#v, want an empty one", got)
	}
	writeFile(t, repo, "ci/shards.json", `{"pinned":[{"member":"./a","limit":"40s","reason":"held to 40s"}]}`)
	want := []Pin{{Member: "./a", Limit: "40s", Reason: "held to 40s"}}
	if got := plan(); !slices.Equal(got.Pinned, want) || len(got.Shards) == 0 {
		t.Errorf("regenerated: %d shards, pinned %v, want %v", len(got.Shards), got.Pinned, want)
	}
	writeFile(t, repo, "ci/shards.json", "{}")
	if got := plan().Pinned; got == nil {
		t.Error("a plan with no pinned list got none")
	}
	writeFile(t, repo, "ci/shards.json", "not a plan")
	if err := run(args, io.Discard); err == nil || !strings.Contains(err.Error(), "shards.json") {
		t.Errorf("an unreadable plan: %v", err)
	}
	if data, err := os.ReadFile(out); err != nil || string(data) != "not a plan" {
		t.Errorf("an unreadable plan was overwritten: %q, %v", data, err)
	}
	if err := run(append(args, "-out", "ci"), io.Discard); err == nil {
		t.Error("a plan that is a directory passed")
	}
}

// A package whose test binary depends on testcontainers is of the docker class.
func TestGoClassFollowsTheTestBinarysDependencies(t *testing.T) {
	out := "m/a\t\tm\t\t\t \nm/a.test\t\t\tfmt " + containerDependency + "\t\t \nm/a [m/a.test]\tm/a\tm\t\t\t \n" +
		"m\t\tm\t\t\t \nm.test\t\t\tfmt\t\t \n"
	got, err := parseGoList(out, map[string]float64{"m/a": 3})
	want := []member{{name: "./a", seconds: 3, group: classDocker}, {name: ".", seconds: defaultSeconds, group: classLight}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
}

// A package one of whose test files, of the package itself or of its external
// test package, declares a browser is of the docker class; a marker quoted in a
// line of code or of prose declares nothing.
func TestGoClassFollowsTheBrowserMarker(t *testing.T) {
	repo := t.TempDir()
	writeFile(t, repo, "go.mod", "module m\n\ngo 1.26\n")
	marker := "//shardplan:browser\n"
	for pkg, files := range map[string]map[string]string{
		"inside":  {"a_test.go": marker + "package inside\n"},
		"outside": {"a_test.go": "package outside\n", "b_test.go": "package outside_test\n\n" + marker},
		"crlf":    {"a_test.go": "//shardplan:browser\r\npackage crlf\r\n"},
		"quoted":  {"a_test.go": "package quoted\n\nconst m = \"//shardplan:browser\" // not //shardplan:browser\n"},
		"source":  {"a.go": marker + "package source\n"},
	} {
		for name, body := range files {
			writeFile(t, repo, pkg+"/"+name, body)
		}
		if pkg != "source" {
			writeFile(t, repo, pkg+"/doc.go", "package "+pkg+"\n")
		}
	}
	got, err := goMembers(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	classes := map[string]string{}
	for _, m := range got {
		classes[m.name] = m.group
	}
	want := map[string]string{"./inside": classDocker, "./outside": classDocker, "./crlf": classDocker, "./quoted": classLight, "./source": classLight}
	if !maps.Equal(classes, want) {
		t.Errorf("got %v, want %v", classes, want)
	}
}

// A test file go list names and that cannot be read ends the plan.
func TestGoClassRefusesAnUnreadableTestFile(t *testing.T) {
	out := "m\t\tm\t\t" + t.TempDir() + "\tgone_test.go \n"
	if _, err := parseGoList(out, nil); err == nil || !strings.Contains(err.Error(), "gone_test.go") {
		t.Errorf("got %v, want an error naming the file", err)
	}
}

// On the SQLite leg a feature file is of the docker class when it, or one of its
// scenarios, rules or examples, is tagged to run a browser; on the Postgres leg
// every file is.
func TestFeatureClassFollowsTheBrowserTag(t *testing.T) {
	repo := t.TempDir()
	scenario := "  Scenario: s\n    Given x\n"
	for name, body := range map[string]string{
		"feature":  "@browser\nFeature: f\n" + scenario,
		"scenario": "Feature: f\n  Scenario: plain\n    Given x\n  @browser\n" + scenario,
		"rule":     "Feature: f\n  @browser\n  Rule: r\n  " + scenario,
		"examples": "Feature: f\n  Scenario Outline: o\n    Given <x>\n  @browser\n  Examples:\n    | x |\n    | 1 |\n",
		"prose":    "@browsers\nFeature: f\n  A @browser is prose here.\n" + scenario,
	} {
		writeFile(t, repo, "features/"+name+".feature", body)
	}
	sqlite, postgres, err := featureMembers(repo, timings{})
	if err != nil {
		t.Fatal(err)
	}
	classes := map[string]string{}
	for _, m := range sqlite {
		classes[path.Base(m.name)] = m.group
	}
	want := map[string]string{"feature.feature": classDocker, "scenario.feature": classDocker, "rule.feature": classDocker, "examples.feature": classDocker, "prose.feature": classLight}
	if !maps.Equal(classes, want) {
		t.Errorf("sqlite: got %v, want %v", classes, want)
	}
	if len(postgres) != len(sqlite) || slices.ContainsFunc(postgres, func(m member) bool { return m.group != classDocker }) {
		t.Errorf("postgres: %v", postgres)
	}
}

func TestRunRefuses(t *testing.T) {
	repo, results := fixture(t)
	writeFile(t, repo, "ci/keep", "")
	args := []string{"-repo", repo, "-junit", results, "-build", "b"}
	broken := func(name, root, file, body, want string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(file))
		old, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, root, file, body)
		if err := run(args, io.Discard); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error naming %q", name, err, want)
		}
		writeFile(t, root, file, string(old))
	}
	broken("no suite", results, goJUnit, "<testsuites/>", "no testsuite")
	broken("not XML", results, e2eJUnit, "<", e2eJUnit)
	broken("bad feature", repo, "features/new.feature", "nonsense\n", "new.feature")
	broken("no listSpecs", repo, "e2e/playwright.config.ts", "", "listSpecs")
	broken("bad module", repo, "go.mod", "nonsense\n", "go list")

	for _, bad := range [][]string{nil, {"-nope"}, {"-junit", results}, append(slices.Clone(args), "extra")} {
		if err := run(bad, io.Discard); err == nil {
			t.Errorf("run(%q) passed", bad)
		}
	}
	if err := run(append(slices.Clone(args), "-out", filepath.Join(repo, "no", "such.json")), io.Discard); err == nil {
		t.Error("an unwritable plan passed")
	}
	if err := os.Remove(filepath.Join(results, sqliteJUnit)); err != nil {
		t.Fatal(err)
	}
	if err := run(args, io.Discard); err == nil || !strings.Contains(err.Error(), sqliteJUnit) {
		t.Errorf("a missing JUnit file: %v", err)
	}
}

func TestGlobFilesRefusesNoMatch(t *testing.T) {
	if _, err := globFiles(t.TempDir(), "features/*.feature"); err == nil {
		t.Error("no feature file passed")
	}
}
