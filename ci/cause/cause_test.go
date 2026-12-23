// Package cause tests ci/cause.sh, the tool the Jenkinsfile's report step runs
// to put one cause on a failed build's description, and the summary ci/summary.sh
// makes with it (SPEC §15.4, docs/ci.md). ci/cause.sh
// runs on the agent with a POSIX shell, grep and awk only, so these tests
// run it the same way: with a PATH that holds those tools and nothing else (no
// go, no docker) and DOCKER_HOST naming a socket that does not exist.
package cause

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// script is ci/cause.sh, from this package's directory.
var script = filepath.Join("..", "cause.sh")

// bareEnv is an environment whose PATH holds only the tools ci/cause.sh may use,
// linked into a directory of their own, with no Docker reachable.
func bareEnv(t *testing.T) []string {
	t.Helper()
	bin := t.TempDir()
	for _, tool := range []string{"sh", "awk", "grep", "tr"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		if err := os.Symlink(p, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"PATH=" + bin, "DOCKER_HOST=unix://" + filepath.Join(bin, "no-docker.sock")}
}

// runScript runs ci/cause.sh with args in bareEnv and returns its exit status,
// stdout and stderr.
func runScript(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	cmd := exec.Command(sh, append([]string{script}, args...)...)
	cmd.Env = bareEnv(t)
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, out.String(), errb.String()
	case errors.As(err, &ee):
		return ee.ExitCode(), out.String(), errb.String()
	}
	t.Fatalf("ci/cause.sh: %v", err)
	return 0, "", ""
}

const timingHead = "| unit | result | attempt | node | queue (min) | run (min) | outcome |\n" +
	"|------|--------|---------|------|-------------|-----------|---------|\n"

func row(unit, result string, attempt int, outcome string) string {
	return "| " + unit + " | " + result + " | " + strconv.Itoa(attempt) + " | int21h-ws | 0.1 | 1.0 | " + outcome + " |\n"
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

const trustedFail = "load: trusted (max load1 3, over 4 samples, ceiling 12)\n" +
	"FAIL internal/server: 45 s of test time, over its budget of 40 s under trusted load (max load1 3)\n"

// divergent is a leg-divergence.txt as ci/legcompare writes it.
const divergent = "DIVERGENT board/features TestFeatures/A_booked_slot_clashes: sqlite=green postgres=red\n"

// fixtures: one failed build's records for each cause.
var fixtures = map[string]map[string]string{
	"test": {
		"distributed/timing.md": timingHead + row("go-01", "fail", 1, "fail:1") + row("Lint", "pass", 1, "pass"),
	},
	"gate": {
		"distributed/timing.md": timingHead + row("go-01", "pass", 1, "pass") + row("Lint", "fail", 1, "fail:2"),
	},
	"infrastructure": {
		"distributed/timing.md": timingHead + row("e2e-01", "fail", 1, "infra:no-node") + row("e2e-01", "fail", 2, "infra:docker") +
			row("e2e-01", "fail", 3, "infra:agent-lost") + row("Lint", "pass", 1, "pass"),
	},
	"timeout": {
		"distributed/timing.md": timingHead + row("e2e-02", "fail", 1, "fail:timeout") + row("e2e-02", "fail", 2, "fail:timeout") +
			row("e2e-02", "fail", 3, "fail:timeout"),
	},
}

func derive(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		write(t, dir, name, text)
	}
	rc, out, errb := runScript(t, dir)
	if rc != 0 || errb != "" {
		t.Fatalf("ci/cause.sh: exit %d, stderr %q", rc, errb)
	}
	if out == "" {
		return ""
	}
	cause, ok := strings.CutPrefix(out, "cause: ")
	if !ok || strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
		t.Fatalf("ci/cause.sh printed %q, want one \"cause: <cause>\" line", out)
	}
	return strings.TrimSuffix(cause, "\n")
}

