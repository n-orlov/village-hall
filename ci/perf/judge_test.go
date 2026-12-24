package perf

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The Perf unit's verdict is the judge's, run after ci/loadsample.sh has exited.
// These tests drive it the way the Jenkinsfile does: the sampler runs a command
// over a fake procdir (load1 12 at the first row; the command sets 13 just
// before it exits, so 13 is only in the closing row the sampler writes after the
// command has ended), then the judge binary reads the samples and perf.json.

const judgeRoot = "../.."

var (
	judgeBuild sync.Once
	judgeBin   string
	judgeErr   error
)

// judgeBinary builds ci/perf/judge once for the package's tests.
func judgeBinary(t *testing.T) string {
	t.Helper()
	judgeBuild.Do(func() {
		dir, err := os.MkdirTemp("", "perf-judge-bin")
		if err != nil {
			judgeErr = err
			return
		}
		judgeBin = filepath.Join(dir, "judge")
		out, err := exec.Command("go", "build", "-o", judgeBin, "./judge").CombinedOutput()
		if err != nil {
			judgeErr = &buildError{string(out), err}
		}
	})
	if judgeErr != nil {
		t.Fatalf("building ci/perf/judge: %v", judgeErr)
	}
	return judgeBin
}

type buildError struct {
	out string
	err error
}

func (e *buildError) Error() string { return e.err.Error() + ": " + e.out }

