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
	// Through an os.Root: gosec's taint rule (G703) reports an os.WriteFile of
	// this path in some runs and not in others, so no //nolint of it holds.
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	name = filepath.FromSlash(name)
	if err := dir.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteFile(name, []byte(body), 0o644); err != nil {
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
		writeFile(t, repo, pkg+"/x.go", "package "+pkg+"\n\nfunc F() {}\n")
		writeFile(t, repo, pkg+"/x_test.go", "package "+pkg+"\n")
	}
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

// A package of aloneMembers shares its shard with nothing, however little it
// records and in whichever order it is packed.
func TestPlanKeepsALongPackageAlone(t *testing.T) {
	long := aloneMembers[0]
	for _, seconds := range []float64{1, 120, 500} {
		got := pack([]member{{name: "./a", seconds: 200}, {name: long, seconds: seconds}, {name: "./b", seconds: 1}})
		var rows []string
		for _, b := range got {
			rows = append(rows, strings.Join(b.members, ","))
		}
		slices.Sort(rows)
		if want := []string{"./a,./b", long}; !slices.Equal(rows, want) {
			t.Errorf("%s with %v recorded seconds: shards %q, want %q", long, seconds, rows, want)
		}
	}
}

// A package whose tests run no code of the module leaves no coverage counters,
// and ci/shard.sh fails a shard that left none: it is in a shard with a package
// that leaves some, one with tests of its own, and is never split.
func TestPlanGivesAPackageThatCountsNothingCompany(t *testing.T) {
	repo, results := fixture(t)
	writeFile(t, repo, "ci/keep", "")
	for name, body := range map[string]string{
		"bare/doc.go":       "// Package bare has a func in its comment alone.\npackage bare\n",
		"bare/x_test.go":    "package bare_test\n\nimport (\n\t\"testing\"\n\n\t_ \"example.com/fix/bare\"\n)\n\nfunc TestA(*testing.T) {}\n",
		"imports/x_test.go": "package imports\n\nimport (\n\t\"testing\"\n\n\t\"example.com/fix/a\"\n)\n\nfunc TestA(*testing.T) { a.F() }\n",
		"outside/x_test.go": "package outside\n\nimport \"testing\"\n\nfunc TestA(*testing.T) {}\n",
		"tau/x.go":          "package tau\n\nfunc F() {}\n",
	} {
		writeFile(t, repo, name, body)
	}
	writeFile(t, results, goJUnit, junit([]timed{
		{"example.com/fix/bare", 300}, {"example.com/fix/outside", 239}, {"example.com/fix/imports", 235},
		{"example.com/fix/big", 4}, {"example.com/fix/a", 3}, {"example.com/fix/b", 100},
		{"example.com/fix/c", 5}, {"example.com/fix/d", 80}, {"example.com/fix/new", 6},
		{"example.com/fix/tau", 0},
	}, timed{"TestA", 150}, timed{"TestB", 150}))
	if err := run([]string{"-repo", repo, "-junit", results, "-build", "b"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	wantRows(t, readPlan(t, filepath.Join(repo, "ci", "shards.json")), kindGo,
		"light 303 ./a,./bare",
		"light 243 ./big,./outside,./tau",
		"light 240 ./c,./imports",
		"light 186 ./b,./d,./new",
	)
	// With nothing to spare the packages are planned all the same.
	alone := []bin{{members: []string{"./bare"}}, {members: []string{"./a"}}}
	got := accompany(slices.Clone(alone), []member{{name: "./bare", uncounted: true}, {name: "./a"}})
	if !reflect.DeepEqual(got, alone) {
		t.Errorf("with no package to spare: %+v, want %+v", got, alone)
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

// listing is `go list` output in listFormat, one package for each list of fields.
func listing(packages ...[]string) string {
	var b strings.Builder
	for _, fields := range packages {
		b.WriteString(strings.Join(fields, fieldEnd) + recordEnd)
	}
	return b.String()
}

// A package whose test binary depends on testcontainers, as listed or
// recompiled for the test, is of the docker class.
func TestGoClassFollowsTheTestBinarysDependencies(t *testing.T) {
	out := listing(
		[]string{"pm/a", "a", "mm"}, []string{"pm/a.test", "Dfmt", "D" + containerDependency},
		[]string{"pm/a [m/a.test]", "tm/a", "a", "mm"},
		[]string{"pm/b", "a", "mm"}, []string{"pm/b.test", "D" + containerDependency + " [m/b.test]"},
		[]string{"pm", "a", "mm"}, []string{"pm.test", "Dfmt"},
	)
	got, err := parseGoList(out, timings{goPackages: map[string]float64{"m/a": 3}})
	want := []member{
		{name: "./a", seconds: 3, group: classDocker, uncounted: true},
		{name: "./b", seconds: defaultSeconds, group: classDocker, uncounted: true},
		{name: ".", seconds: defaultSeconds, group: classLight, uncounted: true},
	}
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
	got, err := goMembers(repo, timings{})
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

// buildFixture is a checkout whose packages declare a browser, or import
// testcontainers, in a file that only some of a shard's builds compile.
func buildFixture(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	marker := "//shardplan:browser\n"
	writeFile(t, repo, "go.mod", "module m\n\ngo 1.26\n\nrequire "+containerDependency+" v0.0.0\n\nreplace "+containerDependency+" => ./tc\n")
	writeFile(t, repo, "tc/go.mod", "module "+containerDependency+"\n\ngo 1.26\n")
	writeFile(t, repo, "tc/tc.go", "package testcontainers\n")
	for name, body := range map[string]string{
		"suffixarm/browser_arm64_test.go": marker + "package suffixarm\n",
		"suffixamd/browser_amd64_test.go": marker + "package suffixamd\n",
		"linuxarm/b_linux_arm64_test.go":  marker + "package linuxarm_test\n",
		"tagarm/b_test.go":                "//go:build arm64\n\n" + marker + "package tagarm\n",
		"notarm/b_test.go":                "//go:build !arm64\n\n" + marker + "package notarm\n",
		"race/b_test.go":                  "//go:build race\n\n" + marker + "package race\n",
		"racearm/b_arm64_test.go":         "//go:build race\n\n" + marker + "package racearm\n",
		"norace/b_test.go":                "//go:build !race && amd64\n\n" + marker + "package norace\n",
		"cgoarm/b_arm64_test.go":          "//go:build cgo\n\n" + marker + "package cgoarm\n",
		"containerarm/c_arm64_test.go":    "package containerarm\n\nimport _ \"" + containerDependency + "\"\n",
		"containeramd/c_amd64_test.go":    "package containeramd\n\nimport _ \"" + containerDependency + "\"\n",
		"otheros/b_darwin_test.go":        marker + "package otheros\n",
		"othertag/b_test.go":              "//go:build perf\n\n" + marker + "package othertag\n",
		"plain/p_arm64_test.go":           "package plain\n",
	} {
		writeFile(t, repo, name, body)
		pkg := path.Dir(name)
		writeFile(t, repo, pkg+"/doc.go", "package "+pkg+"\n")
	}
	return repo
}

// The plan is one for both architectures and for the nightly's -race: a package
// is of the docker class when any of these builds of it runs a browser or
// containers, whichever machine plans, and it is listed once. A file no shard
// compiles declares nothing.
func TestGoClassIsTheSameFromEveryMachine(t *testing.T) {
	repo := buildFixture(t)
	want := map[string]string{
		"./suffixarm": classDocker, "./suffixamd": classDocker, "./linuxarm": classDocker, "./tagarm": classDocker, "./notarm": classDocker,
		"./race": classDocker, "./racearm": classDocker, "./norace": classDocker, "./cgoarm": classDocker,
		"./containerarm": classDocker, "./containeramd": classDocker,
		"./otheros": classLight, "./othertag": classLight, "./plain": classLight,
	}
	for _, env := range [][]string{{"linux", "amd64", "1"}, {"linux", "arm64", "0"}, {"darwin", "arm64", "0"}} {
		t.Setenv("GOOS", env[0])
		t.Setenv("GOARCH", env[1])
		t.Setenv("CGO_ENABLED", env[2])
		got, err := goMembers(repo, timings{})
		if err != nil {
			t.Fatalf("%v: %v", env, err)
		}
		classes := map[string]string{}
		for _, m := range got {
			classes[m.name] = m.group
		}
		if len(got) != len(want) || !maps.Equal(classes, want) {
			t.Errorf("%v: got %v, want %v", env, got, want)
		}
	}
}

// `go test ./x` fails where x has no file for the build, so a package that a
// build leaves out is refused, from every machine, rather than left out.
func TestGoMembersRefuseAPackageMissingFromABuild(t *testing.T) {
	for file, want := range map[string]string{
		"only/x_arm64_test.go": "./only has Go files only for linux/arm64, linux/arm64 -race,",
		"only/x_amd64.go":      "./only has Go files only for linux/amd64, linux/amd64 -race,",
	} {
		repo := t.TempDir()
		writeFile(t, repo, "go.mod", "module m\n\ngo 1.26\n")
		writeFile(t, repo, "whole/x.go", "package whole\n")
		writeFile(t, repo, file, "package only\n")
		for _, arch := range []string{"amd64", "arm64"} {
			t.Setenv("GOARCH", arch)
			if _, err := goMembers(repo, timings{}); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s from %s: got %v, want an error with %q", file, arch, err, want)
			}
		}
	}
}

// Every package of the named build's plan is listed once, whatever bytes Go
// allows in the names of its test files and of the checkout's directory, and
// the browser marker is read from the file that holds it, on either
// architecture.
func TestPlanReadsEveryGoFileByItsWholeName(t *testing.T) {
	old, results := fixture(t)
	repo := filepath.Join(t.TempDir(), "my\tcheckout [1] |x")
	if err := os.CopyFS(repo, os.DirFS(old)); err != nil {
		t.Fatal(err)
	}
	writeFile(t, repo, "ci/keep", "")
	browser := "//shardplan:browser\n"
	for dir, files := range map[string]map[string]string{
		"space":     {"valid file_test.go": "", "other_test.go": ""},
		"leading":   {"a  two_arm64_test.go": browser},
		"tab":       {"a\tb_amd64_test.go": browser},
		"newline":   {"a\nb_test.go": browser},
		"nbsp":      {"a\u00a0b\u2003c_test.go": browser},
		"pipe":      {"a|\"b'_test.go": browser},
		"bytes":     {"bad\xff_test.go": browser},
		"plain":     {"a b\tc\nd|e_test.go": ""},
		"twin":      {"x_test.go": ""},
		"twin.test": {"y z_test.go": browser},
		"lone.test": {},
	} {
		writeFile(t, repo, dir+"/doc.go", "package x\n")
		for name, marker := range files {
			writeFile(t, repo, dir+"/"+name, marker+"package x\n")
		}
	}
	for _, arch := range []string{"amd64", "arm64"} {
		t.Setenv("GOARCH", arch)
		if err := run([]string{"-repo", repo, "-junit", results, "-build", "main #7"}, io.Discard); err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
		got := map[string][]string{}
		for _, s := range readPlan(t, filepath.Join(repo, "ci", "shards.json")).Shards {
			if s.Kind != kindGo {
				continue
			}
			for _, m := range s.Members {
				got[m] = append(got[m], s.Class)
			}
		}
		want := map[string][]string{}
		for _, p := range []string{"./a", "./b", "./big", "./c", "./d", "./new", "./space", "./plain", "./twin", "./lone.test"} {
			want[p] = []string{classLight}
		}
		for _, p := range []string{"./leading", "./tab", "./newline", "./nbsp", "./pipe", "./bytes", "./twin.test"} {
			want[p] = []string{classDocker}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", arch, got, want)
		}
	}
}

// A test file go list names and that cannot be read ends the plan.
func TestGoClassRefusesAnUnreadableTestFile(t *testing.T) {
	out := listing([]string{"pm", "a", "mm", "d" + t.TempDir(), "fgone_test.go"})
	if _, err := parseGoList(out, timings{}); err == nil || !strings.Contains(err.Error(), "gone_test.go") {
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
