package perf

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// verdictRun is one run of a row: a perf.json and a load samples file of
// testdata/verdict.
type verdictRun struct{ report, load string }

// quiet is a run whose load stayed within the ceiling, busy one over it, and
// blind one that left no samples.
func quiet(report string) verdictRun { return verdictRun{report, "load-quiet.txt"} }
func busy(report string) verdictRun  { return verdictRun{report, "load-busy.txt"} }
func blind(report string) verdictRun { return verdictRun{report, "load-absent.txt"} }

// verdictFiles copies a row's fixtures into a directory of its own, since the
// judge writes each perf.json back, and returns the -run arguments. A report
// with no fixture is a run that left no perf.json.
func verdictFiles(t *testing.T, runs []verdictRun) (args, reports []string) {
	t.Helper()
	dir := t.TempDir()
	for i, r := range runs {
		run := filepath.Join(dir, "run"+string(rune('1'+i)))
		if err := os.Mkdir(run, 0o750); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(run)
		if err != nil {
			t.Fatal(err)
		}
		report := filepath.Join(run, "perf.json")
		load := filepath.Join(run, "load.txt")
		for from, to := range map[string]string{r.report: "perf.json", r.load: "load.txt"} {
			data, err := os.ReadFile(filepath.Join("testdata", "verdict", from))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := root.WriteFile(to, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := root.Close(); err != nil {
			t.Fatal(err)
		}
		args = append(args, "-run", report+","+load)
		reports = append(reports, report)
	}
	return args, reports
}

func TestVerdictOverUpToThreeRuns(t *testing.T) {
	const (
		green, red, redBudget, again = 0, 1, ExitBudget, ExitAgain
		now                          = "GET /api/v1/now p99"
		cli                          = "vh now p95"
		rss                          = "idle RSS after the idle wait"
		sse                          = "slowest SSE client's wait for the published event"
	)
	rows := []struct {
		name string
		runs []verdictRun
		exit int
		out  []string // lines or parts of lines the output holds
		not  []string // and ones it does not
		// the judge's -final and -harness
		final   bool
		harness string
	}{
		{name: "within limits", runs: []verdictRun{quiet("within.json")}, exit: green,
			out: []string{"perf: green (1 of 3 runs)"}, not: []string{"advisory", "FAIL"}},
		{name: "breached on one phone and not on the next", runs: []verdictRun{quiet("now-first.json"), quiet("within.json")}, exit: green,
			out: []string{"advisory: " + now + " (limit 115 ms): run 1 141.7 ms, breached; run 2 72.6 ms", "perf: green (2 of 3 runs)"},
			not: []string{"FAIL"}},
		{name: "breached on both", runs: []verdictRun{quiet("now-first.json"), quiet("now-second.json")}, exit: redBudget,
			out: []string{"FAIL: " + now + " (limit 115 ms): run 1 141.7 ms, breached; run 2 163.2 ms, breached", "perf: red (2 of 3 runs)"}},
		{name: "breached over the ceiling and then clean", runs: []verdictRun{busy("now-first.json"), quiet("within.json")}, exit: green,
			out: []string{"advisory: " + now, "run 1 141.7 ms, breached (load over the ceiling); run 2 72.6 ms"}},
		{name: "breached over the ceiling three times", runs: []verdictRun{busy("now-and-cli.json"), busy("now-and-cli.json"), busy("now-and-cli.json")}, exit: green,
			out: []string{
				"advisory: " + now + " (limit 115 ms): run 1 149.5 ms, breached (load over the ceiling); run 2 149.5 ms",
				"advisory: " + cli + " (limit 115 ms): run 1 131.8 ms, breached (load over the ceiling); run 2 131.8 ms",
				"perf: green (3 of 3 runs)",
			}, not: []string{"FAIL"}},
		{name: "a gate unmeasured once and measured in the next run", runs: []verdictRun{quiet("unmeasured.json"), quiet("within.json")}, exit: green,
			out: []string{"advisory: slowest SSE client's wait for the published event (limit 5000 ms): run 1 not measured; run 2 1630.5 ms"}},
		{name: "a gate unmeasured twice", runs: []verdictRun{quiet("unmeasured.json"), quiet("unmeasured.json")}, exit: red,
			out: []string{"FAIL: slowest SSE client's wait for the published event (limit 5000 ms): run 1 not measured; run 2 not measured"}},

		{name: "two different gates breach within the ceiling", runs: []verdictRun{quiet("now-first.json"), quiet("attention.json")}, exit: green,
			out: []string{"advisory: " + now, "advisory: GET /api/v1/attention p99"}, not: []string{"FAIL"}},
		{name: "a first breached run alone", runs: []verdictRun{quiet("now-first.json")}, exit: again,
			out: []string{"unconfirmed: " + now, "perf: another run on another node is needed (1 of 3 runs)"}},
		{name: "one clean run over the ceiling", runs: []verdictRun{busy("within.json")}, exit: green,
			out: []string{"run 1: load untrusted (max load1 17.35 over 2 samples, ceiling 12)", "perf: green (1 of 3 runs)"}},

		{name: "a first run breached over the ceiling", runs: []verdictRun{busy("now-first.json")}, exit: again},
		{name: "one breach within the ceiling after one over it", runs: []verdictRun{busy("now-first.json"), quiet("now-second.json")}, exit: again},
		{name: "one breach within the ceiling and two over it", runs: []verdictRun{busy("now-first.json"), busy("now-first.json"), quiet("now-second.json")}, exit: green,
			out: []string{"advisory: " + now}},
		{name: "breaches within the ceiling on either side of a run over it", runs: []verdictRun{quiet("now-first.json"), busy("within.json")}, exit: green},
		{name: "two breaches within the ceiling around one over it", runs: []verdictRun{quiet("now-first.json"), busy("now-first.json"), quiet("now-second.json")}, exit: redBudget},
		{name: "idle RSS breached once", runs: []verdictRun{quiet("rss.json")}, exit: again},
		{name: "idle RSS breached twice within the ceiling", runs: []verdictRun{quiet("rss.json"), quiet("rss.json")}, exit: red,
			out: []string{"FAIL: " + rss + " (limit 40000000 bytes): run 1 47185920 bytes, breached; run 2 47185920 bytes, breached"}},
		{name: "idle RSS breached twice over the ceiling", runs: []verdictRun{busy("rss.json"), busy("rss.json")}, exit: again,
			out: []string{"unconfirmed: " + rss}, not: []string{"FAIL"}},
		{name: "idle RSS breached over the ceiling three times", runs: []verdictRun{busy("rss.json"), busy("rss.json"), busy("rss.json")}, exit: green,
			out: []string{"advisory: " + rss, "run 3 47185920 bytes, breached (load over the ceiling)"}, not: []string{"FAIL"}},
		{name: "idle RSS breached twice within the ceiling after one over it", runs: []verdictRun{busy("rss.json"), quiet("rss.json"), quiet("rss.json")}, exit: red},
		{name: "a gate unmeasured twice over the ceiling", runs: []verdictRun{busy("unmeasured.json"), busy("unmeasured.json")}, exit: again, not: []string{"FAIL"}},
		{name: "a gate unmeasured over the ceiling and then within it", runs: []verdictRun{busy("unmeasured.json"), quiet("unmeasured.json")}, exit: again, not: []string{"FAIL"}},
		{name: "a gate unmeasured over the ceiling three times", runs: []verdictRun{busy("unmeasured.json"), busy("unmeasured.json"), busy("unmeasured.json")}, exit: green,
			out: []string{"advisory: " + sse, "run 3 not measured (load over the ceiling)"}, not: []string{"FAIL"}},
		{name: "no load samples once", runs: []verdictRun{blind("within.json")}, exit: again,
			out: []string{"run 1: load unknown"}},
		{name: "no load samples twice", runs: []verdictRun{blind("within.json"), blind("within.json")}, exit: red,
			out: []string{"FAIL: load samples: unknown in 2 runs"}},
		{name: "a breach without samples and again within the ceiling", runs: []verdictRun{blind("now-first.json"), quiet("now-second.json")}, exit: again,
			out: []string{"unconfirmed: " + now + " (limit 115 ms): run 1 141.7 ms, breached (load unknown); run 2 163.2 ms, breached"}},
		{name: "a breach without samples and twice within the ceiling", runs: []verdictRun{blind("now-first.json"), quiet("now-first.json"), quiet("now-second.json")}, exit: redBudget},
		{name: "no perf.json once", runs: []verdictRun{quiet("absent.json")}, exit: again,
			out: []string{"run 1: no perf report"}},
		{name: "no perf.json and then a clean run", runs: []verdictRun{quiet("absent.json"), quiet("within.json")}, exit: green},
		{name: "no perf.json twice", runs: []verdictRun{quiet("absent.json"), quiet("absent.json")}, exit: red},
		{name: "no perf.json twice over the ceiling", runs: []verdictRun{busy("absent.json"), busy("absent.json")}, exit: again},
		{name: "no perf.json over the ceiling three times", runs: []verdictRun{busy("absent.json"), busy("absent.json"), busy("absent.json")}, exit: red,
			out: []string{"FAIL: perf report: none in 3 runs"}},
		{name: "no gate measured over the ceiling twice", runs: []verdictRun{busy("nothing.json"), busy("nothing.json")}, exit: again, not: []string{"FAIL"}},
		{name: "no gate measured over the ceiling three times", runs: []verdictRun{busy("nothing.json"), busy("absent.json"), busy("nothing.json")}, exit: red,
			out: []string{"FAIL: measurements: no gate was measured in 3 runs"}},

		// -final: the unit's tries are used up, so fewer than three runs answer.
		{name: "a breach and no try left", runs: []verdictRun{quiet("now-first.json")}, final: true, exit: green,
			out: []string{"advisory: " + now + " (limit 115 ms): run 1 141.7 ms, breached", "perf: green (1 of 3 runs)"}},
		{name: "a breach over the ceiling and no try left", runs: []verdictRun{busy("now-first.json")}, final: true, exit: green,
			out: []string{"advisory: " + now}},
		{name: "breached on both and no try left", runs: []verdictRun{quiet("now-first.json"), quiet("now-second.json")}, final: true, exit: redBudget},
		{name: "no load samples and no try left", runs: []verdictRun{blind("within.json")}, final: true, exit: red,
			out: []string{"FAIL: load samples: unknown in 1 runs"}},
		{name: "no perf.json and no try left", runs: []verdictRun{quiet("absent.json")}, final: true, exit: red,
			out: []string{"FAIL: perf report: none in 1 runs"}},
		{name: "no gate measured and no try left", runs: []verdictRun{busy("nothing.json"), busy("absent.json")}, final: true, exit: red,
			out: []string{"FAIL: measurements: no gate was measured in 2 runs"}},
		{name: "one run without samples beside a breach and no try left", runs: []verdictRun{blind("within.json"), quiet("now-first.json")}, final: true, exit: green,
			out: []string{"advisory: " + now}},

		// -harness: the last run's harness failed. A gate it left unmeasured says
		// so itself; with every gate measured it is a failure of its own.
		{name: "a failed harness with every gate measured", runs: []verdictRun{quiet("within.json")}, harness: "1", exit: red,
			out: []string{"FAIL harness: exit status 1 although every gate was measured"}},
		{name: "a failed harness beside an unmeasured gate", runs: []verdictRun{quiet("unmeasured.json")}, harness: "1", exit: again,
			not: []string{"FAIL"}},
		{name: "a failed harness without a report", runs: []verdictRun{quiet("absent.json")}, harness: "1", exit: again,
			not: []string{"FAIL"}},
		{name: "a harness that ran", runs: []verdictRun{quiet("within.json")}, harness: "0", exit: green},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			args, _ := verdictFiles(t, row.runs)
			if row.final {
				args = append(args, "-final")
			}
			if row.harness != "" {
				args = append(args, "-harness", row.harness)
			}
			var stdout, stderr bytes.Buffer
			if got := RunJudge(args, &stdout, &stderr); got != row.exit {
				t.Errorf("exit %d, want %d\n%s%s", got, row.exit, &stdout, &stderr)
			}
			for _, want := range row.out {
				if !strings.Contains(stdout.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, &stdout)
				}
			}
			for _, not := range row.not {
				if strings.Contains(stdout.String(), not) {
					t.Errorf("output holds %q:\n%s", not, &stdout)
				}
			}
		})
	}
}