func TestCause(t *testing.T) {
	for _, want := range []string{"test", "gate", "infrastructure", "timeout"} {
		t.Run(want, func(t *testing.T) {
			if got := derive(t, fixtures[want]); got != want {
				t.Fatalf("derived cause %q, want %q", got, want)
			}
		})
	}
}

// merge is the records of every fixture named, later names over earlier ones
// for a file two of them hold (distributed/timing.md is joined by the callers).
func merge(files ...map[string]string) map[string]string {
	m := map[string]string{}
	for _, f := range files {
		for k, v := range f {
			m[k] = v
		}
	}
	return m
}

// TestCauseNamesEveryCause: the line names every cause that applies, in the
// fixed order test, gate, infrastructure, timeout joined by ", ", and a single
// cause prints as the one word.
func TestCauseNamesEveryCause(t *testing.T) {
	timing := func(rows ...string) map[string]string {
		return map[string]string{"distributed/timing.md": timingHead + strings.Join(rows, "")}
	}
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"all four, in order": {timing(row("e2e-02", "fail", 1, "fail:timeout"), row("e2e-01", "fail", 1, "infra:docker"),
			row("Lint", "fail", 1, "fail:2"), row("Vitest", "fail", 1, "fail:1")), "test, gate, infrastructure, timeout"},
		"a test beside a leg divergence": {merge(fixtures["test"], map[string]string{"leg-divergence.txt": divergent}), "test, gate"},
		"a timed-out unit beside a gate": {timing(row("go-01", "fail", 1, "fail:timeout"), row("Quality", "fail", 1, "fail:1")), "gate, timeout"},
		"each test unit is a test": {timing(row("go-01", "fail", 1, "fail:1"), row("features-sqlite-01", "fail", 1, "fail:1"),
			row("features-postgres-01", "fail", 1, "fail:1"), row("e2e-01", "fail", 1, "fail:1"), row("Vitest", "fail", 1, "fail:1"),
			row("Stability 2", "fail", 1, "fail:1")), "test"},
		"every other unit is a gate": {timing(row("Lint", "fail", 1, "fail:1"), row("Quality", "fail", 1, "fail:1"), row("Web UI", "fail", 1, "fail:1"),
			row("Image build", "fail", 1, "fail:1"), row("Mutation gate", "fail", 1, "fail:1"), row("Perf", "fail", 1, "fail:1")), "gate"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := derive(t, c.files); got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
}

// TestCauseReadsTheLastTryOfAUnitThatDidNotPass: what a unit's records say
// beside its row, and what is no failure at all.
func TestCauseReadsTheLastTryOfAUnitThatDidNotPass(t *testing.T) {
	timing := func(rows ...string) map[string]string {
		return map[string]string{"distributed/timing.md": timingHead + strings.Join(rows, "")}
	}
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"an earlier try's failure is history": {timing(row("go-01", "pass", 1, "infra:docker"), row("go-01", "pass", 2, "pass")), ""},
		"the last try decides":                {timing(row("go-01", "fail", 1, "infra:docker"), row("go-01", "fail", 2, "fail:1")), "test"},
		"a timeout then an infra ending": {timing(row("go-01", "fail", 1, "infra:docker"), row("go-01", "fail", 2, "fail:timeout"),
			row("go-01", "fail", 3, "infra:docker")), "infrastructure"},
		"a flaky list is no cause":   {map[string]string{"flaky-go.txt": "TestSomething\n"}, ""},
		"an empty divergence list":   {map[string]string{"leg-divergence.txt": "\n"}, ""},
		"a leg divergence is a gate": {map[string]string{"leg-divergence.txt": divergent}, "gate"},
		"a divergence beside a flaky list that names it": {map[string]string{"leg-divergence.txt": divergent,
			"flaky-go.txt": "board/features :: TestFeatures/A_booked_slot_clashes\n"}, "gate"},
		"an aborted try is no cause":      {timing(row("go-01", "fail", 1, "aborted")), ""},
		"a publish unit reds no build":    {timing(row("Toolchain arm64", "fail", 1, "fail:1")), ""},
		"the Mutation plan reds no build": {timing(row("Mutation plan", "fail", 1, "infra:docker")), ""},
		"a shard's gate that is no test": {merge(timing(row("go-01", "fail", 1, "fail:1")),
			map[string]string{"gate-go-01.txt": "the run wrote no coverage data\n"}), "gate"},
		"a shard's gate beside a failed test": {merge(timing(row("go-01", "fail", 1, "fail:1")), map[string]string{
			"gate-go-01.txt":         "the run wrote no coverage data\n",
			"unit-failure-go-01.txt": "unit go-01: failed\nfailing tests: 1\n  junit-go-01.xml: m/a :: TestA\n"}), "test, gate"},
		"a second opinion that could not run": {timing(row("go-01", "fail", 1, "fail:1"),
			row("go-01 second opinion", "fail", 1, "infra:docker")), "test, infrastructure"},
		"a second opinion that timed out": {timing(row("go-01", "fail", 1, "fail:1"),
			row("go-01 second opinion", "fail", 1, "fail:timeout")), "test, timeout"},
		"no records": {nil, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := derive(t, c.files); got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
}

func TestTheScriptPrintsOneCauseLine(t *testing.T) {
	dir := t.TempDir()
	for name, text := range fixtures["infrastructure"] {
		write(t, dir, name, text)
	}
	if rc, out, errb := runScript(t, dir); rc != 0 || out != "cause: infrastructure\n" {
		t.Fatalf("infrastructure records with no docker and no go on PATH: rc %d, stdout %q, stderr %q", rc, out, errb)
	}
	if rc, out, _ := runScript(t, t.TempDir()); rc != 0 || out != "" {
		t.Fatalf("no records: rc %d, stdout %q", rc, out)
	}
	if rc, _, errb := runScript(t); rc != 2 || !strings.Contains(errb, "usage") {
		t.Fatalf("no argument: rc %d, stderr %q", rc, errb)
	}
	if rc, _, errb := runScript(t, dir, "stray"); rc != 2 || !strings.Contains(errb, "usage") {
		t.Fatalf("a stray argument: rc %d, stderr %q", rc, errb)
	}
}

// perfFiles: a failed Perf unit whose perf.json ci/perf/judge wrote with
// timing_breach as given (true: it failed under trusted load on measured latency
// or throughput breaches alone), the unit ending on the judge's budget status 3.
func perfFiles(timingBreach string) map[string]string {
	return map[string]string{
		"distributed/timing.md": timingHead + row("Perf", "fail", 1, "fail:3"),
		"perf-harness-rc.txt":   "0\n",
		"perf.json": "{\n  \"passed\": false,\n  \"load_case\": \"trusted\",\n  \"max_load1\": 3,\n  \"timing_breach\": " +
			timingBreach + "\n}\n",
	}
}

// overBudget says whether ci/cause.sh --failures reports a unit of dir as over
// its budget under trusted load.
func overBudget(t *testing.T, dir string) bool {
	t.Helper()
	out := failures(t, dir)
	return strings.Contains(out, "a package was over its test time budget under trusted load") ||
		strings.Contains(out, "a timing budget was exceeded under trusted load")
}

// failures is what ci/cause.sh --failures prints over dir.
func failures(t *testing.T, dir string) string {
	t.Helper()
	rc, out, errb := runScript(t, "--failures", dir)
	if rc != 0 || errb != "" {
		t.Fatalf("ci/cause.sh --failures: exit %d, stderr %q", rc, errb)
	}
	return out
}

// TestCauseBudgetRecordBesideAnIndependentFailure: a trusted budget record
// explains a unit's failure only when the unit ended on the gate's own budget
// verdict, status 3. Every fixture carries the trusted record (pkgtime's FAIL
// line with the gates at 0, or perf.json's timing_breach with the harness at 0)
// and, beside it, a failure the record cannot explain: an attempt timeout,
// another exit status (the gate's own 1, any failure that is no budget verdict,
// a write error among them), a failing harness or a failure line of another
// kind in the gate's own output.
func TestCauseBudgetRecordBesideAnIndependentFailure(t *testing.T) {
	quality := func(outcome, pkgtime string) map[string]string {
		return map[string]string{
			"distributed/timing.md": timingHead + row("Quality", "fail", 1, outcome),
			"pkgtime.txt":           pkgtime,
			"quality-gates-rc.txt":  "0\n",
		}
	}
	perf := func(outcome, harnessRC string) map[string]string {
		f := perfFiles("true")
		f["distributed/timing.md"] = timingHead + row("Perf", "fail", 1, outcome)
		if harnessRC == "" {
			delete(f, "perf-harness-rc.txt")
		} else {
			f["perf-harness-rc.txt"] = harnessRC
		}
		return f
	}
	cases := map[string]struct {
		files  map[string]string
		want   string
		budget bool
	}{
		// The unit's attempt ran out its bound (fail:timeout).
		"perf attempt timeout beside a timing breach":   {perf("fail:timeout", "0\n"), "timeout", false},
		"quality attempt timeout beside a trusted FAIL": {quality("fail:timeout", trustedFail), "timeout", false},
		"perf with the breach on the judge's status":    {perf("fail:3", "0\n"), "gate", true},
		"quality with the breach on pkgtime's status":   {quality("fail:3", trustedFail), "gate", true},
		// The gate's own 1: it failed on something other than the budget
		// verdict (perf.json it could not write back, a missing testsuite whose
		// line the record lost), whatever the record says.
		"perf exit 1 beside a timing breach":   {perf("fail:1", "0\n"), "gate", false},
		"quality exit 1 beside a trusted FAIL": {quality("fail:1", trustedFail), "gate", false},
		// Another exit status than the gate's own: a command error.
		"perf exit 2 beside a timing breach":         {perf("fail:2", "0\n"), "gate", false},
		"quality exit 2 beside a trusted FAIL":       {quality("fail:2", trustedFail), "gate", false},
		"quality killed (137) beside a trusted FAIL": {quality("fail:137", trustedFail), "gate", false},
		// The harness itself failed (or left no record of its status).
		"perf harness failed beside a timing breach": {perf("fail:3", "1\n"), "gate", false},
		"perf harness exit 3 beside a timing breach": {perf("fail:3", "3\n"), "gate", false},
		"perf without a harness record":              {perf("fail:3", ""), "gate", false},
		"quality gates exit 3 beside a trusted FAIL": {func() map[string]string {
			f := quality("fail:3", trustedFail)
			f["quality-gates-rc.txt"] = "3\n"
			return f
		}(), "gate", false},
		// pkgtime's own output holds a failure that is no budget verdict.
		"quality: a package with no testsuite as well": {quality("fail:3", trustedFail+
			"FAIL internal/store: no testsuite in junit-go.xml, so its test time is unknown (budget 40 s)\n"), "gate", false},
		"quality: load unknown as well": {quality("fail:3", trustedFail+
			"FAIL load unknown: no rows, so whether an overrun is the package's or the node's cannot be judged\n"), "gate", false},
		// An independent test failure in another unit is a cause beside timing.
		"timing breach, another unit's test failed": {func() map[string]string {
			f := perf("fail:3", "0\n")
			f["distributed/timing.md"] = timingHead + row("e2e-01", "fail", 1, "fail:1") + row("Perf", "fail", 1, "fail:3")
			return f
		}(), "test, gate", true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := derive(t, c.files); got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
			dir := t.TempDir()
			for name, text := range c.files {
				write(t, dir, name, text)
			}
			if got := overBudget(t, dir); got != c.budget {
				t.Fatalf("reported over budget: %v, want %v:\n%s", got, c.budget, failures(t, dir))
			}
		})
	}
}
