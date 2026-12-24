package cause

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/n-orlov/village-hall/ci/perf"
)

// The CI summary of a Perf that ran (R12): ci/summary.sh's "Perf gates" section
// is the judge's gate lines and verdict, with what each run read.

// perfGates judges runs whose GET /now p99 is what is given, under trusted load,
// and returns the summary's "Perf gates" section over what the judge printed,
// beside the noise the unit's command leaves in the same file.
func perfGates(t *testing.T, exit int, now ...float64) string {
	t.Helper()
	dir := t.TempDir()
	var args []string
	for i, v := range now {
		run := filepath.Join(dir, "run"+strconv.Itoa(i+1))
		load := trustedSamples(t, run, "load.txt") // makes the run's directory
		harnessPerf(t, run, map[string]float64{perf.MetricNowP99Millis: v})
		args = append(args, "-run", filepath.Join(run, "perf.json")+","+load)
	}
	rc, out := runTool(t, dir, judge(t), args...)
	if rc != exit {
		t.Fatalf("judge: exit %d, want %d:\n%s", rc, exit, out)
	}
	write(t, dir, "perf-verdict.txt", "go: downloading modernc.org/sqlite v1.0.0\n"+out)
	summary, err := exec.Command("sh", "../summary.sh", dir).CombinedOutput()
	if err != nil {
		t.Fatalf("ci/summary.sh: %v\n%s", err, summary)
	}
	_, after, found := strings.Cut(string(summary), "#### Perf gates\n\n")
	section, _, next := strings.Cut(after, "\n\n#### counts\n")
	if !found || !next || strings.Index(string(summary), "#### timing") > strings.Index(string(summary), "#### Perf gates") {
		t.Fatalf("no Perf gates section between timing and counts:\n%s", summary)
	}
	return section
}

func TestTheSummaryShowsWhatEveryPerfRunRead(t *testing.T) {
	const gate = "GET /api/v1/now p99 (limit 115 ms): run 1 140 ms, breached; run 2 "
	for name, c := range map[string]struct {
		exit int
		now  []float64
		want string
	}{
		"red on both runs": {3, []float64{140, 160},
			"- FAIL: " + gate + "160 ms, breached\n- perf: red (2 of 3 runs)"},
		"green with an advisory breach": {0, []float64{140, 70},
			"- advisory: " + gate + "70 ms\n- perf: green (2 of 3 runs)"},
		"green at once": {0, []float64{70}, "- perf: green (1 of 3 runs)"},
		"a run still owed": {4, []float64{140},
			"- unconfirmed: GET /api/v1/now p99 (limit 115 ms): run 1 140 ms, breached\n- perf: another run on another node is needed (1 of 3 runs)"},
	} {
		if got := perfGates(t, c.exit, c.now...); got != c.want {
			t.Errorf("%s: the section is\n%s\nwant\n%s", name, got, c.want)
		}
	}
}

// A judge that printed nothing of its own, its command cut off, is said so, and
// a build that ran no Perf has no section.
func TestTheSummaryWithoutAPerfVerdict(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"no verdict line": {map[string]string{"perf-verdict.txt": "go: downloading x\n"}, "#### Perf gates\n\nno verdict: the judge printed none\n\n"},
		"no Perf":         {nil, ""},
	} {
		dir := t.TempDir()
		for file, text := range c.files {
			write(t, dir, file, text)
		}
		out, err := exec.Command("sh", "../summary.sh", dir).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		if strings.Contains(string(out), "Perf gates") != (c.want != "") || !strings.Contains(string(out), c.want) {
			t.Errorf("%s:\n%s", name, out)
		}
	}
}
