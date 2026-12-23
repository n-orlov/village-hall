package cause

import (
	"os/exec"
	"strings"
	"testing"
)

// The build's summary (R7): ci/summary.sh over the records a build leaves puts
// first, in this order, what failed and why, what passed on a second node or on
// Playwright's retry, the infrastructure retries and the timing table. Its
// cause line, ci/summary.sh --cause, says test, gate, infrastructure or
// timeout.

var sectionHeads = []string{
	"#### failures",
	"#### passed on a second node or on Playwright's retry",
	"#### infrastructure retries",
	"#### timing",
	"#### counts",
}

// summarise runs ci/summary.sh over a directory holding files, checks that the
// sections come in order, and returns their texts and the cause line.
func summarise(t *testing.T, files map[string]string) (map[string]string, string) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		write(t, dir, name, text)
	}
	out, err := exec.Command("sh", "../summary.sh", dir).CombinedOutput()
	if err != nil {
		t.Fatalf("ci/summary.sh: %v\n%s", err, out)
	}
	sections := map[string]string{}
	rest := string(out)
	for i, head := range sectionHeads[:len(sectionHeads)-1] {
		_, after, found := strings.Cut(rest, head+"\n\n")
		body, _, next := strings.Cut(after, "\n"+sectionHeads[i+1]+"\n")
		if !found || !next {
			t.Fatalf("ci/summary.sh: no section %q followed by %q, in order:\n%s", head, sectionHeads[i+1], out)
		}
		sections[head] = strings.TrimRight(body, "\n")
		rest = after[len(body):]
	}
	cause, err := exec.Command("sh", "../summary.sh", "--cause", dir).Output()
	if err != nil {
		t.Fatalf("ci/summary.sh --cause: %v", err)
	}
	return sections, string(cause)
}

// try is one row of timing.md.
func try(unit, result, attempt, node, queue, run, outcome string) string {
	return "| " + unit + " | " + result + " | " + attempt + " | " + node + " | " + queue + " | " + run + " | " + outcome + " |\n"
}

const opinionHead = "test\tfile\tfirst node\tsecond node\toutcome\tfirst seconds\tsecond seconds\tfirst failure\n"

func opinionRow(outcome string) string {
	return "m/a: TestA\ta/a_test.go\tnode-a\tnode-b\t" + outcome + "\t1.000\t1.000\ta_test.go:9: want 1\n"
}

const timingColumns = "| shard | node | tries | queue (min) | run (min) |\n| --- | --- | --- | --- | --- |\n"

const retryColumns = " (a unit has three tries in all)\n\n" +
	"| unit | attempt | node | queue (min) | outcome | reason |\n" +
	"|------|---------|------|-------------|---------|--------|\n"

