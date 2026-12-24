package cause

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/ci/perf"
)

// These tests run the budget gates the way the Jenkinsfile runs them, through
// ci/goexec.sh: the tool's exit status becomes the unit's outcome in
// distributed/timing.md (fail:<status>), and ci/cause.sh reads it beside the
// records the tool left. A trusted budget record explains the unit only when
// the tool's own status says the budget verdict is why it failed (3); a tool
// that failed on anything else (a write error, a missing testsuite, an unknown
// load) exits 1, and the unit is not reported as over its budget whatever its
// record says. The cause is gate either way.

// goexec runs ci/goexec.sh <pkg> args and returns its exit status and stdout.
func goexec(t *testing.T, pkg string, args ...string) (int, string) {
	t.Helper()
	script, err := filepath.Abs("../goexec.sh")
	if err != nil {
		t.Fatal(err)
	}
	pkgDir, err := filepath.Abs(pkg)
	if err != nil {
		t.Fatal(err)
	}
	// go build takes the package by directory, relative to the module, so the
	// script runs from this package's directory and the tool's paths are absolute.
	cmd := exec.Command("sh", append([]string{script, pkgDir}, args...)...)
	var out strings.Builder
	cmd.Stdout = &out
	err = cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, out.String()
	case errors.As(err, &ee):
		return ee.ExitCode(), out.String()
	}
	t.Fatalf("ci/goexec.sh %s: %v", pkg, err)
	return 0, ""
}

var (
	judgeOnce sync.Once
	judgeBin  string
	judgeErr  error
)

// judge builds ci/perf/judge once, for the runs that put a limit on the judge
// alone (a limit on ci/goexec.sh would fail its go build first).
func judge(t *testing.T) string {
	t.Helper()
	judgeOnce.Do(func() {
		dir, err := os.MkdirTemp("", "perf-judge")
		if err != nil {
			judgeErr = err
			return
		}
		judgeBin = filepath.Join(dir, "judge")
		out, err := exec.Command("go", "build", "-o", judgeBin, "../perf/judge").CombinedOutput()
		if err != nil {
			judgeErr = errors.New(string(out))
		}
	})
	if judgeErr != nil {
		t.Fatalf("build ci/perf/judge: %v", judgeErr)
	}
	return judgeBin
}

// trustedSamples writes a samples file whose rows all hold load1 3 (trusted).
func trustedSamples(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	write(t, dir, name, "2026-12-01T03:00:00Z load1=3.00 busy=40.0 iowait=0.1\n2026-12-01T03:01:00Z load1=3.00 busy=40.0 iowait=0.1\n")
	return p
}

// harnessPerf writes the harness's perf.json into dir: every gate at its limit,
// with the overrides applied (a latency p99 of 25 ms is a breach).
func harnessPerf(t *testing.T, dir string, overrides map[string]float64) {
	t.Helper()
	m := map[string]float64{}
	for _, g := range perf.Gates {
		m[g.Metric] = g.Max
	}
	for k, v := range overrides {
		m[k] = v
	}
	t0 := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	if err := perf.NewReport(perf.DefaultConfig(), m, t0, t0).WriteJSON(filepath.Join(dir, "perf.json")); err != nil {
		t.Fatal(err)
	}
}

// perfUnit records a Perf unit that ended on the judge's status rc with the
// harness at 0, as the Jenkinsfile's body and runUnit do, and returns its
// verdict (verdictOf).
func perfUnit(t *testing.T, dir string, rc int) string {
	t.Helper()
	write(t, dir, "perf-harness-rc.txt", "0\n")
	write(t, dir, "distributed/timing.md", timingHead+row("Perf", "fail", 1, "fail:"+strconv.Itoa(rc)))
	return verdictOf(t, dir)
}

