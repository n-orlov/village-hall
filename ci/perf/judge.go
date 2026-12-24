package perf

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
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

// Judge applies the load case to a report and writes the lines saying what it
// found to w. It judges SPEC 14's gates (Gates), not the report's own checks: each
// gate's check is rebuilt from the report's metrics against the gate's own limit,
// so a check's claimed pass, value, limit or measured flag decides nothing. A
// required gate whose measurement is missing (no check for it, a check saying it
// was not measured, its metric absent, null or negative) is a missing gate: a hard
// failure in every load case, never an advisory and never a timing breach. A
// breached resource gate (idle RSS) fails in every case; a breached latency or
// throughput gate fails under trusted load and is an advisory line under untrusted
// load; under unknown load the run fails whatever the gates say. It returns
// whether the run passed and marks the report: its case, the maximum load1, its
// checks (one per gate), each advisory check, the verdict and whether the failure
// is a trusted-load budget breach alone (TimingBreach, the record ci/cause.sh reads).
func Judge(w io.Writer, r *Report, load Load, loadErr error) bool {
	c := markLoad(r, load, loadErr)
	loadLine(w, c, load, loadErr)
	passed := loadErr == nil
	budget, other := false, false
	checks := make([]ReportCheck, 0, len(Gates))
	for _, g := range Gates {
		ck, v := judgeGate(w, g, r, c, load)
		switch v {
		case verdictHard:
			passed, other = false, true
		case verdictBudget:
			passed, budget = false, true
		case verdictLoadless:
			passed = false
		}
		checks = append(checks, ck)
	}
	r.Checks = checks
	r.Passed = passed
	r.TimingBreach = budget && !other
	return passed
}

// markLoad records the load case and the maximum load1 on the report (no maximum
// when the load is unknown) and returns the case.
func markLoad(r *Report, load Load, loadErr error) string {
	c := load.Case()
	r.MaxLoad1 = nil
	if loadErr != nil {
		c = CaseUnknown
	} else {
		m := load.Max
		r.MaxLoad1 = &m
	}
	r.LoadCase = c
	return c
}

// judgeGate rebuilds gate g's check and judges it, writing the line that says
// what it found. A gate with no measurement is a hard failure, whatever the load.
func judgeGate(w io.Writer, g Gate, r *Report, c string, load Load) (ReportCheck, checkVerdict) {
	ck, missing := gateCheck(g, r)
	if missing == "" {
		return ck, judgeCheck(w, &ck, c, load)
	}
	_, _ = fmt.Fprintf(w, "FAIL missing gate %s: %s, so it was not measured (a required gate stays hard under every load case)\n", g.Name, missing)
	return ck, verdictHard
}

// gateCheck rebuilds gate g's check from the report's metrics. When the gate's
// measurement is missing it returns the check as not measured and not passed, and
// says why it is missing; otherwise it returns the check judged against g.Max.
func gateCheck(g Gate, r *Report) (ReportCheck, string) {
	missing := missingReason(g, r)
	var ck Check
	if missing == "" {
		ck = judge(g, r.Metrics)
	} else {
		ck = Check{Gate: g, Detail: fmt.Sprintf("%s was not measured: %s", g.Metric, missing)}
	}
	return ReportCheck{Target: g.Target, Name: g.Name, Metric: g.Metric, Unit: g.Unit, Limit: g.Max,
		Measured: ck.Measured, Value: ck.Value, Pass: ck.Pass, Detail: ck.Detail}, missing
}

// missingReason says why gate g has no measurement in the report, or "" when it has one.
func missingReason(g Gate, r *Report) string {
	if why := metricProblem(g, r); why != "" {
		return why
	}
	claimed, unmeasured := checkClaim(g, r.Checks)
	switch {
	case !claimed:
		return g.Metric + " has no check in the report"
	case unmeasured:
		return g.Metric + "'s check in the report says it was not measured"
	}
	return ""
}

// metricProblem says why gate g's metric is not a measurement (null, absent or
// not a possible reading), or "" when it is one.
func metricProblem(g Gate, r *Report) string {
	v, has := r.Metrics[g.Metric]
	switch {
	case r.nullMetrics[g.Metric]:
		return g.Metric + " is null in the report's metrics"
	case !has:
		return g.Metric + " is absent from the report's metrics"
	case impossibleReading(v):
		return fmt.Sprintf("%s is %s in the report's metrics, which no measurement can be", g.Metric, fmtNumber(v))
	}
	return ""
}

// impossibleReading is a value no measurement can be: negative, NaN or infinite.
func impossibleReading(v float64) bool {
	return v < 0 || math.IsNaN(v) || math.IsInf(v, 0)
}

// checkClaim says whether the report holds a check for g's metric and whether any
// such check says the metric was not measured.
func checkClaim(g Gate, checks []ReportCheck) (claimed, unmeasured bool) {
	for _, ck := range checks {
		if ck.Metric == g.Metric {
			claimed = true
			unmeasured = unmeasured || !ck.Measured
		}
	}
	return claimed, unmeasured
}