func TestTheSummaryAndCauseSayWhatTheBuildDid(t *testing.T) {
	const (
		failures = "#### failures"
		again    = "#### passed on a second node or on Playwright's retry"
		retries  = "#### infrastructure retries"
		timing   = "#### timing"
	)
	lint := try("Lint", "pass", "1", "node-a", "0.5", "3.0", "pass")
	cases := []struct {
		name  string
		files map[string]string
		cause string
		want  map[string]string
	}{
		{"nothing failed", map[string]string{
			"distributed/timing.md": timingHead + lint + try("go-01", "pass", "1", "node-b", "1.0", "9.5", "pass"),
		}, "", map[string]string{
			failures: "none",
			again:    "none",
			retries:  "no infrastructure attempt",
			timing:   timingColumns + "| Lint | node-a | 1 | 0.5 | 3.0 |\n| go-01 | node-b | 1 | 1.0 | 9.5 |",
		}},
		{"one second opinion", map[string]string{
			"distributed/timing.md": timingHead + try("go-01", "pass", "1", "node-a", "0.2", "9.0", "fail:1") +
				try("go-01 second opinion", "pass", "1", "node-b", "0.3", "2.0", "pass"),
			"second-opinion-go-01.tsv": opinionHead + opinionRow("passed"),
		}, "", map[string]string{
			failures: "none",
			again:    "On a second node:\n\n- m/a: TestA (node-a, then node-b): a_test.go:9: want 1",
			retries:  "no infrastructure attempt",
			timing:   timingColumns + "| go-01 | node-a | 1 | 0.2 | 9.0 |\n| go-01 second opinion | node-b | 1 | 0.3 | 2.0 |",
		}},
		{"one infrastructure retry", map[string]string{
			"distributed/timing.md": timingHead + try("go-01", "pass", "1", "node-a", "0.2", "1.5", "infra:docker-unavailable") +
				try("go-01", "pass", "2", "node-b", "0.3", "9.0", "pass"),
		}, "", map[string]string{
			failures: "none",
			again:    "none",
			retries: "1 infrastructure attempt" + retryColumns +
				"| go-01 | 1 | node-a | 0.2 | infra:docker-unavailable | docker unavailable |",
			timing: timingColumns + "| go-01 | node-a, node-b | 2 | 0.5 | 10.5 |",
		}},
		{"a test red on two nodes", map[string]string{
			"distributed/timing.md": timingHead + try("go-01", "fail", "1", "node-a", "0.2", "9.0", "fail:1") +
				try("go-01 second opinion", "fail", "1", "node-b", "0.3", "2.0", "fail:1") + lint,
			"second-opinion-go-01.tsv": opinionHead + opinionRow("failed again"),
		}, "cause: test\n", map[string]string{
			failures: "- go-01 (test): m/a: TestA failed on node-a and again on node-b: a_test.go:9: want 1",
			again:    "none",
			retries:  "no infrastructure attempt",
			timing: timingColumns + "| go-01 | node-a | 1 | 0.2 | 9.0 |\n| go-01 second opinion | node-b | 1 | 0.3 | 2.0 |\n" +
				"| Lint | node-a | 1 | 0.5 | 3.0 |",
		}},
		{"timed out on 3 nodes", map[string]string{
			"distributed/timing.md": timingHead + try("e2e-01", "fail", "1", "node-a", "0.1", "20.0", "fail:timeout") +
				try("e2e-01", "fail", "2", "node-b", "0.1", "20.0", "fail:timeout") +
				try("e2e-01", "fail", "3", "node-c", "0.1", "20.0", "fail:timeout"),
		}, "cause: timeout\n", map[string]string{
			failures: "- e2e-01 (timeout): timed out on 3 nodes (node-a, node-b, node-c)",
			again:    "none",
			retries: "no infrastructure attempt, 2 timed-out tries retried" + retryColumns +
				"| e2e-01 | 1 | node-a | 0.1 | fail:timeout | bound reached |\n" +
				"| e2e-01 | 2 | node-b | 0.1 | fail:timeout | bound reached |",
			timing: timingColumns + "| e2e-01 | node-a, node-b, node-c | 3 | 0.3 | 60.0 |",
		}},
		{"a leg divergence", map[string]string{
			"distributed/timing.md": timingHead + try("Quality", "pass", "1", "node-a", "0.1", "5.0", "pass"),
			"leg-divergence.txt":    divergent,
		}, "cause: gate\n", map[string]string{
			failures: "- leg divergence (gate): " + strings.TrimSpace(divergent),
			again:    "none",
			retries:  "no infrastructure attempt",
			timing:   timingColumns + "| Quality | node-a | 1 | 0.1 | 5.0 |",
		}},
		{"the build's outer limit reached", map[string]string{
			"distributed/timing.md": timingHead + lint + try("go-01", "?", "1", "node-b", "0.4", "7.0", "aborted") +
				try("go-02", "?", "1", "-", "170.0", "-", "aborted"),
			"outer-limit.txt": "outer limit of 180 minutes reached; still waiting: go-02 (for a node)\n",
		}, "cause: timeout\n", map[string]string{
			failures: "- the build (timeout): outer limit of 180 minutes reached; still waiting: go-02 (for a node)\n" +
				"- go-01: did not end (aborted)\n- go-02: did not end (aborted)",
			again:   "none",
			retries: "no infrastructure attempt",
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sections, cause := summarise(t, c.files)
			if cause != c.cause {
				t.Errorf("cause line %q, want %q", cause, c.cause)
			}
			for head, want := range c.want {
				if sections[head] != want {
					t.Errorf("section %q:\n%s\nwant:\n%s", head, sections[head], want)
				}
			}
		})
	}
}

// TestTheSummarySaysWhyAUnitFailed: a failed unit's line holds what its records
// say: the tests its summary names, the gates that failed, and the shards' own
// Playwright retries when nothing was merged.
func TestTheSummarySaysWhyAUnitFailed(t *testing.T) {
	sections, cause := summarise(t, map[string]string{
		"distributed/timing.md": timingHead + try("e2e-01", "fail", "1", "node-a", "0.1", "9.0", "fail:1") +
			try("Quality", "fail", "1", "node-b", "0.1", "5.0", "fail:1") +
			try("Stability 1", "fail", "1", "node-c", "0.1", "5.0", "infra:agent-lost") +
			try("Image build", "fail", "1", "node-a", "0.1", "-", "null"),
		"unit-failure-e2e-01.txt": "unit e2e-01: failed with exit status 1\nfailing tests: 2\n" +
			"  junit-e2e-01.xml: a.spec.ts :: opens\n  junit-e2e-01.xml: a.spec.ts :: closes\n",
		"quality-report.txt": "=== crap gate ===\ngate verdict: passed\n=== coverage gate ===\nbelow\ngate verdict: failed\n",
		"junit-e2e-02.xml": `<testsuites><testsuite name="b.spec.ts"><testcase name="shaky" classname="b.spec.ts">` +
			`<flakyFailure message="t" type="FAILURE"></flakyFailure></testcase></testsuite></testsuites>`,
	})
	for head, wants := range map[string][]string{
		"#### failures": {
			"- e2e-01 (test): failed with status 1 on node-a; failing tests: a.spec.ts :: opens; a.spec.ts :: closes",
			"- Quality (gate): failed with status 1 on node-b; failed gates: coverage",
			"- Stability 1 (infrastructure): infrastructure: agent lost on 1 node (node-c)",
			"- Image build: did not end (no outcome)",
		},
		"#### passed on a second node or on Playwright's retry": {"On Playwright's retry:\n\n- b.spec.ts :: shaky"},
	} {
		for _, want := range wants {
			if !strings.Contains(sections[head], want) {
				t.Errorf("section %q lacks %q:\n%s", head, want, sections[head])
			}
		}
	}
	if cause != "cause: test, gate, infrastructure\n" {
		t.Errorf("cause line %q", cause)
	}
}
