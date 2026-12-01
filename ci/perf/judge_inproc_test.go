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
