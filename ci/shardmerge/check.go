package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The check that a merged report holds the tests of its build's commit, each as
// often as the commit does (docs/ci.md "The same tests as the commit"). The
// commit's tests come from ci/testinventory, which knows nothing of the plan;
// the plan is read here only to tell which shard a test belongs to, so that
// what a shard that did not pass lacks is not reported twice over.

// inventory is ci/testinventory's file.
type inventory struct {
	Module     string                               `json:"module"`
	Go         map[string]map[string]int            `json:"go"`
	Scenarios  map[string]map[string]feature        `json:"scenarios"`
	Playwright map[string]map[string]map[string]int `json:"playwright"`
	Vitest     map[string]map[string]int            `json:"vitest"`
}

type feature struct {
	Feature string         `json:"feature"`
	Tests   map[string]int `json:"tests"`
}

// The sets of tests that are compared. A database leg's is named as its shards'
// kind ends.
const (
	setGo         = "go"
	setSQLite     = "sqlite"
	setPostgres   = "postgres"
	setPlaywright = "playwright"
	setVitest     = "vitest"
)

const (
	vitestID     = "vitest"
	vitestReport = "junit-vitest.xml"
	// The suite of the partial file of a cut run (e2e/partial-junit-reporter.ts),
	// which says no project.
	partialSuite = "partial"
)

// testKey names a test: group is the Go package, the feature's name, the spec
// file or the Vitest file, and project is Playwright's.
type testKey struct {
	set, project, group, name string
}

func (k testKey) String() string {
	parts := []string{k.set}
	if k.project != "" {
		parts = append(parts, k.project)
	}
	return strings.Join(append(parts, k.group), " ") + ": " + k.name
}

// Godog numbers the scenarios of one name in a report: the rows of an outline.
var rowSuffix = regexp.MustCompile(` #\d+$`)

func readInventory(path string) (inventory, error) {
	var inv inventory
	data, err := os.ReadFile(path) //nolint:gosec // G304: the inventory is the tool's own command-line argument
	if err != nil {
		return inv, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&inv); err != nil {
		return inv, fmt.Errorf("%s: %w", path, err)
	}
	for kind, n := range map[string]int{
		setGo: len(inv.Go), setSQLite: len(inv.Scenarios[setSQLite]), setPostgres: len(inv.Scenarios[setPostgres]),
		setPlaywright: len(inv.Playwright), setVitest: len(inv.Vitest),
	} {
		if n == 0 {
			return inv, fmt.Errorf("%s: it holds no %s test", path, kind)
		}
	}
	return inv, nil
}

// expected is the inventory's tests, each with its count.
func (inv inventory) expected() map[testKey]int {
	want := map[testKey]int{}
	add := func(set, project, group string, tests map[string]int) {
		for name, n := range tests {
			want[testKey{set, project, group, name}] += n
		}
	}
	for pkg, tests := range inv.Go {
		add(setGo, "", pkg, tests)
	}
	for leg, files := range inv.Scenarios {
		for _, f := range files {
			add(leg, "", f.Feature, f.Tests)
		}
	}
	for project, files := range inv.Playwright {
		for file, tests := range files {
			add(setPlaywright, project, file, tests)
		}
	}
	for file, tests := range inv.Vitest {
		add(setVitest, "", file, tests)
	}
	return want
}

type reportedSuite struct {
	Name     string `xml:"name,attr"`
	Hostname string `xml:"hostname,attr"`
	Cases    []struct {
		Name      string `xml:"name,attr"`
		Classname string `xml:"classname,attr"`
	} `xml:"testcase"`
}

// reported is the tests of the merged files, each with the number of its test
// cases. A test Playwright retried or a skipped one is one test case. A file
// that is not there holds nothing: no shard gave it anything.
func reported(dir string) (map[testKey]int, error) {
	got := map[testKey]int{}
	for set, name := range map[string]string{
		setGo: goReport, setSQLite: sqliteMerged, setPostgres: postgresMerged,
		setPlaywright: e2eReport, setVitest: vitestReport,
	} {
		data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: a result in the named directory
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var file struct {
			Suites []reportedSuite `xml:"testsuite"`
		}
		if err := xml.Unmarshal(legal(data), &file); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		for _, suite := range file.Suites {
			addSuite(got, set, suite)
		}
	}
	return got, nil
}

