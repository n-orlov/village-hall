package main

import (
	"cmp"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	gherkin "github.com/cucumber/gherkin/go/v42"
	messages "github.com/cucumber/messages/go/v34"
)

// A shard with more failed tests than this is a broken change, not a flake.
const maxSecondOpinion = 10

// What e2e/part-reporter.ts puts on every testcase: its title id.
const titleIDProperty = "shard-plan-title-id"

// The scenario tags of the features suite that runs one scenario at a time,
// whose report is a file of its own (features/godog_test.go).
var serialTags = []string{"@dedicated-database", "@serve-upgrade"}

// failure is one failed test of a shard, under the names its JUnit file gives.
type failure struct {
	group  string // Go: the package; features: the feature's name; e2e: the spec file
	name   string // the test; a scenario with godog's " #N"; a spec's title id
	serial bool   // features: reported by the serial suite
}

// red is why a shard gets no second opinion.
type red string

func (r red) Error() string { return string(r) }

func redf(format string, args ...any) error { return red(fmt.Sprintf(format, args...)) }

// selection is what `ci/shard.sh --only` runs of a shard: the lines of its file
// and, for e2e, the part file beside it (e2e/part-reporter.ts).
type selection struct {
	lines []string
	part  []byte
}

// e2ePart is a part of spec files, each test named with its file.
type e2ePart struct {
	Tests  []string `json:"tests"`
	Rest   bool     `json:"rest"`
	ByFile bool     `json:"byFile"`
}

// runSecond decides on a second opinion for the shard id, and when it gets one
// writes what to run to selectFile (docs/ci.md "The second opinion").
func runSecond(stdout, stderr io.Writer, repo, dir, planFile, id, selectFile string) int {
	if err := second(stdout, repo, dir, planFile, id, selectFile); err != nil {
		_, _ = fmt.Fprintln(stderr, "shardmerge:", err)
		return 2
	}
	return 0
}

func second(stdout io.Writer, repo, dir, planFile, id, selectFile string) error {
	if err := removeSelection(selectFile); err != nil {
		return err
	}
	s, err := planShard(planFile, id)
	if err != nil {
		return err
	}
	failures, sel, err := decide(repo, dir, s)
	var reason red
	if errors.As(err, &reason) {
		_, _ = fmt.Fprintf(stdout, "no second opinion for shard %s: %s\n", id, reason)
		return nil
	}
	if err != nil {
		return err
	}
	if err := sel.write(selectFile); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "second opinion for shard %s: %d failed test(s)\n", id, len(failures))
	for _, f := range failures {
		_, _ = fmt.Fprintf(stdout, "  %s: %s\n", f.group, f.name)
	}
	return nil
}

