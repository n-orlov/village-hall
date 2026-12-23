// Command shardmerge turns the results the shards of ci/shards.json left in one
// directory into the files the quality gates and the build report read, and
// says how many shards passed (docs/ci.md "Merging the shards' results"):
//
//	go run ./ci/shardmerge -dir ci-results [-plan ci/shards.json]
//
// ci/shard-merge.sh runs it, then ci/legcompare on the two database legs.
//
// It exits 0 when every shard of the plan passed, 1 when one did not, and 2
// when the results could not be merged.
//
// With -inventory it merges nothing: it compares the merged files of the
// directory with the tests of the build's commit (check.go).
//
// With -second <shard id> -select <file> it merges nothing: it decides on a
// second opinion for a failed shard and writes the failed tests, as
// `ci/shard.sh --only <file>` runs them, to the file (second.go).
//
// With -alone or -learn it writes what ci/go-test-alone.sh runs the failed parents
// of a go shard with (the package alone).
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/n-orlov/village-hall/ci/shardmerge/alone"
)

// The kinds of the plan's shards. A features kind ends in its database leg.
const (
	kindGo       = "go"
	kindFeatures = "features-"
	kindSQLite   = kindFeatures + "sqlite"
	kindPostgres = kindFeatures + "postgres"
	kindE2E      = "e2e"
)

type shard struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Members []string `json:"members"`
	// Tests and Rest are of a part of a split spec file: the titles it runs, or
	// every one no other part lists.
	Tests []string `json:"tests"`
	Rest  bool     `json:"rest"`
}

type plan struct {
	Shards []shard `json:"shards"`
}

// outcome is what the merge found of one shard: why it did not pass, or "".
type outcome struct {
	id, problem string
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// options are the command's flags; what each is for is in parseOptions.
type options struct {
	dir, plan, inventory, second, parents, selected, repo, overlay, learn string
	args                                                                  []string
}

func parseOptions(args []string, stderr io.Writer) (options, error) {
	var o options
	flags := flag.NewFlagSet("shardmerge", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&o.dir, "dir", "", "the directory holding every shard's results")
	flags.StringVar(&o.plan, "plan", "ci/shards.json", "the shard plan")
	flags.StringVar(&o.inventory, "inventory", "", "compare the merged files with this inventory (ci/testinventory) instead of merging")
	flags.StringVar(&o.second, "second", "", "decide on a second opinion for this shard instead of merging")
	flags.StringVar(&o.parents, "alone", "", "write the parents of this go shard to judge alone instead of merging (ci/shard.sh)")
	flags.StringVar(&o.selected, "select", "", "the file -second or -alone writes the tests to run again to")
	flags.StringVar(&o.repo, "repo", ".", "the checkout -second and -alone read the source of")
	flags.StringVar(&o.overlay, "overlay", "", "the overlay of ci/go-test-names.sh that -alone adds to")
	flags.StringVar(&o.learn, "learn", "", "write the overlay of -alone for one package again, with the failures noted in this file (ci/go-test-alone.sh)")
	err := flags.Parse(args)
	o.args = flags.Args()
	if err == nil && !o.fits() {
		err = errors.New("these flags do not go together")
	}
	return o, err
}

// fits: the flags are those of one use of the command.
func (o options) fits() bool {
	if o.learn != "" {
		return o.overlay != "" && o.dir+o.second+o.parents+o.selected == "" && len(o.args) == 3
	}
	return !slices.Contains([]bool{
		o.dir != "",
		len(o.args) == 0,
		(o.second+o.parents == "") == (o.selected == ""),
		o.second == "" || o.parents == "",
		(o.parents == "") == (o.overlay == ""),
	}, false)
}

func run(args []string, stdout, stderr io.Writer) int {
	o, err := parseOptions(args, stderr)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "usage: shardmerge -dir <results dir> [-plan <shards.json>] [-inventory <file> | -second <shard id> -select <file> [-repo <dir>] | -alone <shard id> -select <file> -overlay <overlay.json> [-repo <dir>]] | shardmerge -overlay <overlay.json> [-repo <dir>] -learn <file> <overlay to write> <package> <parent>")
		return 2
	}
	code, err := o.do(stdout)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "shardmerge:", err)
		return 2
	}
	return code
}

// do gives the exit code when it could be done.
func (o options) do(stdout io.Writer) (int, error) {
	switch {
	case o.learn != "":
		return 0, alone.Learn(o.repo, o.overlay, o.learn, o.args[0], o.args[1], o.args[2])
	case o.second != "":
		return 0, second(stdout, o.repo, o.dir, o.plan, o.second, o.selected)
	case o.parents != "":
		return 0, writeParents(o.repo, o.dir, o.parents, o.selected, o.overlay)
	case o.inventory != "":
		return runCheck(stdout, o.dir, o.plan, o.inventory)
	}
	outcomes, err := merge(o.dir, o.plan)
	if err != nil {
		return 2, err
	}
	return summarise(stdout, o.dir, outcomes), nil
}