func addSuite(got map[testKey]int, set string, suite reportedSuite) {
	// A cut run's cases cannot be told apart by project. Its shard did not
	// pass, and its tests count as missing from it.
	if set == setPlaywright && suite.Hostname == "" && suite.Name == partialSuite {
		return
	}
	for _, c := range suite.Cases {
		k := testKey{set: set, group: suite.Name, name: c.Name}
		switch set {
		case setSQLite, setPostgres:
			// The `go test` view that stands in for a run Godog wrote nothing of
			// names no feature; that shard did not pass.
			if strings.HasPrefix(c.Name, "TestFeatures") {
				continue
			}
			k.group, k.name = cmp.Or(c.Classname, suite.Name), rowSuffix.ReplaceAllString(c.Name, "")
		case setPlaywright:
			k.project = suite.Hostname
		}
		got[k]++
	}
}

// The escapes of a title's id in the plan (e2e/part-reporter.ts), and what
// Playwright's junit reporter drops from a name.
var (
	idEscape = regexp.MustCompile(`\\u[0-9a-f]{4}`)
	dropped  = regexp.MustCompile("[\x00-\x08\x0b\x0c\x0e-\x1f\x7f-\u0084\u0086-\u009f]")
)

// reportedName is the name a report gives the test of a title's id.
func reportedName(id string) string {
	id = idEscape.ReplaceAllStringFunc(id, func(e string) string {
		r, _ := strconv.ParseUint(e[2:], 16, 16) // four hex digits
		return string(rune(r))
	})
	return dropped.ReplaceAllString(id, "")
}

// owners are the shards of the plan that run a test.
func owners(shards []shard, inv inventory, k testKey) []string {
	switch k.set {
	case setVitest:
		return []string{vitestID}
	case setGo:
		member := "."
		if k.group != inv.Module {
			member = "./" + strings.TrimPrefix(k.group, inv.Module+"/")
		}
		top, _, _ := strings.Cut(k.name, "/") // a subtest runs with it
		return partOwners(shards, kindGo, member, func(test string) bool { return test == top })
	case setPlaywright:
		return partOwners(shards, kindE2E, "e2e/"+k.group, func(id string) bool { return reportedName(id) == k.name })
	}
	var ids []string
	for file, f := range inv.Scenarios[k.set] {
		if f.Feature == k.group {
			ids = append(ids, holding(shards, kindFeatures+k.set, file)...)
		}
	}
	slices.Sort(ids)
	return ids
}