// removeSelection removes an earlier decision's files, which would be taken for
// this one's.
func removeSelection(file string) error {
	for _, name := range []string{file, file + ".part.json"} {
		if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func planShard(planFile, id string) (shard, error) {
	shards, err := readPlan(planFile)
	if err != nil {
		return shard{}, err
	}
	i := slices.IndexFunc(shards, func(s shard) bool { return s.ID == id })
	if i < 0 {
		return shard{}, fmt.Errorf("%s: no shard %q", planFile, id)
	}
	return shards[i], nil
}

func (s selection) write(file string) error {
	if s.part != nil {
		if err := os.WriteFile(file+".part.json", s.part, 0o644); err != nil { //nolint:gosec // G306: a list of test titles
			return err
		}
	}
	return os.WriteFile(file, []byte(strings.Join(s.lines, "\n")+"\n"), 0o644) //nolint:gosec // G306: a list of tests
}

// decide gives the failed tests of a shard and what runs them again, or a red
// saying why the shard is red at once.
func decide(repo, dir string, s shard) ([]failure, selection, error) {
	if err := qualifies(dir, s.ID); err != nil {
		return nil, selection{}, err
	}
	var failures []failure
	var err error
	switch s.Kind {
	case kindGo:
		failures, err = goFailures(dir, s.ID)
	case kindE2E:
		failures, err = e2eFailures(dir, s)
	default:
		failures, err = scenarioFailures(dir, s.ID)
	}
	if err != nil {
		return nil, selection{}, err
	}
	switch n := len(failures); {
	case n == 0:
		return nil, selection{}, red("it failed without naming a failed test")
	case n > maxSecondOpinion:
		return nil, selection{}, redf("%d tests failed, more than %d", n, maxSecondOpinion)
	}
	slices.SortFunc(failures, func(a, b failure) int { return cmp.Or(cmp.Compare(a.group, b.group), cmp.Compare(a.name, b.name)) })
	sel, err := selectionOf(repo, s, failures)
	return failures, sel, err
}

// qualifies: the shard ran to its end, failed, and nothing but tests did.
func qualifies(dir, id string) error {
	switch status(dir, id) {
	case "green":
		return red("it is green")
	case "failed":
	default:
		return red("it did not end")
	}
	gate, err := os.ReadFile(filepath.Join(dir, "gate-"+id+".txt")) //nolint:gosec // G304: a shard's result in the named directory
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return redf("a failure that is no test: %s", strings.TrimSpace(string(gate)))
}

func selectionOf(repo string, s shard, failures []failure) (selection, error) {
	switch s.Kind {
	case kindGo:
		return goSelection(failures), nil
	case kindE2E:
		return e2eSelection(failures)
	}
	return scenarioSelection(repo, s, failures)
}

type junitText struct {
	Text string `xml:",chardata"`
}

type junitProperty struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

type junitCase struct {
	Classname  string          `xml:"classname,attr"`
	Name       string          `xml:"name,attr"`
	Status     string          `xml:"status,attr"` // Godog's
	Time       string          `xml:"time,attr"`
	Failure    *junitText      `xml:"failure"`
	Errors     []junitText     `xml:"error"`
	Properties []junitProperty `xml:"properties>property"`
}

func (c junitCase) failed() bool { return c.Failure != nil || len(c.Errors) > 0 }

type junitSuite struct {
	Name  string      `xml:"name,attr"`
	Cases []junitCase `xml:"testcase"`
}

// readSuites reads a shard's JUnit file. A file that is not there, or cannot be
// read as one, is of a run that did not end as it should have: red.
func readSuites(dir, name string) ([]junitSuite, error) {
	data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: a shard's result in the named directory
	if errors.Is(err, fs.ErrNotExist) {
		return nil, redf("it left no %s", name)
	}
	if err != nil {
		return nil, err
	}
	var file struct {
		Suites []junitSuite `xml:"testsuite"`
	}
	if err := xml.Unmarshal(legal(data), &file); err != nil {
		return nil, redf("%s cannot be read: %v", name, err)
	}
	return file.Suites, nil
}

// The starts of the lines by which the Go runtime ends a test binary: what had
// not run yet never does, and is in no report.
var crashLine = regexp.MustCompile(`(?m)^(panic|fatal error): `)

// goCases are the failed cases of a `go test` report. It is red when one of
// those says no test (a build error, a package failure), or a run that did not
// finish.
func goCases(dir, name string) (failed []junitCase, err error) {
	suites, err := readSuites(dir, name)
	if err != nil {
		return nil, err
	}
	for _, suite := range suites {
		for _, c := range suite.Cases {
			if !c.failed() {
				continue
			}
			if err := aTest(suite.Name, c); err != nil {
				return nil, err
			}
			failed = append(failed, c)
		}
	}
	return failed, nil
}

// aTest: the failed case is of one test, and the run went on after it.
func aTest(suite string, c junitCase) error {
	if c.Name == "TestMain" {
		return redf("package %s failed without naming a test (a build error, or a failure outside its tests)", suite)
	}
	if c.Failure != nil && (crashLine.MatchString(c.Failure.Text) || !strings.Contains(c.Failure.Text, "--- FAIL: "+c.Name+" (")) {
		return redf("%s of %s ended its test binary: the tests after it did not run", c.Name, c.Classname)
	}
	return nil
}

// under: the test is a subtest of the parent, at any depth. A "/" of a go
// shard's names is a level and nothing else (ci/go-test-names.sh writes a "/" of
// a subtest's own name "~s"), so the report's order does not matter.
func under(name, parent string) bool { return strings.HasPrefix(name, parent+"/") }

// parent: a subtest of the case failed.
func parent(failed []junitCase, c junitCase) bool {
	return slices.ContainsFunc(failed, func(o junitCase) bool {
		return o.Classname == c.Classname && under(o.Name, c.Name)
	})
}

// independent leaves out a test that failed only because a subtest did, whether Go
// failed it or a call that it made because of the failure (propagated.go). alone is
// the report of the runs of the parents as if their subtests passed.
func independent(failed []junitCase, alone func() ([]junitSuite, error)) ([]failure, error) {
	var out []failure
	for _, c := range failed {
		counts := !parent(failed, c)
		if !counts {
			var err error
			again := func() (bool, error) { return failsAlone(alone, c) }
			if counts, err = byItself(c, again); err != nil {
				return nil, err
			}
		}
		if counts {
			out = append(out, failure{group: c.Classname, name: c.Name})
		}
	}
	return out, nil
}

// lowest are the failed tests without a failed subtest. When they are too many
// for a second opinion by themselves, no parent of them is judged.
func lowest(failed []junitCase) []junitCase {
	return slices.DeleteFunc(slices.Clone(failed), func(c junitCase) bool { return parent(failed, c) })
}

func goFailures(dir, id string) ([]failure, error) {
	failed, err := goCases(dir, "junit-"+id+".xml")
	if err != nil {
		return nil, err
	}
	if low := lowest(failed); len(low) > maxSecondOpinion {
		failed = low
	}
	return independent(failed, func() ([]junitSuite, error) { return readSuites(dir, aloneReport(id)) })
}

// aloneReport is what ci/shard.sh has of the failed parents run again as if their
// subtests passed.
func aloneReport(id string) string { return "alone-" + id + ".xml" }

// failsAlone: the test failed in the run that was made for it. The report holds
// the runs of other parents too, in which this one fails through them alone.
func failsAlone(alone func() ([]junitSuite, error), c junitCase) (bool, error) {
	suites, err := alone()
	if err != nil {
		return false, err
	}
	found, fails := false, false
	for _, suite := range suites {
		for _, again := range suite.Cases {
			if again.Classname != c.Classname {
				continue
			}
			// A run that crashed says nothing of the parent it was made for.
			if again.failed() {
				if err := aTest(suite.Name, again); err != nil {
					return false, err
				}
			}
			if again.Name == c.Name {
				found, fails = true, fails || ownFailure(again) != ""
			}
		}
	}
	if !found {
		return false, redf("%s of %s was not judged: the run of its parents alone does not hold it", c.Name, c.Classname)
	}
	return fails, nil
}

// aloneSelection is what those runs take of a shard. One that gets no second
// opinion whatever its parents are has none.
func aloneSelection(dir, id string) (selection, error) {
	failed, err := goCases(dir, "junit-"+id+".xml")
	var reason red
	if errors.As(err, &reason) || err == nil && len(lowest(failed)) > maxSecondOpinion {
		return selection{}, nil
	}
	return parentsToJudge(failed), err
}

// parentsToJudge is a line to each failed test with a failed subtest: its package,
// the -run pattern of its top-level test, whole, its name, and how many seconds the
// run may take, with tabs between.
func parentsToJudge(failed []junitCase) selection {
	var s selection
	for _, c := range failed {
		if ownFailure(c) == failedByRace || !parent(failed, c) {
			continue
		}
		top, _, _ := strings.Cut(c.Name, "/")
		s.lines = append(s.lines, fmt.Sprintf("%s\t^%s$\t%s\t%d", c.Classname, regexp.QuoteMeta(top), c.Name, aloneSeconds(failed, c.Classname, top)))
	}
	return s
}

// aloneSeconds is what a run may take: twice as long as the first one of the
// top-level test took, and a minute.
func aloneSeconds(failed []junitCase, pkg, top string) int {
	for _, c := range failed {
		if seconds, err := strconv.ParseFloat(c.Time, 64); err == nil && c.Classname == pkg && c.Name == top {
			return 60 + int(2*seconds)
		}
	}
	return 60
}

// runAlone writes to selectFile the parents of the shard id to run as if their
// subtests passed (ci/go-test-alone.sh), and beside it the overlay to run them
// under (neutral.go), made of the overlay base. It writes no file when there is nothing to run.
func runAlone(stderr io.Writer, repo, dir, id, selectFile, base string) int {
	err := removeSelection(selectFile)
	var s selection
	if err == nil {
		s, err = aloneSelection(dir, id)
	}
	if err == nil && len(s.lines) > 0 {
		err = writeAlone(repo, s, selectFile, base)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "shardmerge:", err)
		return 2
	}
	return 0
}

func writeAlone(repo string, s selection, selectFile, base string) error {
	var packages, parents []string
	for _, line := range s.lines {
		fields := strings.Split(line, "\t")
		if !slices.Contains(packages, fields[0]) {
			packages = append(packages, fields[0])
		}
		parents = append(parents, fields[2])
	}
	if err := writeAloneOverlay(repo, base, selectFile+".overlay.json", packages, parents, nil); err != nil {
		return err
	}
	return s.write(selectFile)
}

// runLearn writes to out the overlay for one parent of a package, as runAlone
// does, with what the failures noted in the file tell (learned.go).
func runLearn(stderr io.Writer, repo, base, file, out, pkg, parent string) int {
	failures, err := readFailures(file)
	if err == nil {
		err = writeAloneOverlay(repo, base, out, []string{pkg}, []string{parent}, failures)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "shardmerge:", err)
		return 2
	}
	return 0
}