// The judge marks each perf.json it could read, and the last one carries the
// verdict ci/cause.sh reads.
func TestVerdictWritesTheReportsBack(t *testing.T) {
	args, reports := verdictFiles(t, []verdictRun{busy("now-first.json"), quiet("now-first.json"), quiet("now-second.json")})
	var stdout, stderr bytes.Buffer
	if got := RunJudge(args, &stdout, &stderr); got != ExitBudget {
		t.Fatalf("exit %d, want %d\n%s%s", got, ExitBudget, &stdout, &stderr)
	}
	read := func(path string) Report {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		r, err := decodeReport(data)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if first := read(reports[0]); first.LoadCase != CaseUntrusted || first.TimingBreach || !first.Passed {
		t.Errorf("run 1: case %q, passed %v, timing_breach %v", first.LoadCase, first.Passed, first.TimingBreach)
	}
	if last := read(reports[2]); last.LoadCase != CaseTrusted || !last.TimingBreach || last.Passed {
		t.Errorf("run 3: case %q, passed %v, timing_breach %v", last.LoadCase, last.Passed, last.TimingBreach)
	}
}

func TestVerdictRefusesWhatItCannotRead(t *testing.T) {
	for name, args := range map[string][]string{
		"four runs":              {"-run", "a,b", "-run", "a,b", "-run", "a,b", "-run", "a,b"},
		"a run without samples":  {"-run", "perf.json"},
		"a run without a report": {"-run", ",load.txt"},
		"-run beside -dir":       {"-run", "a,b", "-dir", "x"},
		"-run beside -load":      {"-run", "a,b", "-load", "x"},
		"-final without -run":    {"-final"},
		"-harness without -run":  {"-harness", "1", "-dir", "x"},
	} {
		var stdout, stderr bytes.Buffer
		if got := RunJudge(args, &stdout, &stderr); got != 2 {
			t.Errorf("%s: exit %d, want 2 (usage)\n%s", name, got, &stderr)
		}
	}
	if s := (&runList{{"a", "b"}}).String(); !strings.Contains(s, "a b") {
		t.Errorf("runList reads %q", s)
	}
}

// A perf.json that cannot be written back fails the unit, whatever the answer.
func TestVerdictFailsWhenAReportCannotBeWrittenBack(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only file")
	}
	args, reports := verdictFiles(t, []verdictRun{quiet("within.json")})
	if err := os.Chmod(reports[0], 0o400); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if got := RunJudge(args, &stdout, &stderr); got != 1 || !strings.Contains(stdout.String(), "FAIL perf.json") {
		t.Errorf("exit %d, want 1\n%s", got, &stdout)
	}
}