// decodeReport reads perf.json. encoding/json stores a null metric as 0, which
// would pass every gate whose limit is 0 or more, so it records the metrics that
// are null (Judge fails their gates as missing) and drops them from Metrics.
func decodeReport(data []byte) (Report, error) {
	var r Report
	if err := json.Unmarshal(data, &r); err != nil {
		return r, err
	}
	var raw struct {
		Metrics map[string]json.RawMessage `json:"metrics"`
	}
	_ = json.Unmarshal(data, &raw) // it cannot fail where the Report decode above succeeded
	for k, v := range raw.Metrics {
		if string(bytes.TrimSpace(v)) == "null" {
			if r.nullMetrics == nil {
				r.nullMetrics = map[string]bool{}
			}
			r.nullMetrics[k] = true
			delete(r.Metrics, k)
		}
	}
	return r, nil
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
	verdictHard                         // a missing gate, or a resource gate breached: fails in every case
	verdictBudget                       // a latency or throughput breach under trusted load
	verdictLoadless                     // a breach under an unknown load
)

// judgeCheck applies load case c to one measured check (gateCheck has already
// failed the gates without a measurement), marking it advisory or not and
// writing the line that says what it found.
func judgeCheck(w io.Writer, ck *ReportCheck, c string, load Load) checkVerdict {
	ck.Advisory = false
	kind := KindOf(ck.Metric)
	switch {
	case ck.Pass:
		return verdictPass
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
// verdict alone, written into perf.json first: the one ci/cause.sh reports as
// over its budget.
const ExitBudget = 3

// RunJudge is the command ci/perf/judge. With -run, given once per run in the
// order they ran, it judges one to MaxRuns runs together (judgeRuns, Verdict).
// Without it, it judges one run alone: it reads <dir>/perf.json (the harness's
// measurements), judges them against the load -load names, writes the case, the
// maximum load1 and the verdict back into perf.json and returns the exit status:
// 0 the Perf unit passed, 3 it failed on the trusted budget verdict alone (the
// report's TimingBreach, written into perf.json), 1 any other failure (perf.json
// that cannot be read or written back among them), 2 a usage error. ci/cause.sh
// reads 3 from the Perf unit's outcome (fail:3) as over its budget, so the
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
	var runs runList
	fs.Var(&runs, "run", "<perf.json>,<load samples file> of one run; give it once per run, up to three, in order")
	var opts runOptions
	fs.BoolVar(&opts.final, "final", false, "with -run: no further run can follow, so answer green or red")
	fs.IntVar(&opts.harness, "harness", 0, "with -run: the exit status of the last run's harness")
	if err := fs.Parse(args); err != nil || misused(fs, runs) {
		_, _ = fmt.Fprintln(stderr, "usage: judge -dir <results dir> -load <load-samples-perf.txt>\n       judge -run <perf.json>,<load samples file> [-run ... [-run ...]] [-final] [-harness <status>]")
		return 2
	}
	if len(runs) > 0 {
		return judgeRuns(stdout, runs, opts)
	}
	path := filepath.Join(*dir, "perf.json")
	data, err := os.ReadFile(path) //nolint:gosec // G304: the results directory is the tool's own command-line argument
	if err != nil {
		_, _ = fmt.Fprintf(stdout, "FAIL no perf.json: %v, so no gate was measured\n", err)
		return 1
	}
	r, err := decodeReport(data)
	if err != nil {
		_, _ = fmt.Fprintf(stdout, "FAIL %s is not a perf report: %v\n", path, err)
		return 1
	}
	l, loadErr := ReadLoad(*load)
	ok := Judge(stdout, &r, l, loadErr)
	if err := r.WriteJSON(path); err != nil {
		_, _ = fmt.Fprintf(stdout, "FAIL perf.json: %v\n", err)
		return 1
	}
	return verdictStatus(stdout, &r, ok)
}

// misused says whether the parsed command line holds an argument that is no
// flag, -run beside -dir or -load, or -final or -harness without -run.
func misused(fs *flag.FlagSet, runs runList) bool {
	bad := fs.NArg() != 0
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "dir", "load":
			bad = bad || len(runs) > 0
		case "final", "harness":
			bad = bad || len(runs) == 0
		}
	})
	return bad
}

// verdictStatus writes the verdict line and returns the judge's exit status for it.
func verdictStatus(w io.Writer, r *Report, ok bool) int {
	if ok {
		_, _ = fmt.Fprintf(w, "perf: pass (load case %s)\n", r.LoadCase)
		return 0
	}
	_, _ = fmt.Fprintf(w, "perf: FAIL (load case %s)\n", r.LoadCase)
	if r.TimingBreach {
		return ExitBudget
	}
	return 1
}