// merge writes the merged files into dir and gives each shard's outcome.
func merge(dir, planFile string) ([]outcome, error) {
	shards, err := readPlan(planFile)
	if err != nil {
		return nil, err
	}
	unreadable, err := writeMerged(dir, shards)
	if err != nil {
		return nil, err
	}
	outcomes := make([]outcome, len(shards))
	for i, s := range shards {
		outcomes[i] = outcome{s.ID, problemOf(dir, s, unreadable[s.ID])}
	}
	return outcomes, nil
}

// writeMerged replaces dir's merged files with those of the shards' results.
// unreadable is mergeJUnit's.
func writeMerged(dir string, shards []shard) (map[string]string, error) {
	if err := removeMerged(dir); err != nil {
		return nil, err
	}
	reports, unreadable := mergeJUnit(dir, shards)
	if err := reports.write(dir); err != nil {
		return nil, err
	}
	if err := mergeCoverage(dir, shards); err != nil {
		return nil, err
	}
	return unreadable, mergeAllure(dir, shards)
}

func readPlan(path string) ([]shard, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the plan is the tool's own command-line argument
	if err != nil {
		return nil, err
	}
	var p plan
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(p.Shards) == 0 {
		return nil, fmt.Errorf("%s: no shard in it", path)
	}
	for _, s := range p.Shards {
		if !knownKind(s.Kind) {
			return nil, fmt.Errorf("%s: shard %s is of the unknown kind %q", path, s.ID, s.Kind)
		}
	}
	return p.Shards, nil
}

func knownKind(kind string) bool {
	switch kind {
	case kindGo, kindSQLite, kindPostgres, kindE2E:
		return true
	}
	return false
}

// removeMerged removes what an earlier merge wrote, so that a shard whose
// results are gone leaves nothing behind.
func removeMerged(dir string) error {
	names := []string{
		goReport, goMerged,
		sqliteMerged, postgresMerged,
		sqliteGotestsum, postgresGotestsum,
		e2eReport,
		unitProfile, featuresProfile, mergedProfile, coverageSummary,
		allureDir,
	}
	for _, name := range names {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// status is what ci/shard.sh wrote when it ended: green, failed, or "" for a
// shard that never ended.
func status(dir, id string) string {
	data, err := os.ReadFile(filepath.Join(dir, "status-"+id+".txt")) //nolint:gosec // G304: a shard's result in the named directory
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// problemOf says why a shard did not pass, "" when it did. A shard passed only
// when it said so itself and left the results the merge needs.
func problemOf(dir string, s shard, unreadable string) string {
	hasJUnit := anyExists(dir, junitNames(s))
	switch status(dir, s.ID) {
	case "green":
		return lacking(dir, s, hasJUnit, unreadable)
	case "":
		if !hasJUnit {
			return "no results"
		}
		return "no verdict: it did not end"
	}
	return "failed"
}

// lacking is what a shard that called itself green did not deliver.
func lacking(dir string, s shard, hasJUnit bool, unreadable string) string {
	switch {
	case !hasJUnit:
		return "green, but its JUnit file is missing"
	case unreadable != "":
		return "green, but " + unreadable
	case s.Kind != kindE2E && !hasCounters(dir, s.ID):
		return "green, but it left no coverage data"
	}
	return ""
}

// junitNames are the files that can hold a shard's tests.
func junitNames(s shard) []string {
	names := []string{"junit-" + s.ID + ".xml"}
	switch {
	case strings.HasPrefix(s.Kind, kindFeatures):
		names = append(names, "junit-"+s.ID+"-gotestsum.xml")
	case s.Kind == kindE2E:
		names = append(names, "junit-"+s.ID+"-partial.xml")
	}
	return names
}

func anyExists(dir string, names []string) bool {
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

// summarise names every shard that did not pass and prints the count. The
// Vitest lane is not a shard of the plan: it is named when it left no result,
// and not counted.
func summarise(stdout io.Writer, dir string, outcomes []outcome) int {
	passed := 0
	for _, o := range outcomes {
		if o.problem == "" {
			passed++
			continue
		}
		_, _ = fmt.Fprintf(stdout, "shard %s did not pass: %s\n", o.id, o.problem)
	}
	if !anyExists(dir, []string{"junit-vitest.xml"}) {
		_, _ = fmt.Fprintln(stdout, "the Vitest lane left no results")
	}
	_, _ = fmt.Fprintf(stdout, "%d/%d shards passed\n", passed, len(outcomes))
	if passed != len(outcomes) {
		return 1
	}
	return 0
}
