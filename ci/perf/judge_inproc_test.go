package perf

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests call ReadLoad and RunJudge in the test process (the tests in
// judge_test.go run the built binary, which the coverage profile of this package
// cannot see), so the judge's paths are measured and each is pinned by what the
// unit's verdict must be.

// writeRows writes a samples file holding one ci/loadsample.sh row per load1 text.
func writeRows(t *testing.T, dir string, load1s ...string) string {
	t.Helper()
	var b strings.Builder
	for _, v := range load1s {
		b.WriteString("2026-11-30T10:00:00Z load1=" + v + " busy=0.0 iowait=0.0\n\n")
	}
	p := filepath.Join(dir, "load-samples-perf.txt")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadLoadTakesTheMaximumOverTheRows(t *testing.T) {
	l, err := ReadLoad(writeRows(t, t.TempDir(), "1.5", "12.00", "3"))
	if err != nil {
		t.Fatal(err)
	}
	if l.Rows != 3 || l.Max != 12 || l.Case() != CaseTrusted {
		t.Fatalf("got %+v case %s, want 3 rows, max 12, trusted (12 is the ceiling, not over it)", l, l.Case())
	}
	l, err = ReadLoad(writeRows(t, t.TempDir(), "12.01"))
	if err != nil || l.Case() != CaseUntrusted {
		t.Fatalf("load1 12.01: %+v, %v, want untrusted", l, err)
	}
}

func TestReadLoadRefusesWhatItCannotReadAsLoad(t *testing.T) {
	dir := t.TempDir()
	badRow := filepath.Join(dir, "bad.txt")
	if err := os.WriteFile(badRow, []byte("2026-11-30T10:00:00Z load1=1 busy=0\nnot a sample\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(empty, []byte("\n  \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"no file named":      "",
		"missing file":       filepath.Join(dir, "absent.txt"),
		"a row without load": badRow,
		"no rows":            empty,
		"a negative load1":   writeRows(t, dir, "-1"),
		"a non-number":       writeRows(t, dir, "abc"),
	} {
		l, err := ReadLoad(path)
		if err == nil {
			t.Errorf("%s: no error, got %+v", name, l)
			continue
		}
		if l.Case() != CaseUnknown {
			t.Errorf("%s: case %s, want unknown", name, l.Case())
		}
	}
}

// judgeIn writes perf.json for metrics, runs RunJudge over it with the given
// samples ("" names none) and returns the exit status, its output and the report it wrote.
func judgeIn(t *testing.T, metrics map[string]float64, samples string) (int, string, Report) {
	t.Helper()
	dir := t.TempDir()
	writePerfJSON(t, dir, metrics)
	args := []string{"-dir", dir}
	if samples != "" {
		args = append(args, "-load", writeRows(t, dir, samples))
	}
	var out, errb bytes.Buffer
	rc := RunJudge(args, &out, &errb)
	return rc, out.String(), readReport(t, dir)
}

func TestRunJudgePassesACleanTrustedRun(t *testing.T) {
	rc, out, r := judgeIn(t, passing(), "6.97")
	if rc != 0 || !r.Passed || r.LoadCase != CaseTrusted || r.MaxLoad1 == nil || *r.MaxLoad1 != 6.97 || r.TimingBreach {
		t.Fatalf("rc %d, report %+v\n%s", rc, r, out)
	}
	if !strings.Contains(out, "perf: pass (load case trusted)") || !strings.Contains(out, "max load1 6.97 over 1 samples, ceiling 12") {
		t.Fatalf("the case line or verdict line is missing:\n%s", out)
	}
}

func TestRunJudgeFailsALatencyBreachUnderTrustedLoadAndRecordsIt(t *testing.T) {
	rc, out, r := judgeIn(t, breach(MetricNowP99Millis, 100000), "6")
	if rc != ExitBudget || r.Passed || !r.TimingBreach || !strings.Contains(out, "under trusted load") || !strings.Contains(out, "perf: FAIL (load case trusted)") {
		t.Fatalf("rc %d, report passed %v timing %v\n%s", rc, r.Passed, r.TimingBreach, out)
	}
}

func TestRunJudgeLetsALatencyBreachUnderUntrustedLoadPass(t *testing.T) {
	rc, out, r := judgeIn(t, breach(MetricNowP99Millis, 100000), "13")
	if rc != 0 || !r.Passed || r.TimingBreach || r.LoadCase != CaseUntrusted || !strings.Contains(out, "advisory: latency") {
		t.Fatalf("rc %d, report %+v\n%s", rc, r, out)
	}
}

func TestRunJudgeFailsWithNoSamplesWhateverTheGatesSay(t *testing.T) {
	rc, out, r := judgeIn(t, passing(), "")
	if rc != 1 || r.Passed || r.LoadCase != CaseUnknown || r.MaxLoad1 != nil || !strings.Contains(out, "load: unknown (max load1 unavailable") {
		t.Fatalf("rc %d, report %+v\n%s", rc, r, out)
	}
}

func TestRunJudgeUsageAndInputErrors(t *testing.T) {
	var out, errb bytes.Buffer
	if rc := RunJudge([]string{"-nope"}, &out, &errb); rc != 2 || !strings.Contains(errb.String(), "usage: judge") {
		t.Fatalf("an unknown flag: rc %d, stderr %q", rc, errb.String())
	}
	errb.Reset()
	if rc := RunJudge([]string{"extra"}, &out, &errb); rc != 2 || !strings.Contains(errb.String(), "usage: judge") {
		t.Fatalf("a stray argument: rc %d, stderr %q", rc, errb.String())
	}
	out.Reset()
	if rc := RunJudge([]string{"-dir", t.TempDir()}, &out, &errb); rc != 1 || !strings.Contains(out.String(), "FAIL no perf.json") {
		t.Fatalf("no perf.json: rc %d\n%s", rc, out.String())
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "perf.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if rc := RunJudge([]string{"-dir", dir}, &out, &errb); rc != 1 || !strings.Contains(out.String(), "is not a perf report") {
		t.Fatalf("a corrupt perf.json: rc %d\n%s", rc, out.String())
	}
}

// judgeEdited writes a passing perf.json, lets edit change the report (as a
// harness that dropped a measurement would), runs RunJudge under the given load
// and returns the status, the output and the report the judge wrote back.
func judgeEdited(t *testing.T, load1 string, edit func(r *Report)) (int, string, Report) {
	t.Helper()
	dir := t.TempDir()
	writePerfJSON(t, dir, passing())
	r := readReport(t, dir)
	edit(&r)
	if err := r.WriteJSON(filepath.Join(dir, "perf.json")); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	rc := RunJudge([]string{"-dir", dir, "-load", writeRows(t, dir, load1)}, &out, &errb)
	return rc, out.String(), readReport(t, dir)
}

func dropCheck(metric string) func(r *Report) {
	return func(r *Report) {
		kept := r.Checks[:0]
		for _, c := range r.Checks {
			if c.Metric != metric {
				kept = append(kept, c)
			}
		}
		r.Checks = kept
		delete(r.Metrics, metric)
	}
}

// A required gate that is absent from a report that otherwise passes fails the
// unit, with a missing-gate line, whatever the load: the absent check is not a
// breach that load could excuse, and it must not become an advisory.
func TestAReportMissingARequiredGateFailsInEveryLoadCase(t *testing.T) {
	for _, g := range Gates {
		for _, load1 := range []string{"6", "13"} {
			rc, out, r := judgeEdited(t, load1, dropCheck(g.Metric))
			if rc == 0 || r.Passed {
				t.Errorf("%s at load1 %s: rc %d passed %v\n%s", g.Metric, load1, rc, r.Passed, out)
			}
			if !strings.Contains(out, "FAIL missing gate "+g.Name) || !strings.Contains(out, "not measured") {
				t.Errorf("%s at load1 %s: no missing-gate diagnostic\n%s", g.Metric, load1, out)
			}
			if r.TimingBreach {
				t.Errorf("%s at load1 %s: a missing gate is not a timing breach", g.Metric, load1)
			}
			for _, c := range r.Checks {
				if c.Advisory {
					t.Errorf("%s at load1 %s: %s became advisory", g.Metric, load1, c.Name)
				}
			}
		}
	}
}

func TestAReportWithNoChecksFailsEvenWhenItClaimsPassed(t *testing.T) {
	rc, out, r := judgeEdited(t, "6", func(r *Report) { r.Checks = nil; r.Passed = true })
	if rc == 0 || r.Passed || strings.Count(out, "FAIL missing gate") != len(Gates) {
		t.Fatalf("rc %d passed %v\n%s", rc, r.Passed, out)
	}
}

func TestACheckThatPassedWithoutAMeasurementIsNotMeasured(t *testing.T) {
	// The check says measured=false but pass=true; and, separately, the check
	// says measured but the metric is gone from the metrics.
	for name, edit := range map[string]func(r *Report){
		"unmeasured pass": func(r *Report) { r.Checks[0].Measured = false; r.Checks[0].Pass = true },
		"no metric":       func(r *Report) { delete(r.Metrics, r.Checks[0].Metric) },
	} {
		rc, out, r := judgeEdited(t, "13", edit)
		if rc == 0 || r.Passed || !strings.Contains(out, "was not measured") || r.Checks[0].Pass || r.Checks[0].Advisory {
			t.Errorf("%s: rc %d passed %v\n%s", name, rc, r.Passed, out)
		}
	}
}

// judgeRaw writes a passing perf.json, lets edit change it as plain JSON (so it
// can hold what a Report cannot, such as a null metric), runs RunJudge under the
// given load and returns the status, the output and the report the judge wrote back.
func judgeRaw(t *testing.T, load1 string, edit func(doc map[string]any)) (int, string, Report) {
	t.Helper()
	dir := t.TempDir()
	writePerfJSON(t, dir, passing())
	path := filepath.Join(dir, "perf.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	edit(doc)
	if b, err = json.Marshal(doc); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	rc := RunJudge([]string{"-dir", dir, "-load", writeRows(t, dir, load1)}, &out, &errb)
	return rc, out.String(), readReport(t, dir)
}

// The loads a missing gate is judged under: trusted, untrusted and far over the ceiling.
var missingGateLoads = []string{"4.25", "13", "18.75"}

// requireMissingGate checks the verdict on a report missing gate g's measurement:
// exit 1 (a hard failure, not 0 and not the timing status 3), passed false, the
// missing-gate line, the gate's check not passed and not advisory, no timing breach.
func requireMissingGate(t *testing.T, what string, g Gate, load1 string, rc int, out string, r Report) {
	t.Helper()
	if rc != 1 || r.Passed || r.TimingBreach {
		t.Errorf("%s, %s at load1 %s: rc %d passed %v timing %v, want 1/false/false\n%s", what, g.Metric, load1, rc, r.Passed, r.TimingBreach, out)
	}
	if !strings.Contains(out, "FAIL missing gate "+g.Name+": ") || !strings.Contains(out, "not measured") {
		t.Errorf("%s, %s at load1 %s: no missing-gate diagnostic\n%s", what, g.Metric, load1, out)
	}
	n := 0
	for _, c := range r.Checks {
		if c.Advisory {
			t.Errorf("%s, %s at load1 %s: %s became advisory", what, g.Metric, load1, c.Name)
		}
		if c.Metric == g.Metric {
			n++
			if c.Pass || c.Measured {
				t.Errorf("%s, %s at load1 %s: its check was written back as %+v", what, g.Metric, load1, c)
			}
		}
	}
	if n != 1 {
		t.Errorf("%s, %s at load1 %s: %d checks for the gate, want 1", what, g.Metric, load1, n)
	}
}

// The review's first probe: the metric is gone but its check still says measured
// and failed. That is a missing measurement, not a breach the load can excuse
// (it passed as advisory at 18.75) or a timing failure (it exited 3 at 4.25).
func TestAMeasuredFailingCheckWithItsMetricGoneIsAMissingGate(t *testing.T) {
	for _, g := range Gates {
		for _, load1 := range missingGateLoads {
			rc, out, r := judgeEdited(t, load1, func(r *Report) {
				delete(r.Metrics, g.Metric)
				for i := range r.Checks {
					if r.Checks[i].Metric == g.Metric {
						r.Checks[i].Measured, r.Checks[i].Pass = true, false
					}
				}
			})
			requireMissingGate(t, "metric removed, check measured and failed", g, load1, rc, out, r)
		}
	}
}

// The review's second probe: a null metric. encoding/json would read it as 0,
// which passes every gate; the judge fails it as missing and does not write a 0 back.
func TestANullMetricIsAMissingGate(t *testing.T) {
	for _, g := range Gates {
		for _, load1 := range missingGateLoads {
			rc, out, r := judgeRaw(t, load1, func(doc map[string]any) { doc["metrics"].(map[string]any)[g.Metric] = nil })
			requireMissingGate(t, "null metric", g, load1, rc, out, r)
			if !strings.Contains(out, g.Metric+" is null") {
				t.Errorf("%s at load1 %s: the diagnostic does not say the metric is null\n%s", g.Metric, load1, out)
			}
			if _, ok := r.Metrics[g.Metric]; ok {
				t.Errorf("%s at load1 %s: the judge wrote a value back for a null metric: %v", g.Metric, load1, r.Metrics[g.Metric])
			}
		}
	}
}

// A case the review did not list: the metric holds a passing number but the
// report's own check says the gate was not measured. The two disagree, so the
// gate has no measurement the judge can stand on.
func TestACheckSayingNotMeasuredBesideAMetricIsAMissingGate(t *testing.T) {
	for _, g := range Gates {
		for _, load1 := range missingGateLoads {
			rc, out, r := judgeEdited(t, load1, func(r *Report) {
				for i := range r.Checks {
					if r.Checks[i].Metric == g.Metric {
						r.Checks[i].Measured, r.Checks[i].Pass = false, false
					}
				}
			})
			requireMissingGate(t, "check not measured beside a metric", g, load1, rc, out, r)
		}
	}
}

// Another case the review did not list: a negative number is no measurement of
// any gate (bytes, milliseconds, requests, clients), and would pass every limit.
func TestANegativeMetricIsAMissingGate(t *testing.T) {
	for _, g := range Gates {
		for _, load1 := range missingGateLoads {
			rc, out, r := judgeRaw(t, load1, func(doc map[string]any) { doc["metrics"].(map[string]any)[g.Metric] = -1 })
			requireMissingGate(t, "negative metric", g, load1, rc, out, r)
		}
	}
}

// Another: the whole metrics object is null, under a report that claims passed
// with every check passing. Each gate fails as missing.
func TestANullMetricsObjectFailsEveryGateAsMissing(t *testing.T) {
	for _, load1 := range missingGateLoads {
		rc, out, r := judgeRaw(t, load1, func(doc map[string]any) { doc["metrics"] = nil; doc["passed"] = true })
		if rc != 1 || r.Passed || strings.Count(out, "FAIL missing gate") != len(Gates) {
			t.Errorf("load1 %s: rc %d passed %v\n%s", load1, rc, r.Passed, out)
		}
	}
}

// The judge's limits are SPEC 14's, not the report's: a check that raised its own
// limit and claims a pass over SPEC's limit still fails, and a report's extra
// check naming no gate is not judged.
func TestTheJudgeRebuildsChecksFromTheGatesNotTheReportsClaims(t *testing.T) {
	rc, out, r := judgeEdited(t, "6", func(r *Report) {
		r.Metrics[MetricIdleRSSBytes] = 50e6
		for i := range r.Checks {
			if r.Checks[i].Metric == MetricIdleRSSBytes {
				r.Checks[i].Limit, r.Checks[i].Value, r.Checks[i].Pass = 1e12, 50e6, true
			}
		}
		r.Checks = append(r.Checks, ReportCheck{Metric: "made_up", Name: "made up", Measured: true, Pass: false})
		r.Passed = true
	})
	if rc != 1 || r.Passed || !strings.Contains(out, "FAIL resource idle RSS") || len(r.Checks) != len(Gates) {
		t.Fatalf("rc %d passed %v, %d checks\n%s", rc, r.Passed, len(r.Checks), out)
	}
	for _, c := range r.Checks {
		if c.Metric == MetricIdleRSSBytes && (c.Limit != 40e6 || c.Pass) {
			t.Fatalf("idle RSS check written back as %+v", c)
		}
	}
}

// The in-process Judge, given a metric no JSON can hold (NaN, infinity), fails
// that gate as missing too.
func TestJudgeFailsANonFiniteMetricAsMissing(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1)} {
		r := NewReport(DefaultConfig(), passing(), t0, t0)
		r.Metrics[MetricSSEMaxMillis] = v
		var out bytes.Buffer
		if Judge(&out, &r, Load{Max: 13, Rows: 2}, nil) || !strings.Contains(out.String(), "FAIL missing gate slowest SSE client") {
			t.Errorf("%v: passed, or no missing-gate line\n%s", v, out.String())
		}
	}
}
