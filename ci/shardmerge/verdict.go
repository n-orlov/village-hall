package main

import (
	"cmp"
	"encoding/json"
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
)

// A second opinion (R6): the failed tests of a shard, run once more on another
// node. -second records what failed beside its selection, the second run leaves
// its results in <dir>/second/<id>, and from the two -verdict writes
// second-opinion-<id>.tsv and the merge reads which tests passed.

// The record of the first run's failures, beside the selection file, whose name
// in the second run's directory is selectedName.
const (
	firstSuffix  = ".first.json"
	selectedName = "selected"
)

const (
	passedOutcome = "passed"
	failedOutcome = "failed again"
)

// passedAgainFile names the shards that failed and then passed on a second node,
// one to a line; there is none without such a shard. ci/qualitycheck's units
// gate reads it: what the first run left is no failure then.
const passedAgainFile = "passed-again.txt"

func writePassedAgain(dir string, outcomes []outcome) error {
	ids := ""
	for _, o := range outcomes {
		if o.problem == "" && status(dir, o.id) == "failed" {
			ids += o.id + "\n"
		}
	}
	if ids == "" {
		return nil
	}
	return os.WriteFile(filepath.Join(dir, passedAgainFile), []byte(ids), 0o644) //nolint:gosec // G306: a report the build publishes
}

func secondDir(dir, id string) string { return filepath.Join(dir, "second", id) }

// firstFailure is a test that failed in the first run of a shard.
type firstFailure struct {
	Group   string  `json:"group"`
	Name    string  `json:"name"`
	Serial  bool    `json:"serial,omitempty"`
	File    string  `json:"file"`
	Seconds float64 `json:"seconds"`
	Message string  `json:"message"`
}

// test is the name the listings give it.
func (f firstFailure) test() string { return f.Group + ": " + f.Name }

type firstRun struct {
	Node     string         `json:"node"`
	Failures []firstFailure `json:"failures"`
}

// writeFirst records the failures of the shard beside the selection that runs
// them again.
func writeFirst(repo, selectFile, node string, s shard, failures []failure, sel selection) error {
	first := firstRun{Node: node}
	for i, f := range failures {
		first.Failures = append(first.Failures, firstFailure{
			Group: f.group, Name: f.name, Serial: f.serial, File: fileOf(repo, s, f, sel, i),
			Seconds: f.seconds, Message: f.message,
		})
	}
	data, err := json.Marshal(first)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(selectFile), 0o750); err != nil {
		return err
	}
	return os.WriteFile(selectFile+firstSuffix, data, 0o644) //nolint:gosec // G306: names of failed tests
}

// fileOf is the file of the i-th failed test, "" when it cannot be told.
func fileOf(repo string, s shard, f failure, sel selection, i int) string {
	switch s.Kind {
	case kindGo:
		return goTestFile(repo, f)
	case kindE2E:
		return "e2e/" + f.group
	}
	// A features selection is a line to each failure, in their order.
	file, _, _ := strings.Cut(sel.lines[i], ":")
	return file
}

var moduleLine = regexp.MustCompile(`(?m)^module\s+(\S+)`)

// goTestFile is the test file of the package that declares the failed test's
// top-level function.
func goTestFile(repo string, f failure) string {
	mod, err := os.ReadFile(filepath.Join(repo, "go.mod")) //nolint:gosec // G304: the checkout's
	found := moduleLine.FindSubmatch(mod)
	if err != nil || found == nil {
		return ""
	}
	dir := strings.TrimPrefix(strings.TrimPrefix(f.group, string(found[1])), "/")
	top, _, _ := strings.Cut(f.name, "/")
	declared := regexp.MustCompile(`(?m)^func ` + regexp.QuoteMeta(top) + `\(`)
	files, _ := filepath.Glob(filepath.Join(repo, dir, "*_test.go")) // a bad pattern finds none
	for _, file := range files {
		data, err := os.ReadFile(file) //nolint:gosec // G304: a test file of the checkout
		if err == nil && declared.Match(data) {
			return filepath.ToSlash(filepath.Join(dir, filepath.Base(file)))
		}
	}
	return ""
}

// again is how a failed test did in the second run.
type again struct {
	firstFailure
	passed  bool
	seconds float64
	message string // of its second failure
}

// opinion is what the second run of a shard found of the first one's failures.
type opinion struct {
	node, second string
	tests        []again
	// passed holds the testcases of the first run that passed in the second,
	// parents of failed Go subtests among them.
	passed map[caseKey]bool
}

