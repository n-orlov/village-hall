package main

import (
	"bytes"
	"errors"
	"fmt"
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
	// tests are the recorded tests of a spec that may be split.
	tests []member
	// skipped is of a recorded test that did not run.
	skipped bool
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

const listFormat = "{{.ImportPath}}\t{{.ForTest}}\t{{if .Module}}{{.Module.Path}}{{end}}\t{{join .Deps \" \"}}"

// goMembers lists the checkout's packages. A package is of the docker class
// when its test binary depends on testcontainers.
func goMembers(repo string, times map[string]float64) ([]member, error) {
	cmd := exec.Command("go", "list", "-test", "-f", listFormat, "./...")
	cmd.Dir = repo
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w: %s", err, stderr.String())
	}
	return parseGoList(string(out), times), nil
}

func parseGoList(out string, times map[string]float64) []member {
	var packages [][2]string // import path, module path
	docker := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 4 || f[1] != "" {
			continue // a package recompiled for a test
		}
		if tested, ok := strings.CutSuffix(f[0], ".test"); ok {
			docker[tested] = slices.Contains(strings.Fields(f[3]), containerDependency)
			continue
		}
		packages = append(packages, [2]string{f[0], f[2]})
	}
	var list []member
	for _, p := range packages {
		seconds, ok := times[p[0]]
		list = append(list, member{name: relativePackage(p[0], p[1]), seconds: recorded(seconds, ok), group: class(docker[p[0]])})
	}
	return list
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
// each outline row on its own.
func featureScenarios(file string) ([]string, error) {
	f, err := os.Open(file) //nolint:gosec // G304: a feature file of the checkout being planned
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // read only
	n := 0
	id := func() string { n++; return strconv.Itoa(n) }
	doc, err := gherkin.ParseGherkinDocument(f, id)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	var names []string
	for _, p := range gherkin.Pickles(*doc, file, id) {
		names = append(names, subtestName(p.Name))
	}
	return names, nil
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
		scenarios, err := featureScenarios(filepath.Join(repo, file))
		if err != nil {
			return nil, nil, err
		}
		s, ok := featureSeconds(scenarios, t.sqlite)
		sqlite = append(sqlite, member{name: file, seconds: recorded(s, ok), group: classLight})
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

// globFiles is the files of repo that match pattern, relative to repo.
func globFiles(repo, pattern string) ([]string, error) {
	found, err := filepath.Glob(filepath.Join(repo, filepath.FromSlash(pattern)))
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("no %s in %s", pattern, repo)
	}
	for i, f := range found {
		found[i] = path.Join(path.Dir(pattern), filepath.Base(f))
	}
	return found, nil
}

func readMembers(repo string, t timings) (m members, err error) {
	if m.goPackages, err = goMembers(repo, t.goPackages); err != nil {
		return m, err
	}
	if m.sqlite, m.postgres, err = featureMembers(repo, t); err != nil {
		return m, err
	}
	m.specs, err = specMembers(repo, t.specs, t.specTests)
	return m, err
}
