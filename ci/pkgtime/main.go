// Command pkgtime holds a Go package's test time in the Suite unit's JUnit to
// its committed budget, judged by the load the Suite unit ran under (R2, R9 e:
// the slowest packages stay fast).
//
//	go run ./ci/pkgtime -junit ci-results/junit-go.xml -budgets ci/pkgtime/budgets.json -load ci-results/load-samples-suite.txt [-race]
//
// The budgets file maps a package path relative to the module (internal/server)
// to the most seconds its tests may take. Each budgeted package is read from the
// JUnit file as the <testsuite> gotestsum writes for it, whose time attribute is
// the package's test time: a testsuite named after the package, with or without
// the module prefix. A package with no testsuite in the file fails (a package
// that did not run cannot be shown fast), and the tool names the shard of the
// plan (-plan, default ci/shards.json) that runs it. A budget is a bound, never a target:
// it is only ever lowered.
//
// Whether an overrun fails depends on the load, which -load names: the Suite
// unit's samples file from ci/loadsample.sh, one "load1=<n>" row per sample.
// The tool prints one "load:" line naming the case and the maximum load1 of the
// rows ("max load1 unavailable" when there are none), and the case is one of
// three, against the ceiling of 12:
//
//   - trusted: no row's load1 is over 12. A package over its plain budget fails
//     (exit 3): the node was not oversubscribed, so the time is the package's.
//   - untrusted: some row's load1 is over 12. A package over its budget is
//     reported on an "advisory: over budget under load <max load1>" line and
//     does not fail: the time is the node's.
//   - unknown: no samples file, or a file with no rows. The load cannot be
//     judged: the "load:" line says the maximum is unavailable, and the tool
//     fails (exit 1) on a "FAIL load unknown:" line naming why.
//
// The -race budgets (budgets-race.json, the -race builds) are advisory in every
// case, by operator ruling: the detector's slowdown is not the package's. An
// overrun there is reported on an "advisory: over race budget" line and never
// fails. Exit status: 0 pass, 3 a failure on the trusted budget verdict alone
// (plain budget overruns under trusted load, and no missing testsuite and no
// unknown load), 1 any other failure, 2 a usage or input error. ci/cause.sh
// reads 3 from the Quality unit's outcome (fail:3) as over its budget, so the
// Jenkinsfile runs the tool through ci/goexec.sh (go run would make it 1).
//
// Every line it prints is also written to pkgtime.txt beside the junit file:
// ci/cause.sh reads a "FAIL ... under trusted load" line there, beside the
// unit's fail:3, to report the unit as over its budget.
package main

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type suite struct {
	Name string  `xml:"name,attr"`
	Time float64 `xml:"time,attr"`
}

type suites struct {
	Suites []suite `xml:"testsuite"`
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// options are the command line's settings.
type options struct {
	junit, budgets, load, plan string
	race                       bool
}

// parseOptions reads the command line; false is a usage error.
func parseOptions(args []string, stderr io.Writer) (options, bool) {
	var o options
	fs := flag.NewFlagSet("pkgtime", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.junit, "junit", "", "the Suite unit's Go JUnit file")
	fs.StringVar(&o.budgets, "budgets", "", "the JSON file of budgets in seconds, by package path")
	fs.StringVar(&o.load, "load", "", "the Suite unit's load samples file (ci/loadsample.sh rows); without rows the load is unknown and the check fails")
	fs.BoolVar(&o.race, "race", false, "the budgets are the -race builds', advisory in every load case")
	fs.StringVar(&o.plan, "plan", "ci/shards.json", "the shard plan, to name the shard that runs a package with no testsuite")
	if err := fs.Parse(args); err != nil || o.junit == "" || o.budgets == "" || fs.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: pkgtime -junit <junit-go.xml> -budgets <budgets.json> -load <load-samples.txt> [-race] [-plan <shards.json>]")
		return o, false
	}
	return o, true
}

// readInputs reads the budgets and the JUnit file.
func readInputs(o options) (map[string]float64, []suite, error) {
	limits, err := readBudgets(o.budgets)
	if err != nil {
		return nil, nil, err
	}
	times, err := readTimes(o.junit)
	if err != nil {
		return nil, nil, err
	}
	return limits, times, nil
}

