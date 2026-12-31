package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	gherkin "github.com/cucumber/gherkin/go/v42"
)

// A member is one thing a shard runs.
type member struct {
	name    string
	seconds float64
	// group is what it may share a shard with: the class of a Go package, the
	// Playwright project of a spec.
	group string
	// tests are the recorded tests of a spec or a Go package that may be split.
	tests []member
	// skipped is of a recorded test that did not run.
	skipped bool
	// uncounted is of a Go package that leaves no coverage counters: it has no
	// test, or its test binary holds no code of the module.
	uncounted bool
}

type members struct {
	goPackages, sqlite, postgres, specs []member
}

// recorded is the time of a member, or the default for one with none.
func recorded(seconds float64, ok bool) float64 {
	if !ok {
		return defaultSeconds
	}
	return seconds
}

// The dependency that makes a package's tests start containers.
const containerDependency = "github.com/testcontainers/testcontainers-go"

// What declares that a member runs a browser, which no dependency shows: a
// comment line of one of a package's test files, or a tag of a feature file or
// of one of its scenarios. ci/shard.sh leaves a light shard no browser, so an
// undeclared one fails there.
var browserMarker = regexp.MustCompile(`(?m)^//shardplan:browser\r?$`)

const browserTag = "@browser"

// The `go list` output of one package is a line of fields, each a tag letter and
// a value, each ended by a NUL byte. A file or directory name may hold a space,
// a tab, a newline or any other byte but NUL, so nothing else separates them:
// the newline `go list` adds after a package is the only one that follows a NUL.
const (
	fieldPath    = 'p'
	fieldForTest = 't' // set for a package recompiled for a test
	fieldMatched = 'a' // set for a package of the checkout, not a test binary
	fieldModule  = 'm'
	fieldDir     = 'd'
	fieldDep     = 'D'
	fieldFile    = 'f' // a test file, one field each
	fieldCode    = 'g' // a file that is no test, one field each

	fieldEnd  = "\x00"
	recordEnd = fieldEnd + "\n"
)

// The template writes each field's NUL with {{"\x00"}}: an argument of a
// command cannot hold the byte.
const listFormat = `p{{.ImportPath}}{{"\x00"}}` +
	`{{with .ForTest}}t{{.}}{{"\x00"}}{{end}}` +
	`{{with .Match}}a{{"\x00"}}{{end}}` +
	`{{with .Module}}m{{.Path}}{{"\x00"}}{{end}}` +
	`d{{.Dir}}{{"\x00"}}` +
	`{{range .Deps}}D{{.}}{{"\x00"}}{{end}}` +
	`{{range .GoFiles}}g{{.}}{{"\x00"}}{{end}}` +
	`{{range .CgoFiles}}g{{.}}{{"\x00"}}{{end}}` +
	`{{range .TestGoFiles}}f{{.}}{{"\x00"}}{{end}}` +
	`{{range .XTestGoFiles}}f{{.}}{{"\x00"}}{{end}}`

// A goBuild is one way ci/shard.sh may build the Go tests: its container is
// Linux with cgo, on a node of either architecture, and the nightly adds -race.
// Each picks its own files (browser_arm64_test.go, `//go:build race`).
type goBuild struct {
	arch string
	race bool
}

func (b goBuild) String() string {
	if b.race {
		return "linux/" + b.arch + " -race"
	}
	return "linux/" + b.arch
}

var goBuilds = []goBuild{{arch: "amd64"}, {arch: "arm64"}, {arch: "amd64", race: true}, {arch: "arm64", race: true}}

// list is what `go list` prints of the checkout's packages in this build.
func (b goBuild) list(repo string) (string, error) {
	args := []string{"list", "-test", "-f", listFormat}
	if b.race {
		args = append(args, "-race")
	}
	cmd := exec.Command("go", append(args, "./...")...) //nolint:gosec // G204: every argument is a constant of this file
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+b.arch, "CGO_ENABLED=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go list (%s): %w: %s", b, err, stderr.String())
	}
	return string(out), nil
}

// goMembers lists the checkout's packages, the same from whichever machine
// plans. A package is of the docker class when, in one of the builds, its test
// binary depends on testcontainers or one of its test files declares a browser:
// the plan is one for all nodes, and a shard may run on any of them.
func goMembers(repo string, t timings) ([]member, error) {
	lists := make([][]member, len(goBuilds))
	for i, b := range goBuilds {
		out, err := b.list(repo)
		if err != nil {
			return nil, err
		}
		if lists[i], err = parseGoList(out, t); err != nil {
			return nil, err
		}
	}
	return mergeBuilds(lists)
}

