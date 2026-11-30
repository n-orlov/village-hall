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
// that did not run cannot be shown fast). A budget is a bound, never a target:
// it is only ever lowered.
//
// Whether an overrun fails depends on the load, which -load names: the Suite
// unit's samples file from ci/loadsample.sh, one "load1=<n>" row per sample.
// The tool prints one "load:" line naming the case and the maximum load1 of the
// rows ("max load1 unavailable" when there are none), and the case is one of
// three, against the ceiling of 12:
//
//   - trusted: no row's load1 is over 12. A package over its plain budget fails
//     (exit 1): the node was not oversubscribed, so the time is the package's.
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
// fails. Exit status: 0 pass, 1 a failure, 2 a usage or input error.
//
// Every line it prints is also written to pkgtime.txt beside the junit file:
// ci/cause reads a "FAIL ... under trusted load" line there as a timing cause.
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

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pkgtime", flag.ContinueOnError)
	fs.SetOutput(stderr)
	junit := fs.String("junit", "", "the Suite unit's Go JUnit file")
	budgets := fs.String("budgets", "", "the JSON file of budgets in seconds, by package path")
	load := fs.String("load", "", "the Suite unit's load samples file (ci/loadsample.sh rows); without rows the load is unknown and the check fails")
	race := fs.Bool("race", false, "the budgets are the -race builds', advisory in every load case")
	if err := fs.Parse(args); err != nil || *junit == "" || *budgets == "" || fs.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: pkgtime -junit <junit-go.xml> -budgets <budgets.json> -load <load-samples.txt> [-race]")
		return 2
	}
	limits, err := readBudgets(*budgets)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "pkgtime:", err)
		return 2
	}
	times, err := readTimes(*junit)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "pkgtime:", err)
		return 2
	}
	// The run's lines are also the record ci/cause reads, pkgtime.txt beside the
	// junit file (the unit's ci-results): a "FAIL ... under trusted load" line
	// there is how a timing cause is told from a test one. A record that cannot
	// be written is not a failure of the check.
	if rec, err := os.Create(filepath.Join(filepath.Dir(*junit), "pkgtime.txt")); err == nil {
		defer func() { _ = rec.Close() }()
		stdout = io.MultiWriter(stdout, rec)
	}
	verdict, loadErr := readLoad(*load)
	if loadErr != nil {
		_, _ = fmt.Fprintf(stdout, "load: unknown (max load1 unavailable, no samples, ceiling %g)\n", loadCeiling)
		_, _ = fmt.Fprintf(stdout, "FAIL load unknown: %v, so whether an overrun is the package's or the node's cannot be judged\n", loadErr)
	} else {
		_, _ = fmt.Fprintf(stdout, "load: %s (max load1 %g over %d samples, ceiling %g)\n", verdict.name(), verdict.max, verdict.rows, loadCeiling)
	}
	ok := report(stdout, *junit, limits, times, verdict, *race)
	if loadErr != nil || !ok {
		return 1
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
	var v loadVerdict
	if path == "" {
		return v, errors.New("no samples file was given (-load)")
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: the samples path is the tool's own command-line argument
	if err != nil {
		return v, fmt.Errorf("no samples file: %w", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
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

// report prints one line per budgeted package, in path order, and says whether
// every one passed. A missing testsuite never passes. An overrun fails only for
// a plain budget under trusted load; under untrusted load (or unknown, which
// fails on its own) and under -race it is an advisory line.
func report(stdout io.Writer, junit string, limits map[string]float64, times []suite, v loadVerdict, race bool) bool {
	kind := "budget"
	if race {
		kind = "race budget"
	}
	pkgs := make([]string, 0, len(limits))
	for p := range limits {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)
	allOK := true
	for _, p := range pkgs {
		took, ok := lookup(times, p)
		switch {
		case !ok:
			allOK = false
			_, _ = fmt.Fprintf(stdout, "FAIL %s: no testsuite in %s, so its test time is unknown (budget %g s)\n", p, junit, limits[p])
		case took > limits[p] && !race && v.rows > 0 && !v.untrusted():
			allOK = false
			_, _ = fmt.Fprintf(stdout, "FAIL %s: %g s of test time, over its budget of %g s under trusted load (max load1 %g)\n", p, took, limits[p], v.max)
		case took > limits[p] && v.untrusted():
			_, _ = fmt.Fprintf(stdout, "advisory: over %s under load %g: %s took %g s of test time, over its budget of %g s (not a failure, the node was oversubscribed)\n", kind, v.max, p, took, limits[p])
		case took > limits[p]:
			_, _ = fmt.Fprintf(stdout, "advisory: over %s: %s took %g s of test time, over its budget of %g s (not a failure)\n", kind, p, took, limits[p])
		default:
			_, _ = fmt.Fprintf(stdout, "ok   %s: %g s of test time, within its budget of %g s\n", p, took, limits[p])
		}
	}
	return allOK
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
