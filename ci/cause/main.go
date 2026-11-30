// Command cause derives the one cause of a failed Jenkins build from the
// records its units already write, for the build description (SPEC §15.4,
// docs/ci.md):
//
//	go run ./ci/cause -dir ci-results
//
// It prints one line, "cause: <test|timing|flaky|infra>", and nothing when no
// record names a cause. The four causes, tried in this order so the one a
// person can act on first wins:
//
//   - test: a unit's command failed. A row of distributed/timing.md whose unit
//     ended "fail" and whose last attempt's outcome is fail:<status> or
//     fail:timeout, except a failure the timing records explain.
//   - timing: a pkgtime or perf budget gate failed under trusted load. The
//     Quality unit failed on its command, quality-gates-rc.txt (written beside
//     the gates' own results) says the gates passed, and pkgtime.txt holds a
//     "FAIL ... under trusted load" line; or the Perf unit failed on its
//     command and perf.json (written by ci/perf/judge) says passed false under
//     the trusted load case on measured latency or throughput breaches alone
//     (a gate with no measurement, or a breached idle RSS, is a test cause).
//   - flaky: ci/flakygate.sh fires: a flaky-*.txt or leg-divergence.txt with a
//     line in it.
//   - infra: a unit ended "fail" with three attempts whose outcome is infra:*.
//
// Exit status: 0 (a cause or none), 2 a usage error.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/n-orlov/village-hall/ci/perf"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("cause", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "ci-results", "the build's results directory (the units' stashes unstashed into one)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: cause -dir <results dir>")
		return 2
	}
	if c := Derive(*dir); c != "" {
		_, _ = fmt.Fprintf(stdout, "cause: %s\n", c)
	}
	return 0
}

// unit is one unit of timing.md: its result and its attempts' outcomes.
type unit struct {
	result   string
	outcomes []string
}

// Derive returns the one cause the records in dir name, or "".
func Derive(dir string) string {
	units := readTiming(filepath.Join(dir, "distributed", "timing.md"))
	timing := timingUnits(dir)
	var infra, slow bool
	for name, u := range units {
		if u.result != "fail" || len(u.outcomes) == 0 {
			continue
		}
		if strings.HasPrefix(u.outcomes[len(u.outcomes)-1], "fail") {
			if !timing[name] {
				return "test"
			}
			slow = true
			continue
		}
		infras := 0
		for _, o := range u.outcomes {
			if strings.HasPrefix(o, "infra") {
				infras++
			}
		}
		if infras >= 3 {
			infra = true
		}
	}
	if slow {
		return "timing"
	}
	if flakyFired(dir) {
		return "flaky"
	}
	if infra {
		return "infra"
	}
	return ""
}

// readTiming reads the rows of timing.md: | unit | result | attempt | node |
// queue (min) | run (min) | outcome |.
func readTiming(path string) map[string]*unit {
	units := map[string]*unit{}
	b, err := os.ReadFile(path) //nolint:gosec // G304: the results directory is the tool's own command-line argument
	if err != nil {
		return units
	}
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 9 {
			continue
		}
		name, result, outcome := strings.TrimSpace(cells[1]), strings.TrimSpace(cells[2]), strings.TrimSpace(cells[7])
		if name == "unit" || strings.Trim(name, "-") == "" {
			continue
		}
		u := units[name]
		if u == nil {
			u = &unit{}
			units[name] = u
		}
		u.result = result
		u.outcomes = append(u.outcomes, outcome)
	}
	return units
}

// timingUnits names the units whose failure the budget gates explain.
func timingUnits(dir string) map[string]bool {
	out := map[string]bool{}
	if pkgtimeTrustedFail(dir) && gatesPassed(dir) {
		out["Quality"] = true
	}
	if perfTrustedFail(dir) {
		out["Perf"] = true
	}
	return out
}

func pkgtimeTrustedFail(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "pkgtime.txt")) //nolint:gosec // G304: see readTiming
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "FAIL ") && strings.Contains(line, "under trusted load") {
			return true
		}
	}
	return false
}

// gatesPassed: ci/quality.sh's status the Quality unit recorded, 0. A file
// that is missing leaves the failure to the gates (a test cause).
func gatesPassed(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "quality-gates-rc.txt")) //nolint:gosec // G304: see readTiming
	return err == nil && strings.TrimSpace(string(b)) == "0"
}

// perfTrustedFail: ci/perf/judge failed the Perf unit under trusted load on
// budget breaches alone: at least one latency or throughput check that was
// measured, missed its limit and is not advisory, and no other failed check. A
// gate the harness could not measure ("no measurement", measured false) or a
// breached idle RSS (hard in every load case) is the unit's own failure, a test
// cause.
func perfTrustedFail(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "perf.json")) //nolint:gosec // G304: see readTiming
	if err != nil {
		return false
	}
	var r perf.Report
	if json.Unmarshal(b, &r) != nil || r.Passed || r.LoadCase != perf.CaseTrusted {
		return false
	}
	breach := false
	for _, ck := range r.Checks {
		switch {
		case ck.Pass || ck.Advisory:
		case !ck.Measured || perf.KindOf(ck.Metric) == perf.KindResource:
			return false
		default:
			breach = true
		}
	}
	return breach
}

// flakyFired is ci/flakygate.sh's own condition.
func flakyFired(dir string) bool {
	lists, _ := filepath.Glob(filepath.Join(dir, "flaky-*.txt"))
	lists = append(lists, filepath.Join(dir, "leg-divergence.txt"))
	for _, l := range lists {
		if b, err := os.ReadFile(l); err == nil && strings.TrimSpace(string(b)) != "" { //nolint:gosec // G304: see readTiming
			return true
		}
	}
	return false
}