func holding(shards []shard, kind, member string) []string {
	var ids []string
	for _, s := range shards {
		if s.Kind == kind && slices.Contains(s.Members, member) {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

// partOwners: of a split member, the part that lists the test, else the parts
// that list none, which run the rest; of a whole one, the shard that holds it.
func partOwners(shards []shard, kind, member string, lists func(test string) bool) []string {
	var listed, rest []string
	for _, s := range shards {
		if s.Kind != kind || !slices.Contains(s.Members, member) {
			continue
		}
		switch {
		case slices.ContainsFunc(s.Tests, lists):
			listed = append(listed, s.ID)
		case len(s.Tests) == 0:
			rest = append(rest, s.ID)
		}
	}
	if len(listed) > 0 {
		return listed
	}
	return rest
}

// notPassed is the ids of the shards that did not pass, the Vitest lane among
// them.
func notPassed(dir string, shards []shard) map[string]bool {
	_, unreadable := mergeJUnit(dir, shards, nil)
	failed := map[string]bool{}
	for _, s := range shards {
		if problemOf(dir, s, unreadable[s.ID]) != "" {
			failed[s.ID] = true
		}
	}
	if status(dir, vitestID) != "green" || !anyExists(dir, []string{vitestReport}) {
		failed[vitestID] = true
	}
	return failed
}

// comparison is how a report differs from its commit's inventory.
type comparison struct {
	// lines names each mismatch no failed shard explains.
	lines []string
	// The number of tests those are, and of the ones a failed shard explains, by
	// that shard.
	missing, doubled, unexpected int
	explained                    map[string]int
}

func compare(want, got map[testKey]int, owned func(testKey) []string, failed map[string]bool) comparison {
	c := comparison{explained: map[string]int{}}
	keys := maps.Clone(want)
	maps.Copy(keys, got)
	for _, k := range slices.SortedFunc(maps.Keys(keys), func(a, b testKey) int { return cmp.Compare(a.String(), b.String()) }) {
		c.test(k, want[k], got[k], owned, failed)
	}
	return c
}

// test compares one test's count in the report with the commit's. A Go subtest
// is in no inventory, so only a second case of it can be told.
func (c *comparison) test(k testKey, want, got int, owned func(testKey) []string, failed map[string]bool) {
	if k.set == setGo && strings.Contains(k.name, "/") {
		want = 1
		got = max(got, want)
	}
	switch {
	case want > 0 && got > want:
		// No failed shard runs a test twice.
		c.doubled += got - want
		c.lines = append(c.lines, fmt.Sprintf("doubled: %s: %d in the report, %d expected", k, got, want))
	case got != want:
		c.differs(k, want, got, owned(k), failed)
	}
}

// differs takes a test the report lacks, or has and the commit has not: a shard
// of its that did not pass explains it.
func (c *comparison) differs(k testKey, want, got int, ids []string, failed map[string]bool) {
	n, what := want-got, "missing"
	total := &c.missing
	if want == 0 {
		n, what, total = got, "unexpected", &c.unexpected
	}
	if i := slices.IndexFunc(ids, func(id string) bool { return failed[id] }); i >= 0 {
		c.explained[ids[i]] += n
		return
	}
	*total += n
	where := "no shard of the plan runs it"
	if len(ids) > 0 {
		where = "shard " + strings.Join(ids, ", ") + " passed"
	}
	c.lines = append(c.lines, fmt.Sprintf("%s: %s: %d in the report, %d expected (%s)", what, k, got, want, where))
}

// check compares the merged files of dir with the inventory.
func check(dir, planFile, inventoryFile string) (comparison, error) {
	shards, err := readPlan(planFile)
	if err != nil {
		return comparison{}, err
	}
	inv, err := readInventory(inventoryFile)
	if err != nil {
		return comparison{}, err
	}
	got, err := reported(dir)
	if err != nil {
		return comparison{}, err
	}
	owned := func(k testKey) []string { return owners(shards, inv, k) }
	return compare(inv.expected(), got, owned, notPassed(dir, shards)), nil
}

// runCheck is shardmerge -inventory: 0 when the report holds the commit's tests
// but for what failed shards lack, 1 when not, 2 when it cannot be compared.
func runCheck(stdout io.Writer, dir, planFile, inventoryFile string) (int, error) {
	c, err := check(dir, planFile, inventoryFile)
	if err != nil {
		return 2, err
	}
	for _, line := range c.lines {
		_, _ = fmt.Fprintln(stdout, line)
	}
	unheld := 0
	for _, id := range slices.Sorted(maps.Keys(c.explained)) {
		unheld += c.explained[id]
		_, _ = fmt.Fprintf(stdout, "%d test(s) missing or unexpected in %s, which did not pass\n", c.explained[id], id)
	}
	scope := ""
	if unheld > 0 {
		scope = fmt.Sprintf(" but for %d in shards that did not pass", unheld)
	}
	_, _ = fmt.Fprintf(stdout, "the same tests as the commit%s: %d missing, %d doubled, %d unexpected\n", scope, c.missing, c.doubled, c.unexpected)
	if len(c.lines) > 0 {
		return 1, nil
	}
	return 0, nil
}