// mergeBuilds is each package of the lists, one list for each of goBuilds, once.
// It refuses a package that a build leaves out: `go test` fails on a package
// with no file for its build, so the package's shard would fail on some nodes.
func mergeBuilds(lists [][]member) ([]member, error) {
	var merged []member
	at := map[string]int{}
	in := map[string][]string{} // the builds that hold a package
	for i, list := range lists {
		for _, m := range list {
			if _, ok := at[m.name]; !ok {
				at[m.name] = len(merged)
				merged = append(merged, m)
			}
			if m.group == classDocker {
				merged[at[m.name]].group = classDocker
			}
			if m.uncounted {
				merged[at[m.name]].uncounted, merged[at[m.name]].tests = true, nil
			}
			in[m.name] = append(in[m.name], goBuilds[i].String())
		}
	}
	for _, m := range merged {
		if builds := in[m.name]; len(builds) != len(goBuilds) {
			return nil, fmt.Errorf("%s has Go files only for %s, and its shard runs in every build: give it a file with no constraint (a doc.go)",
				m.name, strings.Join(builds, ", "))
		}
	}
	return merged, nil
}

// listed is the fields of one package, the values of each under its tag.
type listed map[byte][]string

func parseListed(record string) listed {
	p := listed{}
	for _, field := range strings.Split(record, fieldEnd) {
		if field != "" {
			p[field[0]] = append(p[field[0]], field[1:])
		}
	}
	return p
}

// value is a field a package has at most one of, "" when it has none.
func (p listed) value(tag byte) string { return strings.Join(p[tag], "") }

// containers reports whether a dependency starts containers; one recompiled
// for the test reads "path [path.test]".
func (p listed) containers() bool {
	return slices.ContainsFunc(p[fieldDep], func(dep string) bool {
		path, _, _ := strings.Cut(dep, " ")
		return path == containerDependency
	})
}

// importsModule reports whether the test binary of a package of module depends
// on another package of it.
func (p listed) importsModule(pkg, module string) bool {
	return slices.ContainsFunc(p[fieldDep], func(dep string) bool {
		path, _, _ := strings.Cut(dep, " ")
		return path != pkg && path != pkg+"_test" && (path == module || strings.HasPrefix(path, module+"/"))
	})
}

var function = regexp.MustCompile(`(?m)^func\b`)

// parseGoList reads the output of one build's `go list -test`. A test binary
// is the listed "<package>.test" that the checkout's pattern did not match: a
// directory may be called that too, and is then a package like any other.
func parseGoList(out string, t timings) ([]member, error) {
	var packages []listed
	binaries := map[string]listed{} // the test binaries, by package
	for _, record := range strings.Split(out, recordEnd) {
		switch p := parseListed(record); {
		case p.value(fieldPath) == "" || p.value(fieldForTest) != "":
		case p[fieldMatched] != nil:
			packages = append(packages, p)
		default:
			binaries[strings.TrimSuffix(p.value(fieldPath), ".test")] = p
		}
	}
	var list []member
	for _, p := range packages {
		m, err := p.member(binaries[p.value(fieldPath)], t)
		if err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, nil
}

// member is a package of the checkout as the planner takes it, with its test
// binary.
func (p listed) member(binary listed, t timings) (member, error) {
	dir, path, module := p.value(fieldDir), p.value(fieldPath), p.value(fieldModule)
	browser, err := anyMatches(dir, p[fieldFile], browserMarker)
	if err != nil {
		return member{}, err
	}
	code, err := anyMatches(dir, p[fieldCode], function)
	if err != nil {
		return member{}, err
	}
	seconds, ok := t.goPackages[path]
	m := member{
		name:      relativePackage(path, module),
		seconds:   recorded(seconds, ok),
		group:     class(binary.containers() || browser),
		uncounted: len(p[fieldFile]) == 0 || !code && !binary.importsModule(path, module),
	}
	if !m.uncounted { // each part would leave no counters
		m.tests = goTestsOf(t.goTests[path])
	}
	return m, nil
}

// anyMatches reports whether one of the files of dir matches the pattern.
func anyMatches(dir string, files []string, pattern *regexp.Regexp) (bool, error) {
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: a Go file go list names in the checkout being planned
		if err != nil {
			return false, err
		}
		if pattern.Match(data) {
			return true, nil
		}
	}
	return false, nil
}

// relativePackage is a package as `go test` takes it from the module's root.
func relativePackage(importPath, module string) string {
	if importPath == module {
		return "."
	}
	return "./" + strings.TrimPrefix(importPath, module+"/")
}

func class(docker bool) string {
	if docker {
		return classDocker
	}
	return classLight
}