// goSelection is a line to each package: its import path, the -run pattern of
// its failed tests, each level of a name anchored, and the -skip pattern of what
// -run would take along, with tabs between. A test with a selected subtest runs
// to reach it, so it has no pattern of its own, which would take its other
// subtests along. Of the rest none has a failed subtest: all of theirs are left
// out.
func goSelection(failures []failure) selection {
	var packages []string
	runs, skips := map[string][]string{}, map[string][]string{}
	for _, f := range failures {
		if slices.ContainsFunc(failures, func(o failure) bool { return o.group == f.group && under(o.name, f.name) }) {
			continue
		}
		levels := strings.Split(f.name, "/")
		for i, level := range levels {
			levels[i] = "^" + regexp.QuoteMeta(level) + "$"
		}
		if runs[f.group] == nil {
			packages = append(packages, f.group)
		}
		run := strings.Join(levels, "/")
		runs[f.group] = append(runs[f.group], run)
		skips[f.group] = append(skips[f.group], run+"/.*")
	}
	var s selection
	for _, p := range packages {
		s.lines = append(s.lines, p+"\t"+strings.Join(runs[p], "|")+"\t"+strings.Join(skips[p], "|"))
	}
	return s
}

func e2eFailures(dir string, s shard) ([]failure, error) {
	suites, err := readSuites(dir, "junit-"+s.ID+".xml")
	if err != nil {
		return nil, err
	}
	var failures []failure
	for _, suite := range suites {
		for _, c := range suite.Cases {
			if !c.failed() {
				continue
			}
			f, err := specFailure(s, c)
			if err != nil {
				return nil, err
			}
			failures = append(failures, f)
		}
	}
	return failures, nil
}