// fakeProc writes a procdir whose loadavg says load1 and whose stat is readable.
func fakeProc(t *testing.T, load1 string) string {
	t.Helper()
	proc := t.TempDir()
	if err := os.WriteFile(filepath.Join(proc, "stat"), []byte("cpu  100 0 100 100 0 0 0 0 0 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setLoad(t, proc, load1)
	return proc
}

func setLoad(t *testing.T, proc, load1 string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(proc, "loadavg"), []byte(load1+" 0.00 0.00 1/1 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// writePerfJSON writes the harness's perf.json for metrics into dir.
func writePerfJSON(t *testing.T, dir string, metrics map[string]float64) {
	t.Helper()
	if err := NewReport(DefaultConfig(), metrics, t0, t0).WriteJSON(filepath.Join(dir, "perf.json")); err != nil {
		t.Fatal(err)
	}
}

func breach(metric string, v float64) map[string]float64 {
	m := passing()
	m[metric] = v
	return m
}

// sample runs ci/loadsample.sh over proc into samples around script (sh -c), with a
// one-row interval so that only the first and the closing row exist. It returns
// the sampler's exit status, which is the command's.
func sample(t *testing.T, proc, samples, script string) int {
	t.Helper()
	cmd := exec.Command("sh", filepath.Join(judgeRoot, "ci", "loadsample.sh"), "-i", "1000", "-w", "0", "-n", "0", "-p", proc, samples, "--", "sh", "-c", script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode()
		}
		t.Fatalf("sampler: %v\n%s", err, out)
	}
	return 0
}

// runJudgeCmd runs the judge binary over dir and samples and returns its exit status and output.
func runJudgeCmd(t *testing.T, dir, samples string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	cmd := exec.Command(judgeBinary(t), "-dir", dir, "-load", samples)
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err == nil {
		return 0, out.String()
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("judge: %v", err)
	}
	return ee.ExitCode(), out.String()
}

// rows12then13 runs the sampler so that load1 is 12 at the first row and 13 only in
// the closing row, then judges: the Jenkinsfile's order, the judge after the sampler.
func rows12then13(t *testing.T, metrics map[string]float64) (int, string, string) {
	t.Helper()
	dir := t.TempDir()
	writePerfJSON(t, dir, metrics)
	proc := fakeProc(t, "12.00")
	samples := filepath.Join(dir, "load-samples-perf.txt")
	if rc := sample(t, proc, samples, "echo '13.00 0.00 0.00 1/1 1' > '"+filepath.Join(proc, "loadavg")+"'"); rc != 0 {
		t.Fatalf("sampled command exit %d", rc)
	}
	rc, out := runJudgeCmd(t, dir, samples)
	return rc, out, dir
}

// rows12 runs the sampler with load1 at 12 throughout, then judges.
func rows12(t *testing.T, metrics map[string]float64) (int, string, string) {
	t.Helper()
	dir := t.TempDir()
	writePerfJSON(t, dir, metrics)
	proc := fakeProc(t, "12.00")
	samples := filepath.Join(dir, "load-samples-perf.txt")
	if rc := sample(t, proc, samples, "true"); rc != 0 {
		t.Fatalf("sampled command exit %d", rc)
	}
	rc, out := runJudgeCmd(t, dir, samples)
	return rc, out, dir
}

func readReport(t *testing.T, dir string) Report {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "perf.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r Report
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func wantCase(t *testing.T, dir, wantCase string, wantMax float64) {
	t.Helper()
	r := readReport(t, dir)
	if r.LoadCase != wantCase || r.MaxLoad1 == nil || *r.MaxLoad1 != wantMax {
		got := "nil"
		if r.MaxLoad1 != nil {
			got = fmtNumber(*r.MaxLoad1)
		}
		t.Fatalf("perf.json records case %q max load1 %s, want %q %s", r.LoadCase, got, wantCase, fmtNumber(wantMax))
	}
}

func TestUntrustedLatencyBreachIsAdvisory(t *testing.T) {
	rc, out, dir := rows12then13(t, breach(MetricNowP99Millis, 116))
	if rc != 0 {
		t.Fatalf("exit %d, want 0 (the closing row's load1 13 makes the load untrusted):\n%s", rc, out)
	}
	if !strings.Contains(out, "advisory:") || !strings.Contains(out, "max load1 13") || !strings.Contains(out, "GET /api/v1/now p99") {
		t.Fatalf("no advisory line naming the gate and max load1 13:\n%s", out)
	}
	wantCase(t, dir, CaseUntrusted, 13)
}

func TestUntrustedThroughputBreachIsAdvisory(t *testing.T) {
	rc, out, dir := rows12then13(t, breach(MetricLoadErrors, 451))
	if rc != 0 {
		t.Fatalf("exit %d, want 0 (the closing row's load1 13 makes the load untrusted):\n%s", rc, out)
	}
	if !strings.Contains(out, "advisory:") || !strings.Contains(out, "max load1 13") || !strings.Contains(out, "errors under the sustained mixed load") {
		t.Fatalf("no advisory line naming the gate and max load1 13:\n%s", out)
	}
	wantCase(t, dir, CaseUntrusted, 13)
}

func TestTrustedLatencyBreachFails(t *testing.T) {
	rc, out, dir := rows12(t, breach(MetricNowP99Millis, 116))
	if rc == 0 {
		t.Fatalf("exit 0 under trusted load with a latency breach:\n%s", out)
	}
	if !strings.Contains(out, "FAIL") || !strings.Contains(out, "trusted load") {
		t.Fatalf("no FAIL line naming the trusted load:\n%s", out)
	}
	wantCase(t, dir, CaseTrusted, 12)
}

func TestTrustedThroughputBreachFails(t *testing.T) {
	rc, out, dir := rows12(t, breach(MetricLoadErrors, 451))
	if rc == 0 {
		t.Fatalf("exit 0 under trusted load with a throughput breach:\n%s", out)
	}
	if !strings.Contains(out, "FAIL") {
		t.Fatalf("no FAIL line:\n%s", out)
	}
	wantCase(t, dir, CaseTrusted, 12)
}

func TestTrustedCleanRunPasses(t *testing.T) {
	rc, out, dir := rows12(t, passing())
	if rc != 0 {
		t.Fatalf("exit %d for a run with no breach:\n%s", rc, out)
	}
	wantCase(t, dir, CaseTrusted, 12)
	if r := readReport(t, dir); !r.Passed {
		t.Fatal("perf.json passed=false for a passing run")
	}
}

// A judge inside the sampled command runs before the sampler's closing row, so it
// sees only the first row (12): the untrusted run is judged trusted and fails.
// That is why the Jenkinsfile runs the judge as a step after the sampler exits.
func TestJudgeInsideTheSampledCommandMissesTheClosingRow(t *testing.T) {
	dir := t.TempDir()
	writePerfJSON(t, dir, breach(MetricNowP99Millis, 116))
	proc := fakeProc(t, "12.00")
	samples := filepath.Join(dir, "load-samples-perf.txt")
	script := "echo '13.00 0.00 0.00 1/1 1' > '" + filepath.Join(proc, "loadavg") + "'; '" + judgeBinary(t) + "' -dir '" + dir + "' -load '" + samples + "'"
	if rc := sample(t, proc, samples, script); rc == 0 {
		t.Fatal("a judge inside the sampled command passed the untrusted run: it saw the closing row")
	}
	wantCase(t, dir, CaseTrusted, 12)
}

func TestMissingSamplesFileIsTheUnknownCase(t *testing.T) {
	dir := t.TempDir()
	writePerfJSON(t, dir, passing())
	rc, out := runJudgeCmd(t, dir, filepath.Join(dir, "no-such-samples.txt"))
	if rc == 0 {
		t.Fatalf("exit 0 with no samples file:\n%s", out)
	}
	if !strings.Contains(out, "load: unknown (max load1 unavailable") || !strings.Contains(out, "FAIL load unknown:") {
		t.Fatalf("no unknown-case message:\n%s", out)
	}
	if r := readReport(t, dir); r.LoadCase != CaseUnknown || r.MaxLoad1 != nil || r.Passed {
		t.Fatalf("perf.json = case %q max %v passed %v", r.LoadCase, r.MaxLoad1, r.Passed)
	}
}

func TestEmptySamplesFileIsTheUnknownCase(t *testing.T) {
	dir := t.TempDir()
	writePerfJSON(t, dir, breach(MetricNowP99Millis, 116))
	samples := filepath.Join(dir, "load-samples-perf.txt")
	if err := os.WriteFile(samples, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rc, out := runJudgeCmd(t, dir, samples)
	if rc == 0 {
		t.Fatalf("exit 0 with an empty samples file:\n%s", out)
	}
	if !strings.Contains(out, "load: unknown (max load1 unavailable") || !strings.Contains(out, "FAIL load unknown:") {
		t.Fatalf("no unknown-case message:\n%s", out)
	}
}

func TestIdleRSSBreachStaysHardUnderUntrustedLoad(t *testing.T) {
	rc, out, dir := rows12then13(t, breach(MetricIdleRSSBytes, 41e6))
	if rc == 0 {
		t.Fatalf("exit 0 for an idle RSS breach under untrusted load:\n%s", out)
	}
	if !strings.Contains(out, "FAIL resource idle RSS") {
		t.Fatalf("no FAIL line for idle RSS:\n%s", out)
	}
	wantCase(t, dir, CaseUntrusted, 13)
}

func TestAnUnmeasuredGateFailsUnderUntrustedLoad(t *testing.T) {
	m := passing()
	delete(m, MetricSSEMaxMillis)
	rc, out, _ := rows12then13(t, m)
	if rc == 0 {
		t.Fatalf("exit 0 with a gate that was not measured:\n%s", out)
	}
	if !strings.Contains(out, "was not measured") {
		t.Fatalf("no line for the unmeasured gate:\n%s", out)
	}
}

func TestEveryGateIsOneOfTheThreeKinds(t *testing.T) {
	want := map[string]Kind{
		MetricIdleRSSBytes: KindResource, MetricColdEmptyMillis: KindLatency, MetricColdSeededMillis: KindLatency,
		MetricNowP99Millis: KindLatency, MetricAttentionP99: KindLatency, MetricRenewP99Millis: KindLatency,
		MetricLoadErrors: KindThroughput, MetricSSEFailed: KindThroughput, MetricSSEMaxMillis: KindLatency,
		MetricCLINowP95: KindLatency, MetricCLIVersionP95: KindLatency,
	}
	for _, g := range Gates {
		if got := KindOf(g.Metric); got != want[g.Metric] {
			t.Errorf("%s is %s, want %s", g.Metric, got, want[g.Metric])
		}
	}
}

func TestAMissingPerfJSONFails(t *testing.T) {
	dir := t.TempDir()
	samples := filepath.Join(dir, "s.txt")
	if err := os.WriteFile(samples, []byte("2026-11-30T10:00:00Z load1=1 busy=0.0 iowait=0.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rc, out := runJudgeCmd(t, dir, samples); rc == 0 {
		t.Fatalf("exit 0 with no perf.json:\n%s", out)
	}
}

// TimingBreach is the record ci/cause.sh reads to tell a timing cause from a
// test cause: a failure under trusted load on measured latency or throughput
// breaches alone.
func TestTimingBreachIsATrustedBudgetBreachAlone(t *testing.T) {
	unmeasured := func(m map[string]float64) map[string]float64 {
		delete(m, MetricSSEFailed)
		return m
	}
	rssAndP99 := breach(MetricIdleRSSBytes, 1e12)
	rssAndP99[MetricNowP99Millis] = 116
	trusted, untrusted := Load{Max: 3, Rows: 2}, Load{Max: 13, Rows: 2}
	cases := map[string]struct {
		metrics map[string]float64
		load    Load
		loadErr error
		want    bool
	}{
		"latency breach, trusted load":         {breach(MetricNowP99Millis, 116), trusted, nil, true},
		"throughput breach, trusted load":      {breach(MetricLoadErrors, 451), trusted, nil, true},
		"latency breach, untrusted load":       {breach(MetricNowP99Millis, 116), untrusted, nil, false},
		"latency breach, unknown load":         {breach(MetricNowP99Millis, 116), Load{}, errors.New("no samples file"), false},
		"no measurement, trusted load":         {unmeasured(passing()), trusted, nil, false},
		"latency breach beside no measurement": {unmeasured(breach(MetricNowP99Millis, 116)), trusted, nil, false},
		"idle rss breach, trusted load":        {breach(MetricIdleRSSBytes, 1e12), trusted, nil, false},
		"latency breach beside idle rss":       {rssAndP99, trusted, nil, false},
		"clean run, trusted load":              {passing(), trusted, nil, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := NewReport(DefaultConfig(), c.metrics, t0, t0)
			Judge(io.Discard, &r, c.load, c.loadErr)
			if r.TimingBreach != c.want {
				t.Fatalf("timing_breach %v, want %v (passed %v, case %s)", r.TimingBreach, c.want, r.Passed, r.LoadCase)
			}
		})
	}
}

// The judge binary writes timing_breach into perf.json, where ci/cause.sh
// greps it.
func TestTheJudgeRecordsTimingBreachInPerfJSON(t *testing.T) {
	_, _, dir := rows12(t, breach(MetricNowP99Millis, 116))
	b, err := os.ReadFile(filepath.Join(dir, "perf.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"timing_breach": true`) {
		t.Fatalf("perf.json has no \"timing_breach\": true line after a trusted latency breach:\n%s", b)
	}
	_, _, dir = rows12then13(t, breach(MetricNowP99Millis, 116))
	if r := readReport(t, dir); r.TimingBreach {
		t.Fatal("perf.json records timing_breach true for an advisory (untrusted) breach")
	}
}

// The judge's exit status says why it failed: 3 for the trusted budget verdict
// alone (ci/cause.sh's timing cause reads it from the Perf unit's fail:3), 1 for
// every other failure.
func TestTheJudgeExitsThreeOnTheTrustedBudgetVerdictAlone(t *testing.T) {
	rssAndP99 := breach(MetricIdleRSSBytes, 1e12)
	rssAndP99[MetricNowP99Millis] = 116
	unmeasured := breach(MetricNowP99Millis, 116)
	delete(unmeasured, MetricSSEFailed)
	cases := map[string]struct {
		metrics map[string]float64
		want    int
	}{
		"latency breach":                                   {breach(MetricNowP99Millis, 116), ExitBudget},
		"throughput breach":                                {breach(MetricLoadErrors, 451), ExitBudget},
		"idle rss breach":                                  {breach(MetricIdleRSSBytes, 1e12), 1},
		"latency breach beside idle rss":                   {rssAndP99, 1},
		"latency breach beside a gate with no measurement": {unmeasured, 1},
		"clean run":                                        {passing(), 0},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if rc, out, _ := rows12(t, c.metrics); rc != c.want {
				t.Fatalf("exit %d, want %d:\n%s", rc, c.want, out)
			}
		})
	}
	t.Run("latency breach, unknown load", func(t *testing.T) {
		dir := t.TempDir()
		writePerfJSON(t, dir, breach(MetricNowP99Millis, 116))
		if rc, out := runJudgeCmd(t, dir, filepath.Join(dir, "gone.txt")); rc != 1 {
			t.Fatalf("exit %d, want 1:\n%s", rc, out)
		}
	})
}

// A judge that cannot write perf.json back exits 1 even when the run failed on
// the budget verdict alone: its failure is the write error. The file it read
// (an earlier judge's, "timing_breach": true) is left as it was.
func TestTheJudgeExitsOneWhenPerfJSONCannotBeWritten(t *testing.T) {
	rc, out, dir := rows12(t, breach(MetricNowP99Millis, 116))
	if rc != ExitBudget {
		t.Fatalf("first judge: exit %d, want %d:\n%s", rc, ExitBudget, out)
	}
	path := filepath.Join(dir, "perf.json")
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	rc, out = runJudgeCmd(t, dir, filepath.Join(dir, "load-samples-perf.txt"))
	if rc != 1 || !strings.Contains(out, "FAIL perf.json:") {
		t.Fatalf("judge over a read-only perf.json: exit %d, want 1 and the write error:\n%s", rc, out)
	}
	if r := readReport(t, dir); !r.TimingBreach {
		t.Fatal("the read-only perf.json lost its timing_breach record")
	}
}