// recordTo tees stdout into pkgtime.txt beside the junit file (the unit's
// ci-results), the record ci/cause reads: a "FAIL ... under trusted load" line
// there is how a budget overrun is told from another failure. A record that cannot be
// written is not a failure of the check. The returned func closes it.
func recordTo(stdout io.Writer, junit string) (io.Writer, func()) {
	rec, err := os.Create(filepath.Join(filepath.Dir(junit), "pkgtime.txt"))
	if err != nil {
		return stdout, func() {}
	}
	return io.MultiWriter(stdout, rec), func() { _ = rec.Close() }
}

// loadLine states the load case, once, on every run.
func loadLine(stdout io.Writer, v loadVerdict, loadErr error) {
	if loadErr != nil {
		_, _ = fmt.Fprintf(stdout, "load: unknown (max load1 unavailable, no samples, ceiling %g)\n", loadCeiling)
		_, _ = fmt.Fprintf(stdout, "FAIL load unknown: %v, so whether an overrun is the package's or the node's cannot be judged\n", loadErr)
		return
	}
	_, _ = fmt.Fprintf(stdout, "load: %s (max load1 %g over %d samples, ceiling %g)\n", v.name(), v.max, v.rows, loadCeiling)
}

func run(args []string, stdout, stderr io.Writer) int {
	o, ok := parseOptions(args, stderr)
	if !ok {
		return 2
	}
	limits, times, err := readInputs(o)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "pkgtime:", err)
		return 2
	}
	stdout, closeRecord := recordTo(stdout, o.junit)
	defer closeRecord()
	verdict, loadErr := readLoad(o.load)
	loadLine(stdout, verdict, loadErr)
	f := report(stdout, o.junit, limits, times, verdict, o.race)
	nameShards(stdout, o.plan, limits, times)
	return status(f, loadErr)
}

