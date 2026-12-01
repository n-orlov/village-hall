package perf

import (
	"bytes"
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