func specFailure(s shard, c junitCase) (failure, error) {
	f := failure{group: c.Classname}
	for _, p := range c.Properties {
		if p.Name == titleIDProperty {
			f.name = p.Value // the last one is the reporter's
		}
	}
	if f.name == "" || !slices.Contains(s.Members, "e2e/"+f.group) {
		return f, redf("the failure %q of %q names no test of the shard", c.Name, c.Classname)
	}
	return f, nil
}

func e2eSelection(failures []failure) (selection, error) {
	var s selection
	part := e2ePart{ByFile: true}
	for _, f := range failures {
		file := "e2e/" + f.group
		if !slices.Contains(s.lines, file) {
			s.lines = append(s.lines, file)
		}
		part.Tests = append(part.Tests, f.group+" › "+f.name)
	}
	var err error
	s.part, err = json.Marshal(part)
	return s, err
}

// scenarioFailures reads Godog's two reports of a features shard. The `go test`
// view beside them must show no failure they do not name: a data race, a crash
// and a timeout are failures of no scenario.
func scenarioFailures(dir, id string) ([]failure, error) {
	failures, err := godogFailures(dir, "junit-"+id+".xml", false)
	if err != nil {
		return nil, err
	}
	serialReport := "junit-" + id + "-serial.xml"
	if anyExists(dir, []string{serialReport}) {
		serial, err := godogFailures(dir, serialReport, true)
		if err != nil {
			return nil, err
		}
		failures = append(failures, serial...)
	}
	return failures, unnamed(dir, id, failures)
}

func godogFailures(dir, name string, serial bool) ([]failure, error) {
	suites, err := readSuites(dir, name)
	if err != nil {
		return nil, err
	}
	var failures []failure
	for _, suite := range suites {
		for _, c := range suite.Cases {
			switch c.Status {
			case "failed", "undefined", "pending", "ambiguous":
				failures = append(failures, failure{group: suite.Name, name: c.Name, serial: serial})
			}
		}
	}
	return failures, nil
}

var subtestCount = regexp.MustCompile(`#\d+$`)

// subtestName is the name `go test` gives the subtest of a scenario.
func subtestName(scenario string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return '_'
		}
		return r
	}, scenario)
}