// nameShards says, for each budgeted package with no testsuite, which shard of
// the plan runs it: the lane that left the input missing. No plan, no line.
func nameShards(stdout io.Writer, path string, limits map[string]float64, times []suite) {
	var plan struct {
		Shards []struct {
			ID      string   `json:"id"`
			Members []string `json:"members"`
		} `json:"shards"`
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: the plan is the tool's own command-line argument
	if err != nil || json.Unmarshal(b, &plan) != nil {
		return
	}
	for _, s := range plan.Shards {
		for _, m := range s.Members {
			pkg := strings.TrimPrefix(m, "./")
			if _, budgeted := limits[pkg]; !budgeted {
				continue
			}
			if _, ran := lookup(times, pkg); !ran {
				_, _ = fmt.Fprintf(stdout, "input missing: %s is run by the lane of shard %s, which failed or was cut off\n", pkg, s.ID)
			}
		}
	}
}

// exitBudget is the status of a run that failed on the trusted budget verdict
// alone, the one ci/cause.sh reports as over its budget.
const exitBudget = 3

// status is the exit status of a run whose packages came to f and whose load
// read failed with loadErr (nil: the load is known).
func status(f failures, loadErr error) int {
	switch {
	case loadErr != nil || f.other:
		return 1
	case f.budget:
		return exitBudget
	}
	return 0
}

// loadCeiling is the load1 above which the node is oversubscribed (docs/ci.md,
// R6): a row over it makes the Suite unit's load untrusted.
const loadCeiling float64 = 12

// loadVerdict is what the samples say: the largest load1 and how many rows.
type loadVerdict struct {
	max  float64
	rows int
}

func (v loadVerdict) untrusted() bool { return v.max > loadCeiling }

func (v loadVerdict) name() string {
	if v.untrusted() {
		return "untrusted"
	}
	return "trusted"
}

// readLoad reads the "load1=<n>" field of each row of the samples file. A file
// that is not named, is missing or has no row is an error: the load is unknown.
func readLoad(path string) (loadVerdict, error) {
	if path == "" {
		return loadVerdict{}, errors.New("no samples file was given (-load)")
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: the samples path is the tool's own command-line argument
	if err != nil {
		return loadVerdict{}, fmt.Errorf("no samples file: %w", err)
	}
	return parseRows(path, string(b))
}

// parseRows folds the rows of a samples file into the largest load1 and the count.
func parseRows(path, text string) (loadVerdict, error) {
	var v loadVerdict
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		val, ok := load1Field(line)
		if !ok {
			return loadVerdict{}, fmt.Errorf("%s: row %q has no readable load1", path, line)
		}
		if v.rows == 0 || val > v.max {
			v.max = val
		}
		v.rows++
	}
	if v.rows == 0 {
		return v, fmt.Errorf("%s has no rows", path)
	}
	return v, nil
}

func load1Field(line string) (float64, bool) {
	for _, f := range strings.Fields(line) {
		if rest, ok := strings.CutPrefix(f, "load1="); ok {
			val, err := strconv.ParseFloat(rest, 64)
			return val, err == nil && val >= 0
		}
	}
	return 0, false
}

// failures are the kinds of failure a run's packages came to: budget, a plain
// budget overrun under trusted load; other, a package with no testsuite.
type failures struct{ budget, other bool }

// report prints one line per budgeted package, in path order, and says which
// kinds of failure they came to. A missing testsuite never passes. An overrun
// fails only for a plain budget under trusted load; under untrusted load (or
// unknown, which fails on its own) and under -race it is an advisory line.
func report(stdout io.Writer, junit string, limits map[string]float64, times []suite, v loadVerdict, race bool) failures {
	pkgs := make([]string, 0, len(limits))
	for p := range limits {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)
	var f failures
	for _, p := range pkgs {
		switch pkgLine(stdout, junit, p, limits[p], times, v, race) {
		case outOverTrusted:
			f.budget = true
		case outMissing:
			f.other = true
		}
	}
	return f
}

// outcome is what one package's test time comes to.
type outcome int

const (
	outWithin       outcome = iota // within its budget
	outMissing                     // no testsuite: the time is unknown
	outOverTrusted                 // a plain budget overrun under trusted load
	outOverLoaded                  // an overrun under untrusted load
	outOverAdvisory                // any other overrun (-race, unknown load)
)

// classify decides the outcome of a package that took took seconds (ok false: it
// has no testsuite) against its limit.
func classify(took, limit float64, ok, race bool, v loadVerdict) outcome {
	switch {
	case !ok:
		return outMissing
	case took <= limit:
		return outWithin
	case !race && v.rows > 0 && !v.untrusted():
		return outOverTrusted
	case v.untrusted():
		return outOverLoaded
	}
	return outOverAdvisory
}

// pkgLine prints the line of package p and returns its outcome (outMissing and
// outOverTrusted fail).
func pkgLine(stdout io.Writer, junit, p string, limit float64, times []suite, v loadVerdict, race bool) outcome {
	took, ok := lookup(times, p)
	kind := "budget"
	if race {
		kind = "race budget"
	}
	out := classify(took, limit, ok, race, v)
	switch out {
	case outMissing:
		_, _ = fmt.Fprintf(stdout, "FAIL %s: no testsuite in %s, so its test time is unknown (budget %g s)\n", p, junit, limit)
	case outOverTrusted:
		_, _ = fmt.Fprintf(stdout, "FAIL %s: %g s of test time, over its budget of %g s under trusted load (max load1 %g)\n", p, took, limit, v.max)
	case outOverLoaded:
		_, _ = fmt.Fprintf(stdout, "advisory: over %s under load %g: %s took %g s of test time, over its budget of %g s (not a failure, the node was oversubscribed)\n", kind, v.max, p, took, limit)
	case outOverAdvisory:
		_, _ = fmt.Fprintf(stdout, "advisory: over %s: %s took %g s of test time, over its budget of %g s (not a failure)\n", kind, p, took, limit)
	default:
		_, _ = fmt.Fprintf(stdout, "ok   %s: %g s of test time, within its budget of %g s\n", p, took, limit)
	}
	return out
}

func readBudgets(path string) (map[string]float64, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: the budgets path is the tool's own command-line argument
	if err != nil {
		return nil, err
	}
	var limits map[string]float64
	if err := json.Unmarshal(b, &limits); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(limits) == 0 {
		return nil, fmt.Errorf("%s: no budget", path)
	}
	for p, v := range limits {
		if v <= 0 {
			return nil, fmt.Errorf("%s: the budget of %s is %g, want above zero", path, p, v)
		}
	}
	return limits, nil
}

func readTimes(path string) ([]suite, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: the JUnit path is the tool's own command-line argument
	if err != nil {
		return nil, err
	}
	var doc suites
	if err := xml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return doc.Suites, nil
}

// lookup is the test time of pkg: the testsuite named pkg or ending in /pkg.
func lookup(all []suite, pkg string) (float64, bool) {
	for _, s := range all {
		if s.Name == pkg || strings.HasSuffix(s.Name, "/"+pkg) {
			return s.Time, true
		}
	}
	return 0, false
}
