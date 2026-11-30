package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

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

// fixtures: one failed build's records for each cause.
var fixtures = map[string]map[string]string{
	"test": {
		"distributed/timing.md": timingHead + row("Suite", "fail", 1, "fail:1") + row("Lint", "pass", 1, "pass"),
	},
	"timing": {
		"distributed/timing.md": timingHead + row("Suite", "pass", 1, "pass") + row("Quality", "fail", 1, "fail:1"),
		"pkgtime.txt":           trustedFail,
		"quality-gates-rc.txt":  "0\n",
	},
	"flaky": {
		"distributed/timing.md": timingHead + row("Suite", "pass", 1, "pass") + row("Quality", "pass", 1, "pass"),
		"flaky-go.txt":          "TestSomething\n",
	},
	"infra": {
		"distributed/timing.md": timingHead + row("E2E", "fail", 1, "infra:no-node") + row("E2E", "fail", 2, "infra:docker") +
			row("E2E", "fail", 3, "infra:agent-lost") + row("Lint", "pass", 1, "pass"),
	},
}

func derive(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		write(t, dir, name, text)
	}
	return Derive(dir)
}

func TestCause(t *testing.T) {
	for _, want := range []string{"test", "timing", "flaky", "infra"} {
		t.Run(want, func(t *testing.T) {
			if got := derive(t, fixtures[want]); got != want {
				t.Fatalf("derived cause %q, want %q", got, want)
			}
		})
	}
}

// Perf checks as ci/perf/judge writes them into perf.json.
const (
	p99Breach     = `{"metric": "now_p99_ms", "measured": true, "value": 31, "pass": false, "detail": "31 ms, over 20 ms"}`
	errorsBreach  = `{"metric": "load_errors", "measured": true, "value": 4, "pass": false, "detail": "4, over 0"}`
	p99Unmeasured = `{"metric": "attention_p99_ms", "measured": false, "pass": false, "detail": "no measurement"}`
	rssBreach     = `{"metric": "idle_rss_bytes", "measured": true, "value": 5e7, "pass": false, "detail": "over 4e7"}`
	renewWithin   = `{"metric": "lease_renew_p99_ms", "measured": true, "value": 3, "pass": true}`
)

// perfFiles: a failed Perf unit whose perf.json the judge failed under the load
// case, with a passing check beside the given ones.
func perfFiles(loadCase string, checks ...string) map[string]string {
	return map[string]string{
		"distributed/timing.md": timingHead + row("Perf", "fail", 1, "fail:1"),
		"perf.json": `{"passed": false, "load_case": "` + loadCase + `", "checks": [` +
			strings.Join(append([]string{renewWithin}, checks...), ", ") + `]}`,
	}
}

func TestCauseTimingBoundaries(t *testing.T) {
	base := fixtures["timing"]
	with := func(name, text string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		if text == "" {
			delete(m, name)
		} else {
			m[name] = text
		}
		return m
	}
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"the gates failed too is a test":     {with("quality-gates-rc.txt", "1\n"), "test"},
		"no gates record is a test":          {with("quality-gates-rc.txt", ""), "test"},
		"an untrusted advisory is a test":    {with("pkgtime.txt", "load: untrusted (max load1 13)\nadvisory: over budget under load 13: x\n"), "test"},
		"load unknown is a test":             {with("pkgtime.txt", "load: unknown\nFAIL load unknown: no samples file\n"), "test"},
		"a passing quality unit is no cause": {with("distributed/timing.md", timingHead+row("Quality", "pass", 1, "pass")), ""},
		"perf latency breach, trusted load":  {perfFiles("trusted", p99Breach), "timing"},
		"perf throughput breach, trusted":    {perfFiles("trusted", errorsBreach), "timing"},
		"perf breach, untrusted load":        {perfFiles("untrusted", p99Breach), "test"},
		"perf breach, unknown load":          {perfFiles("unknown", p99Breach), "test"},
		"perf no measurement, trusted load":  {perfFiles("trusted", p99Unmeasured), "test"},
		"perf breach beside no measurement":  {perfFiles("trusted", p99Breach, p99Unmeasured), "test"},
		"perf idle rss breach, trusted load": {perfFiles("trusted", rssBreach), "test"},
		"perf failed with no failed check":   {perfFiles("trusted"), "test"},
		"perf advisory breach only":          {perfFiles("trusted", `{"metric": "now_p99_ms", "measured": true, "pass": false, "advisory": true}`), "test"},
		"a test beside a timing failure":     {with("distributed/timing.md", timingHead+row("Quality", "fail", 1, "fail:1")+row("Suite", "fail", 1, "fail:2")), "test"},
		"two infra attempts are no cause":    {map[string]string{"distributed/timing.md": timingHead + row("E2E", "fail", 1, "infra:docker") + row("E2E", "fail", 2, "infra:docker")}, ""},
		"an empty flaky list is no cause":    {map[string]string{"flaky-go.txt": "\n"}, ""},
		"leg divergence is flaky":            {map[string]string{"leg-divergence.txt": "scenario\n"}, "flaky"},
		"no records":                         {nil, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := derive(t, c.files); got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
}

func TestRunPrintsOneCauseLine(t *testing.T) {
	dir := t.TempDir()
	for name, text := range fixtures["timing"] {
		write(t, dir, name, text)
	}
	var out, errb bytes.Buffer
	if rc := run([]string{"-dir", dir}, &out, &errb); rc != 0 || out.String() != "cause: timing\n" {
		t.Fatalf("rc %d, stdout %q, stderr %q", rc, out.String(), errb.String())
	}
	out.Reset()
	if rc := run([]string{"-dir", t.TempDir()}, &out, &errb); rc != 0 || out.Len() != 0 {
		t.Fatalf("no records: rc %d, stdout %q", rc, out.String())
	}
	if rc := run([]string{"stray"}, &out, &errb); rc != 2 || !strings.Contains(errb.String(), "usage") {
		t.Fatalf("a stray argument: rc %d, stderr %q", rc, errb.String())
	}
}