func unnamed(dir, id string, failures []failure) error {
	failed, err := goCases(dir, "junit-"+id+"-gotestsum.xml")
	if err != nil {
		return err
	}
	named := map[string]bool{}
	for _, f := range failures {
		named[subtestName(rowSuffix.ReplaceAllString(f.name, ""))] = true
	}
	// Every scenario is a subtest of the wrapper itself, whatever "/" its name
	// holds, so none is the parent of another.
	for _, c := range failed {
		scenario, ok := strings.CutPrefix(c.Name, featuresWrapper+"/")
		if c.Name == featuresWrapper || (ok && named[subtestCount.ReplaceAllString(scenario, "")]) {
			continue
		}
		return redf("%s failed, which the scenario report does not name", c.Name)
	}
	return nil
}

const featuresWrapper = "TestFeatures"

// scenarioSelection is a feature file and line to each failed scenario: an
// outline's row by the row's own line (features/godog_rows_test.go).
func scenarioSelection(repo string, s shard, failures []failure) (selection, error) {
	lines := map[failure][]string{}
	for _, member := range s.Members {
		if err := addScenarios(lines, repo, member, strings.TrimPrefix(s.Kind, kindFeatures)); err != nil {
			return selection{}, err
		}
	}
	var out selection
	for _, f := range failures {
		at := lines[f]
		if len(at) != 1 {
			return selection{}, redf("%q of the feature %q is %d scenarios of the shard's files, not one", f.name, f.group, len(at))
		}
		out.lines = append(out.lines, at[0])
	}
	return out, nil
}

// addScenarios adds where each scenario of a feature file is, under the names
// Godog's report of the leg gives it: the scenarios of one name in one suite are
// numbered in the order of the file.
func addScenarios(lines map[failure][]string, repo, member, leg string) error {
	feature, pickles, err := readFeature(repo, member)
	if err != nil || feature == nil {
		return err
	}
	at := nodeLines(feature)
	same := map[failure][]string{}
	for _, p := range pickles {
		tags := pickleTags(p)
		if leg == "sqlite" && slices.Contains(tags, "@postgres") {
			continue
		}
		serial := slices.ContainsFunc(tags, func(t string) bool { return slices.Contains(serialTags, t) })
		key := failure{group: feature.Name, name: p.Name, serial: serial}
		// The last node is the example row of an outline, else the scenario.
		same[key] = append(same[key], fmt.Sprintf("%s:%d", member, at[p.AstNodeIds[len(p.AstNodeIds)-1]]))
	}
	number(lines, same)
	return nil
}

// number adds the scenarios of each name as Godog names them: " #N" when there
// is more than one.
func number(lines, same map[failure][]string) {
	for key, where := range same {
		for i, line := range where {
			numbered := key
			if len(where) > 1 {
				numbered.name += fmt.Sprintf(" #%d", i+1)
			}
			lines[numbered] = append(lines[numbered], line)
		}
	}
}

// readFeature is a feature file and its scenarios, outline rows each one.
func readFeature(repo, member string) (*messages.Feature, []*messages.Pickle, error) {
	file, err := os.Open(filepath.Join(repo, member)) //nolint:gosec // G304: a feature file of the committed plan
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = file.Close() }()
	ids := (&messages.Incrementing{}).NewId
	doc, err := gherkin.ParseGherkinDocument(file, ids)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", member, err)
	}
	if doc.Feature == nil {
		return nil, nil, nil
	}
	return doc.Feature, gherkin.Pickles(*doc, member, ids), nil
}

func pickleTags(p *messages.Pickle) []string {
	tags := make([]string, len(p.Tags))
	for i, t := range p.Tags {
		tags[i] = t.Name
	}
	return tags
}

// scenariosOf is every scenario of a feature, those under a Rule too.
func scenariosOf(f *messages.Feature) []*messages.Scenario {
	var out []*messages.Scenario
	for _, child := range f.Children {
		if child.Scenario != nil {
			out = append(out, child.Scenario)
		}
		if child.Rule == nil {
			continue
		}
		for _, inRule := range child.Rule.Children {
			if inRule.Scenario != nil {
				out = append(out, inRule.Scenario)
			}
		}
	}
	return out
}

// nodeLines is the line of every scenario and example row of a feature, by id.
func nodeLines(f *messages.Feature) map[string]int64 {
	lines := map[string]int64{}
	for _, s := range scenariosOf(f) {
		lines[s.Id] = s.Location.Line
		for _, examples := range s.Examples {
			for _, row := range examples.TableBody {
				lines[row.Id] = row.Location.Line
			}
		}
	}
	return lines
}