// verdictOf is what ci/cause.sh says of the failed gate unit in dir: "budget"
// when it reports it over its budget, else "failed". Its cause is gate.
func verdictOf(t *testing.T, dir string) string {
	t.Helper()
	rc, out, errb := runScript(t, dir)
	if rc != 0 || errb != "" || out != "cause: gate\n" {
		t.Fatalf("ci/cause.sh: exit %d, stdout %q, stderr %q; want cause: gate", rc, out, errb)
	}
	if overBudget(t, dir) {
		return "budget"
	}
	return "failed"
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestPerfJudgeStatusDecidesTheBudgetVerdict: a trusted latency breach the judge
// recorded in perf.json is a timing cause on the judge's status 3, and a judge
// that then fails to write perf.json back exits 1, leaving the same valid
// "timing_breach": true record behind: a test cause.
func TestPerfJudgeStatusDecidesTheBudgetVerdict(t *testing.T) {
	dir := t.TempDir()
	harnessPerf(t, dir, map[string]float64{perf.MetricNowP99Millis: 116})
	samples := trustedSamples(t, dir, "load-samples-perf.txt")
	rc, out := goexec(t, "../perf/judge", "-dir", dir, "-load", samples)
	if rc != 3 {
		t.Fatalf("judge on a trusted latency breach: exit %d, want 3 (the budget verdict alone):\n%s", rc, out)
	}
	if got := perfUnit(t, dir, rc); got != "budget" {
		t.Fatalf("judge exit 3 with the breach recorded: verdict %q, want budget", got)
	}

	// The same report, judged again with perf.json read-only: the judge reads it,
	// cannot write it back and exits from its write-error path. The record still
	// says "timing_breach": true, and is valid JSON.
	path := filepath.Join(dir, "perf.json")
	before := readFile(t, path)
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	rc, out = goexec(t, "../perf/judge", "-dir", dir, "-load", samples)
	if rc != 1 || !strings.Contains(out, "FAIL perf.json:") {
		t.Fatalf("judge with perf.json read-only: exit %d, want 1 and its write error (run as root? the file must be unwritable):\n%s", rc, out)
	}
	if after := readFile(t, path); after != before || !strings.Contains(after, `"timing_breach": true`) {
		t.Fatalf("perf.json changed or lost its record:\n%s", after)
	}
	if got := perfUnit(t, dir, rc); got != "failed" {
		t.Fatalf("judge write error (exit 1) beside a timing_breach record: verdict %q, want failed", got)
	}
}

// TestPerfJudgeTruncatedWriteIsNoBudgetVerdict: the judge's write cut short by a file
// size limit (the verifier's prlimit probe, here ulimit -f in 512-byte blocks,
// one block short of the report) is its write-error path: exit 1, a test cause.
func TestPerfJudgeTruncatedWriteIsNoBudgetVerdict(t *testing.T) {
	full := t.TempDir()
	harnessPerf(t, full, map[string]float64{perf.MetricLoadErrors: 451})
	rc, out := runTool(t, full, judge(t), "-dir", full, "-load", trustedSamples(t, full, "load-samples-perf.txt"))
	if rc != 3 {
		t.Fatalf("unlimited judge on a trusted throughput breach: exit %d, want 3:\n%s", rc, out)
	}
	size := len(readFile(t, filepath.Join(full, "perf.json")))
	blocks := (size - 1) / 512
	if blocks < 1 {
		t.Fatalf("perf.json is %d bytes, too short to cut at a block", size)
	}

	dir := t.TempDir()
	harnessPerf(t, dir, map[string]float64{perf.MetricLoadErrors: 451})
	samples := trustedSamples(t, dir, "load-samples-perf.txt")
	rc, out = runTool(t, dir, "sh", "-c", `ulimit -f "$1" && shift && exec "$@"`, "sh",
		strconv.Itoa(blocks), judge(t), "-dir", dir, "-load", samples)
	if rc != 1 || !strings.Contains(out, "FAIL perf.json:") {
		t.Fatalf("judge limited to %d blocks of a %d-byte report: exit %d, want 1 and its write error:\n%s", blocks, size, rc, out)
	}
	if got := len(readFile(t, filepath.Join(dir, "perf.json"))); got >= size {
		t.Fatalf("perf.json is %d bytes, want it cut short of %d", got, size)
	}
	if got := perfUnit(t, dir, rc); got != "failed" {
		t.Fatalf("truncated judge write (exit 1): verdict %q, want failed", got)
	}
}

// qualityRecords writes a Suite junit with internal/server at 41 s (over its
// 40 s budget) and, when missing is set, a budget for internal/store the junit
// has no testsuite for, and returns the junit and budgets paths.
func qualityRecords(t *testing.T, dir string, missing bool) (string, string) {
	t.Helper()
	write(t, dir, "junit-go.xml", `<testsuites><testsuite name="github.com/n-orlov/village-hall/internal/server" time="41"/></testsuites>`)
	budgets := `{"internal/server": 40}`
	if missing {
		budgets = `{"internal/server": 40, "internal/store": 40}`
	}
	write(t, dir, "budgets.json", budgets)
	return filepath.Join(dir, "junit-go.xml"), filepath.Join(dir, "budgets.json")
}

// qualityUnit records a Quality unit with the gates at 0 that ended on
// pkgtime's status rc, and returns the cause.
func qualityUnit(t *testing.T, dir string, rc int) string {
	t.Helper()
	write(t, dir, "quality-gates-rc.txt", "0\n")
	write(t, dir, "distributed/timing.md", timingHead+row("Quality", "fail", 1, "fail:"+strconv.Itoa(rc)))
	return verdictOf(t, dir)
}

// TestPkgtimeStatusDecidesTheBudgetVerdict: pkgtime exits 3 for a trusted overrun
// alone, a timing cause. Beside a missing testsuite it exits 1: a test cause,
// and still one when pkgtime.txt kept only the trusted FAIL line (a record cut
// before the missing testsuite's line). Beside an unknown load it exits 1 too.
func TestPkgtimeStatusDecidesTheBudgetVerdict(t *testing.T) {
	t.Run("a trusted overrun alone", func(t *testing.T) {
		dir := t.TempDir()
		junit, budgets := qualityRecords(t, dir, false)
		rc, out := goexec(t, "../pkgtime", "-junit", junit, "-budgets", budgets, "-load", trustedSamples(t, dir, "load-samples-suite.txt"))
		if rc != 3 {
			t.Fatalf("pkgtime: exit %d, want 3:\n%s", rc, out)
		}
		if got := qualityUnit(t, dir, rc); got != "budget" {
			t.Fatalf("verdict %q, want budget", got)
		}
	})
	t.Run("a trusted overrun beside a missing testsuite, the record cut short", func(t *testing.T) {
		dir := t.TempDir()
		junit, budgets := qualityRecords(t, dir, true)
		rc, out := goexec(t, "../pkgtime", "-junit", junit, "-budgets", budgets, "-load", trustedSamples(t, dir, "load-samples-suite.txt"))
		if rc != 1 || !strings.Contains(out, "under trusted load") || !strings.Contains(out, "FAIL internal/store: no testsuite") {
			t.Fatalf("pkgtime: exit %d, want 1 with both FAIL lines:\n%s", rc, out)
		}
		if got := qualityUnit(t, dir, rc); got != "failed" {
			t.Fatalf("whole record: verdict %q, want failed", got)
		}
		// Keep the record only up to its trusted FAIL line, as a write cut short
		// before the missing testsuite's line would.
		rec := readFile(t, filepath.Join(dir, "pkgtime.txt"))
		head, tail, ok := strings.Cut(rec, "under trusted load")
		line, _, _ := strings.Cut(tail, "\n")
		if !ok {
			t.Fatalf("pkgtime.txt has no trusted FAIL line: %q", rec)
		}
		cut := head + "under trusted load" + line + "\n"
		write(t, dir, "pkgtime.txt", cut)
		if strings.Contains(cut, "no testsuite") || !strings.Contains(cut, "under trusted load") {
			t.Fatalf("cut record %q", cut)
		}
		if got := qualityUnit(t, dir, rc); got != "failed" {
			t.Fatalf("record holding only the trusted FAIL line, pkgtime exit 1: verdict %q, want failed", got)
		}
	})
	t.Run("an overrun with no samples file", func(t *testing.T) {
		dir := t.TempDir()
		junit, budgets := qualityRecords(t, dir, false)
		rc, out := goexec(t, "../pkgtime", "-junit", junit, "-budgets", budgets, "-load", filepath.Join(dir, "gone.txt"))
		if rc != 1 {
			t.Fatalf("pkgtime: exit %d, want 1:\n%s", rc, out)
		}
		if got := qualityUnit(t, dir, rc); got != "failed" {
			t.Fatalf("verdict %q, want failed", got)
		}
	})
}

// TestGoexecKeepsTheProgramsStatus: go run would make the judge's 3 a 1, so
// ci/goexec.sh builds and runs it; a package that does not build is go build's 1.
func TestGoexecKeepsTheProgramsStatus(t *testing.T) {
	dir := t.TempDir()
	if rc, _ := goexec(t, "../perf/judge", "-unknown-flag"); rc != 2 {
		t.Fatalf("judge usage error through ci/goexec.sh: exit %d, want the judge's own 2", rc)
	}
	if rc, _ := goexec(t, filepath.Join(dir, "no-such-package")); rc != 1 {
		t.Fatalf("a package that does not build: exit %d, want go build's 1", rc)
	}
	script, err := filepath.Abs("../goexec.sh")
	if err != nil {
		t.Fatal(err)
	}
	if rc, _ := runTool(t, dir, "sh", script); rc != 2 {
		t.Fatalf("no package named: exit %d, want 2", rc)
	}
}

// TestAUsageOrInputErrorBesideABudgetRecordIsNoBudgetVerdict: each tool exits 2 for a
// usage or input error, before it judges anything, and leaves the trusted budget
// record of an earlier verdict in place. Status 2 is no budget verdict: the unit
// is a test cause whatever the record beside it says.
func TestAUsageOrInputErrorBesideABudgetRecordIsNoBudgetVerdict(t *testing.T) {
	// trustedOverrun runs pkgtime on a trusted overrun (exit 3), so dir holds the
	// trusted FAIL record, and returns the paths and that record.
	trustedOverrun := func(t *testing.T, dir string) (junit, budgets, samples, rec string) {
		t.Helper()
		junit, budgets = qualityRecords(t, dir, false)
		samples = trustedSamples(t, dir, "load-samples-suite.txt")
		if rc, out := goexec(t, "../pkgtime", "-junit", junit, "-budgets", budgets, "-load", samples); rc != 3 {
			t.Fatalf("pkgtime on a trusted overrun: exit %d, want 3:\n%s", rc, out)
		}
		rec = readFile(t, filepath.Join(dir, "pkgtime.txt"))
		if !strings.Contains(rec, "under trusted load") {
			t.Fatalf("pkgtime.txt holds no trusted FAIL line: %q", rec)
		}
		return junit, budgets, samples, rec
	}
	t.Run("pkgtime given a malformed junit", func(t *testing.T) {
		dir := t.TempDir()
		junit, budgets, samples, rec := trustedOverrun(t, dir)
		write(t, dir, "junit-go.xml", `<testsuites><testsuite name="internal/server" time="41"`)
		rc, out := goexec(t, "../pkgtime", "-junit", junit, "-budgets", budgets, "-load", samples)
		if rc != 2 {
			t.Fatalf("pkgtime on a malformed junit: exit %d, want 2:\n%s", rc, out)
		}
		if got := readFile(t, filepath.Join(dir, "pkgtime.txt")); got != rec {
			t.Fatalf("pkgtime.txt changed to %q, want the trusted record kept", got)
		}
		if got := qualityUnit(t, dir, rc); got != "failed" {
			t.Fatalf("pkgtime exit 2 beside a trusted FAIL record: verdict %q, want failed", got)
		}
	})
	t.Run("pkgtime given a budgets file that is gone", func(t *testing.T) {
		dir := t.TempDir()
		junit, _, samples, _ := trustedOverrun(t, dir)
		rc, out := goexec(t, "../pkgtime", "-junit", junit, "-budgets", filepath.Join(dir, "gone.json"), "-load", samples)
		if rc != 2 {
			t.Fatalf("pkgtime with no budgets file: exit %d, want 2:\n%s", rc, out)
		}
		if got := qualityUnit(t, dir, rc); got != "failed" {
			t.Fatalf("pkgtime exit 2 beside a trusted FAIL record: verdict %q, want failed", got)
		}
	})
	t.Run("the judge given a flag it does not know", func(t *testing.T) {
		dir := t.TempDir()
		harnessPerf(t, dir, map[string]float64{perf.MetricNowP99Millis: 116})
		samples := trustedSamples(t, dir, "load-samples-perf.txt")
		if rc, out := goexec(t, "../perf/judge", "-dir", dir, "-load", samples); rc != 3 {
			t.Fatalf("judge on a trusted latency breach: exit %d, want 3:\n%s", rc, out)
		}
		path := filepath.Join(dir, "perf.json")
		before := readFile(t, path)
		rc, out := goexec(t, "../perf/judge", "-dir", dir, "-load", samples, "-unknown-flag")
		if rc != 2 {
			t.Fatalf("judge with an unknown flag: exit %d, want 2:\n%s", rc, out)
		}
		if after := readFile(t, path); after != before || !strings.Contains(after, `"timing_breach": true`) {
			t.Fatalf("perf.json changed or lost its record:\n%s", after)
		}
		if got := perfUnit(t, dir, rc); got != "failed" {
			t.Fatalf("judge exit 2 beside a timing_breach record: verdict %q, want failed", got)
		}
	})
}

// TestTheDocsStateTheStatusPkgtimeExitsWith: docs/ci.md and SPEC.md give the
// exit status of pkgtime's trusted overrun and unknown-load lines; ci/cause.sh's
// timing cause reads that status, so the number they state is the one the tool
// exits with here.
func TestTheDocsStateTheStatusPkgtimeExitsWith(t *testing.T) {
	dir := t.TempDir()
	junit, budgets := qualityRecords(t, dir, false)
	trusted, out := goexec(t, "../pkgtime", "-junit", junit, "-budgets", budgets, "-load", trustedSamples(t, dir, "load-samples-suite.txt"))
	if !strings.Contains(out, "under trusted load") {
		t.Fatalf("pkgtime printed no trusted FAIL line:\n%s", out)
	}
	unknown, out := goexec(t, "../pkgtime", "-junit", junit, "-budgets", budgets, "-load", filepath.Join(dir, "gone.txt"))
	if !strings.Contains(out, "FAIL load unknown:") {
		t.Fatalf("pkgtime printed no unknown-load FAIL line:\n%s", out)
	}
	for _, doc := range []string{"../../docs/ci.md", "../../SPEC.md"} {
		// Prose wraps lines; compare with runs of white space made single spaces.
		text := strings.Join(strings.Fields(readFile(t, doc)), " ")
		for line, rc := range map[string]int{
			"(`FAIL <package>: ... under trusted load`, exit ": trusted,
			"(`FAIL load unknown: ...` naming why, exit ":      unknown,
		} {
			n := strings.Count(text, line)
			if n == 0 {
				t.Errorf("%s does not state the status of %s...", doc, line)
			}
			if want := line + strconv.Itoa(rc) + ")"; strings.Count(text, want) != n {
				t.Errorf("%s: %s... states a status other than %d, the one pkgtime exits with", doc, line, rc)
			}
		}
	}
}
