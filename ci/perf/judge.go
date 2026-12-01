package perf

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// LoadCeiling is the load1 above which int21h-ws is oversubscribed (docs/ci.md,
// R6): a sample row over it makes the Perf unit's load untrusted.
const LoadCeiling float64 = 12

// The load cases of a run (the same three as ci/pkgtime's).
const (
	// CaseTrusted: no sample row has a load1 over the ceiling.
	CaseTrusted = "trusted"
	// CaseUntrusted: some sample row has a load1 over the ceiling.
	CaseUntrusted = "untrusted"
	// CaseUnknown: no samples file, or no rows in it.
	CaseUnknown = "unknown"
)

// Kind says what a gate measures, which decides whether the load cases apply.
type Kind string

const (
	// KindResource gates do not depend on contention (idle RSS) and stay hard in
	// every load case.
	KindResource Kind = "resource"
	// KindLatency gates (cold start, the p99s and p95s, the SSE max wait) follow
	// the load cases.
	KindLatency Kind = "latency"
	// KindThroughput gates (errors under the sustained load, SSE clients that did
	// not get the event) follow the load cases.
	KindThroughput Kind = "throughput"
)

// KindOf classifies the gate on metric.
func KindOf(metric string) Kind {
	switch metric {
	case MetricIdleRSSBytes:
		return KindResource
	case MetricLoadErrors, MetricSSEFailed:
		return KindThroughput
	default:
		return KindLatency
	}
}

// Load is what the samples say: the largest load1 and how many rows.
type Load struct {
	Max  float64
	Rows int
}

// Case names the load case of the rows (unknown when there are none).
func (l Load) Case() string {
	switch {
	case l.Rows == 0:
		return CaseUnknown
	case l.Max > LoadCeiling:
		return CaseUntrusted
	default:
		return CaseTrusted
	}
}

// ReadLoad reads the "load1=<n>" field of each row of the samples file written by
// ci/loadsample.sh. A file that is not named, is missing, has no row or has an
// unreadable row is an error: the load is unknown.
func ReadLoad(path string) (Load, error) {
	if path == "" {
		return Load{}, errors.New("no samples file was given (-load)")
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: the samples path is the tool's own command-line argument
	if err != nil {
		return Load{}, fmt.Errorf("no samples file: %w", err)
	}
	return parseRows(path, string(b))
}

// parseRows folds the rows of a samples file into the largest load1 and the count.
func parseRows(path, text string) (Load, error) {
	var l Load
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		v, ok := load1Field(line)
		if !ok {
			return Load{}, fmt.Errorf("%s: row %q has no readable load1", path, line)
		}
		if l.Rows == 0 || v > l.Max {
			l.Max = v
		}
		l.Rows++
	}
	if l.Rows == 0 {
		return l, fmt.Errorf("%s has no rows", path)
	}
	return l, nil
}

func load1Field(line string) (float64, bool) {
	for _, f := range strings.Fields(line) {
		if rest, ok := strings.CutPrefix(f, "load1="); ok {
			v, err := strconv.ParseFloat(rest, 64)
			return v, err == nil && v >= 0
		}
	}
	return 0, false
}

// Judge applies the load case to a report's checks and writes the lines saying
// what it found to w. A gate that was not measured and a breached resource gate
// (idle RSS) fail in every case; a breached latency or throughput gate fails
// under trusted load and is an advisory line under untrusted load; under unknown
// load the run fails whatever the gates say. It returns whether the run passed
// and marks the report: its case, the maximum load1, each advisory check, the
// verdict and whether the failure is a trusted-load budget breach alone
// (TimingBreach, the record ci/cause.sh reads).
func Judge(w io.Writer, r *Report, load Load, loadErr error) bool {
	c := load.Case()
	if loadErr != nil {
		c = CaseUnknown
	}
	r.LoadCase = c
	r.MaxLoad1 = nil
	if loadErr == nil {
		m := load.Max
		r.MaxLoad1 = &m
	}
	loadLine(w, c, load, loadErr)
	passed := loadErr == nil
	budget, other := false, false
	if !requiredGatesPresent(w, r) {
		passed, other = false, true
	}
	for i := range r.Checks {
		switch judgeCheck(w, &r.Checks[i], c, load) {
		case verdictHard:
			passed, other = false, true
		case verdictBudget:
			passed, budget = false, true
		case verdictLoadless:
			passed = false
		}
	}
	r.Passed = passed
	r.TimingBreach = budget && !other
	return passed
}

// requiredGatesPresent checks the report against Gates, SPEC 14's list, not
// against its own checks: a required gate with no check, or whose check says it
// passed with no measurement behind it (not Measured, or its metric absent from
// Metrics), is a gate that was not measured. It fails in every load case, as a
// hard failure, whatever Passed and the other checks say. It rewrites such a
// check as not measured and not passed, and returns false when any gate was missing.
func requiredGatesPresent(w io.Writer, r *Report) bool {
	ok := true
	for _, g := range Gates {
		found := false
		for i := range r.Checks {
			ck := &r.Checks[i]
			if ck.Metric != g.Metric {
				continue
			}
			found = true
			if _, has := r.Metrics[g.Metric]; ck.Pass && (!ck.Measured || !has) {
				ck.Measured, ck.Pass = false, false
				ck.Detail = fmt.Sprintf("%s was not measured (the report claimed a pass with no measurement)", g.Metric)
			}
		}
		if !found {
			ok = false
			_, _ = fmt.Fprintf(w, "FAIL missing gate %s: %s has no check in the report, so it was not measured (a required gate stays hard under every load case)\n", g.Name, g.Metric)
		}
	}
	return ok
}