// caseKey names a testcase of a report: serial is of the features' second suite.
type caseKey struct {
	group, name string
	serial      bool
}

func (o opinion) allPassed() bool {
	return len(o.tests) > 0 && !slices.ContainsFunc(o.tests, func(a again) bool { return !a.passed })
}

// clears is what the merge leaves out of the first run's report name: the
// failures of the tests that passed again. The `go test` view of a features
// shard is cleared only when all of them did: its names are not the scenarios'.
func (o opinion) clears(id, name string) cleared {
	switch {
	case len(o.tests) == 0:
		return nil
	case strings.HasSuffix(name, "-gotestsum.xml"):
		if !o.allPassed() {
			return nil
		}
		return func(string, string, string) bool { return true }
	}
	serial := name == "junit-"+id+"-serial.xml"
	return func(suite, classname, test string) bool {
		return o.passed[caseKey{group: cmp.Or(classname, suite), name: test, serial: serial}]
	}
}

// secondOpinions are those of the shards that had a second run.
func secondOpinions(dir string, shards []shard) map[string]opinion {
	out := map[string]opinion{}
	for _, s := range shards {
		if o, ok := readOpinion(dir, s); ok {
			out[s.ID] = o
		}
	}
	return out
}

// readOpinion is what the second run of a shard found; false when there was
// none, or it did not end with a report of its tests.
func readOpinion(dir string, s shard) (opinion, bool) {
	from := secondDir(dir, s.ID)
	first, ok := readFirst(from, s.ID)
	if !ok {
		return opinion{}, false
	}
	ran, ok := secondCases(from, s)
	if !ok {
		return opinion{}, false
	}
	o := opinion{node: first.Node, passed: passedOnce(ran)}
	for _, f := range first.Failures {
		o.tests = append(o.tests, again{firstFailure: f})
	}
	if strings.HasPrefix(s.Kind, kindFeatures) {
		o.matchScenarios(ran)
	} else {
		o.matchTests(s.Kind, ran)
	}
	return o, true
}

// readFirst is what the first run left beside the selection, for a second run
// in from that ended; false when it did not.
func readFirst(from, id string) (firstRun, bool) {
	var first firstRun
	data, err := os.ReadFile(filepath.Join(from, selectedName+firstSuffix)) //nolint:gosec // G304: a shard's result in the named directory
	ok := err == nil && json.Unmarshal(data, &first) == nil && status(from, id) != ""
	return first, ok
}

// passedOnce are the testcases the second run held once, and passed.
func passedOnce(ran map[caseKey][]junitCase) map[caseKey]bool {
	passed := map[caseKey]bool{}
	for key, cases := range ran {
		if len(cases) == 1 && cases[0].passed() {
			passed[key] = true
		}
	}
	return passed
}

// secondCases are the testcases of the second run, by name.
func secondCases(from string, s shard) (map[caseKey][]junitCase, bool) {
	out := map[caseKey][]junitCase{}
	add := func(name string, serial bool) bool {
		suites, err := readSuites(from, name)
		for _, suite := range suites {
			for _, c := range suite.Cases {
				k := caseKey{group: cmp.Or(c.Classname, suite.Name), name: c.Name, serial: serial}
				out[k] = append(out[k], c)
			}
		}
		return err == nil
	}
	ok := add("junit-"+s.ID+".xml", false)
	if strings.HasPrefix(s.Kind, kindFeatures) && anyExists(from, []string{"junit-" + s.ID + "-serial.xml"}) {
		ok = add("junit-"+s.ID+"-serial.xml", true) && ok
	}
	return out, ok
}

func (o *opinion) matchTests(kind string, ran map[caseKey][]junitCase) {
	for i := range o.tests {
		t := &o.tests[i]
		cases := ran[caseKey{group: t.Group, name: t.Name}]
		if len(cases) == 1 {
			t.take(cases[0], kind)
		}
	}
}

func (t *again) take(c junitCase, kind string) {
	t.passed, t.seconds = c.passed(), c.seconds()
	if !c.failed() {
		return
	}
	if kind == kindGo {
		t.message = goMessage(c)
	} else {
		t.message = message(c)
	}
}