// featureScenarios is the Go subtest name of every scenario of a feature file,
// each outline row on its own; browser is true when one of them is tagged to
// run a browser.
func featureScenarios(file string) (names []string, browser bool, err error) {
	f, err := os.Open(file) //nolint:gosec // G304: a feature file of the checkout being planned
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }() // read only
	n := 0
	id := func() string { n++; return strconv.Itoa(n) }
	doc, err := gherkin.ParseGherkinDocument(f, id)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", file, err)
	}
	// A scenario holds the tags of its feature, rule and examples too.
	for _, p := range gherkin.Pickles(*doc, file, id) {
		names = append(names, subtestName(p.Name))
		for _, tag := range p.Tags {
			browser = browser || tag.Name == browserTag
		}
	}
	return names, browser, nil
}

// featureSeconds is the recorded time of a file's scenarios on one leg; ok is
// false when none of them has one.
func featureSeconds(scenarios []string, times map[string]float64) (total float64, ok bool) {
	for _, s := range scenarios {
		t, found := times[s]
		total += t
		ok = ok || found
	}
	return total, ok
}

func featureMembers(repo string, t timings) (sqlite, postgres []member, err error) {
	files, err := globFiles(repo, "features/*.feature")
	if err != nil {
		return nil, nil, err
	}
	for _, file := range files {
		scenarios, browser, err := featureScenarios(filepath.Join(repo, file))
		if err != nil {
			return nil, nil, err
		}
		s, ok := featureSeconds(scenarios, t.sqlite)
		sqlite = append(sqlite, member{name: file, seconds: recorded(s, ok), group: class(browser)})
		p, ok := featureSeconds(scenarios, t.postgres)
		postgres = append(postgres, member{name: file, seconds: recorded(p, ok), group: classDocker})
	}
	return sqlite, postgres, nil
}

// The spec that needs two workers alive together.
const isolationSpec = "worker-isolation.spec.ts"

// The Playwright projects of e2e/playwright.config.ts.
const (
	projectIsolation = "worker-isolation"
	projectLists     = "lists"
	projectChromium  = "chromium"
)

var (
	listSpecsLine = regexp.MustCompile(`const listSpecs = \[([^\]]*)\]`)
	quoted        = regexp.MustCompile(`'([^']*)'`)
)

// listSpecPatterns reads the `lists` project's spec patterns from the
// Playwright config, so that the plan and the config cannot drift apart.
func listSpecPatterns(repo string) ([]string, error) {
	config, err := os.ReadFile(filepath.Join(repo, "e2e", "playwright.config.ts")) //nolint:gosec // G304: a fixed file of the checkout being planned
	if err != nil {
		return nil, err
	}
	line := listSpecsLine.FindSubmatch(config)
	if line == nil {
		return nil, errors.New("e2e/playwright.config.ts has no `const listSpecs = [...]`")
	}
	var patterns []string
	for _, m := range quoted.FindAllSubmatch(line[1], -1) {
		patterns = append(patterns, string(m[1]))
	}
	return patterns, nil
}

func specProject(spec string, lists []string) string {
	if spec == isolationSpec {
		return projectIsolation
	}
	for _, pattern := range lists {
		if ok, _ := path.Match(pattern, spec); ok {
			return projectLists
		}
	}
	return projectChromium
}

func specMembers(repo string, times map[string]float64, tests map[string]map[string]testTime) ([]member, error) {
	lists, err := listSpecPatterns(repo)
	if err != nil {
		return nil, err
	}
	files, err := globFiles(repo, "e2e/*.spec.ts")
	if err != nil {
		return nil, err
	}
	var list []member
	for _, file := range files {
		spec := path.Base(file)
		seconds, ok := times[spec]
		s := member{name: file, seconds: recorded(seconds, ok), group: specProject(spec, lists)}
		if s.group != projectIsolation { // its two tests meet in one run
			s.tests = testsOf(tests[spec])
		}
		list = append(list, s)
	}
	return list, nil
}

// globFiles is the files of repo that match pattern, relative to repo. The
// checkout's own path is not read as part of the pattern.
func globFiles(repo, pattern string) ([]string, error) {
	found, err := fs.Glob(os.DirFS(repo), pattern)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("no %s in %s", pattern, repo)
	}
	return found, nil
}

func readMembers(repo string, t timings) (m members, err error) {
	if m.goPackages, err = goMembers(repo, t); err != nil {
		return m, err
	}
	if m.sqlite, m.postgres, err = featureMembers(repo, t); err != nil {
		return m, err
	}
	m.specs, err = specMembers(repo, t.specs, t.specTests)
	return m, err
}