// loadLine states the load case, once, and for an unknown load says the unit fails.
func loadLine(w io.Writer, c string, load Load, loadErr error) {
	if loadErr != nil {
		_, _ = fmt.Fprintf(w, "load: unknown (max load1 unavailable, no samples, ceiling %s)\n", fmtNumber(LoadCeiling))
		_, _ = fmt.Fprintf(w, "FAIL load unknown: %v, so whether a latency or throughput breach is the harness's or the node's cannot be judged\n", loadErr)
		return
	}
	_, _ = fmt.Fprintf(w, "load: %s (max load1 %s over %d samples, ceiling %s)\n", c, fmtNumber(load.Max), load.Rows, fmtNumber(LoadCeiling))
}

// checkVerdict is what one check does to the unit's verdict.
type checkVerdict int

const (
	verdictPass     checkVerdict = iota // the check passed, or is an advisory line
	verdictHard                         // not measured, or a resource gate breached: fails in every case
	verdictBudget                       // a latency or throughput breach under trusted load
	verdictLoadless                     // a breach under an unknown load
)

// judgeCheck applies load case c to one check, marking it advisory or not and
// writing the line that says what it found.
func judgeCheck(w io.Writer, ck *ReportCheck, c string, load Load) checkVerdict {
	ck.Advisory = false
	kind := KindOf(ck.Metric)
	switch {
	case ck.Pass:
		return verdictPass
	case !ck.Measured:
		_, _ = fmt.Fprintf(w, "FAIL %s %s: %s\n", kind, ck.Name, ck.Detail)
		return verdictHard
	case kind == KindResource:
		_, _ = fmt.Fprintf(w, "FAIL %s %s: %s (a resource gate stays hard under every load case)\n", kind, ck.Name, ck.Detail)
		return verdictHard
	case c == CaseUntrusted:
		ck.Advisory = true
		_, _ = fmt.Fprintf(w, "advisory: %s %s: %s, under load: max load1 %s (not a failure, the node was oversubscribed)\n", kind, ck.Name, ck.Detail, fmtNumber(load.Max))
		return verdictPass
	case c == CaseTrusted:
		_, _ = fmt.Fprintf(w, "FAIL %s %s: %s, under trusted load (max load1 %s)\n", kind, ck.Name, ck.Detail, fmtNumber(load.Max))
		return verdictBudget
	}
	_, _ = fmt.Fprintf(w, "FAIL %s %s: %s\n", kind, ck.Name, ck.Detail)
	return verdictLoadless
}

// ExitBudget is the judge's status for a run that failed on the trusted budget
// verdict alone, written into perf.json first: the one ci/cause.sh reads as a
// timing cause.
const ExitBudget = 3

// RunJudge is the command ci/perf/judge: it reads <dir>/perf.json (the harness's
// measurements), judges them against the load -load names, writes the case, the
// maximum load1 and the verdict back into perf.json and returns the exit status:
// 0 the Perf unit passed, 3 it failed on the trusted budget verdict alone (the
// report's TimingBreach, written into perf.json), 1 any other failure (perf.json
// that cannot be read or written back among them), 2 a usage error. ci/cause.sh
// reads 3 from the Perf unit's outcome (fail:3) as a timing cause, so the
// Jenkinsfile runs the judge through ci/goexec.sh (go run would make it 1).
//
// It runs after ci/loadsample.sh has exited, as a step of its own: the sampler
// writes its closing row when the sampled command ends, so a judge inside that
// command would never see it.
func RunJudge(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("perf-judge", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "ci-results", "the directory holding the harness's perf.json")
	load := fs.String("load", "", "the Perf unit's load samples file (ci/loadsample.sh rows); without rows the load is unknown and the unit fails")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: judge -dir <results dir> -load <load-samples-perf.txt>")
		return 2
	}
	path := filepath.Join(*dir, "perf.json")
	data, err := os.ReadFile(path) //nolint:gosec // G304: the results directory is the tool's own command-line argument
	if err != nil {
		_, _ = fmt.Fprintf(stdout, "FAIL no perf.json: %v, so no gate was measured\n", err)
		return 1
	}
	var r Report
	if err := json.Unmarshal(data, &r); err != nil {
		_, _ = fmt.Fprintf(stdout, "FAIL %s is not a perf report: %v\n", path, err)
		return 1
	}
	l, loadErr := ReadLoad(*load)
	ok := Judge(stdout, &r, l, loadErr)
	if err := r.WriteJSON(path); err != nil {
		_, _ = fmt.Fprintf(stdout, "FAIL perf.json: %v\n", err)
		return 1
	}
	if !ok {
		_, _ = fmt.Fprintf(stdout, "perf: FAIL (load case %s)\n", r.LoadCase)
		if r.TimingBreach {
			return ExitBudget
		}
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "perf: pass (load case %s)\n", r.LoadCase)
	return 0
}