// matchScenarios pairs the failed scenarios with the second run's: Godog numbers
// the rows of one name it ran, in the order of the file, so the second run's #2
// need not be the first run's. The k-th failed one of a name is the k-th of
// that name the second run ran; with another number of them none is told apart,
// and none passed.
func (o *opinion) matchScenarios(ran map[caseKey][]junitCase) {
	base := func(k caseKey) caseKey {
		k.name = rowSuffix.ReplaceAllString(k.name, "")
		return k
	}
	seen := map[caseKey][]junitCase{}
	for _, key := range inRowOrder(ran) {
		seen[base(key)] = append(seen[base(key)], ran[key]...)
	}
	failed := map[caseKey][]int{}
	for i, t := range o.tests {
		b := base(caseKey{group: t.Group, name: t.Name, serial: t.Serial})
		failed[b] = append(failed[b], i)
	}
	clear(o.passed)
	for key, at := range failed {
		cases := seen[key]
		if len(cases) != len(at) {
			continue
		}
		slices.SortFunc(at, func(a, b int) int { return cmp.Compare(row(o.tests[a].Name), row(o.tests[b].Name)) })
		for i, c := range cases {
			t := &o.tests[at[i]]
			t.take(c, kindFeatures)
			if t.passed {
				o.passed[caseKey{group: t.Group, name: t.Name, serial: t.Serial}] = true
			}
		}
	}
}

// row is the number Godog gave a scenario among those of its name, 0 for one
// alone.
func row(name string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(rowSuffix.FindString(name), " #"))
	return n
}

func inRowOrder(ran map[caseKey][]junitCase) []caseKey {
	keys := make([]caseKey, 0, len(ran))
	for k := range ran {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b caseKey) int {
		return cmp.Or(cmp.Compare(a.group, b.group), cmp.Compare(row(a.name), row(b.name)), cmp.Compare(a.name, b.name))
	})
	return keys
}

// The columns of second-opinion-<id>.tsv.
const opinionHeader = "test\tfile\tfirst node\tsecond node\toutcome\tfirst seconds\tsecond seconds\tfirst failure\n"

func (o opinion) table() string {
	var b strings.Builder
	b.WriteString(opinionHeader)
	for _, t := range o.tests {
		outcome := failedOutcome
		if t.passed {
			outcome = passedOutcome
		}
		fields := []string{t.test(), t.File, o.node, o.second, outcome,
			fmt.Sprintf("%.3f", t.Seconds), fmt.Sprintf("%.3f", t.seconds), t.Message}
		for i := range fields {
			fields[i] = strings.Join(strings.Fields(fields[i]), " ")
		}
		b.WriteString(strings.Join(fields, "\t") + "\n")
	}
	return b.String()
}

// list names what each test did, by test.
func (o opinion) list(stdout io.Writer) {
	for _, t := range o.tests {
		if t.passed {
			_, _ = fmt.Fprintf(stdout, "passed on a second node: %s (failed on %s, passed on %s): %s\n", t.test(), o.node, o.second, t.Message)
			continue
		}
		_, _ = fmt.Fprintf(stdout, "failed again: %s (on %s: %s) (on %s: %s)\n",
			t.test(), o.node, t.Message, o.second, cmp.Or(t.message, "it did not pass"))
	}
}

// freshTable is the table the verdict on shard id writes, without an earlier
// one; it fails when there was no selection to judge.
func freshTable(dir, id string) (string, error) {
	table := filepath.Join(dir, "second-opinion-"+id+".tsv")
	if err := os.Remove(table); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	_, err := os.Stat(filepath.Join(secondDir(dir, id), selectedName+firstSuffix))
	return table, err
}

// verdict is shardmerge -verdict, run on node after the second run of a shard:
// 0 when every failed test passed, 1 when not.
func verdict(stdout io.Writer, dir, planFile, id, node string) (int, error) {
	s, err := planShard(planFile, id)
	if err != nil {
		return 2, err
	}
	table, err := freshTable(dir, id)
	if err != nil {
		return 2, err
	}
	o, ok := readOpinion(dir, s)
	if !ok {
		_, _ = fmt.Fprintf(stdout, "no verdict on shard %s: its second run did not end with a report\n", id)
		return 1, nil
	}
	o.second = node
	if err := os.WriteFile(table, []byte(o.table()), 0o644); err != nil { //nolint:gosec // G306: a report the build publishes
		return 2, err
	}
	o.list(stdout)
	if !o.allPassed() {
		return 1, nil
	}
	return 0, nil
}
