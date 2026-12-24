package perf

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// MaxRuns is how many whole Perf runs, each on another node, one verdict takes.
const MaxRuns = 3

// ExitAgain is the judge's status when the runs so far do not decide: Perf has
// to run once more, whole, on another node.
const ExitAgain = 4

// Answer is what the runs of one Perf unit say together.
type Answer string

// The three answers.
const (
	AnswerGreen Answer = "green"
	AnswerRed   Answer = "red"
	AnswerAgain Answer = "another run on another node is needed"
)

// Run is one Perf run: its report and what its load samples say.
type Run struct {
	Report   Report
	NoReport bool // the run left no readable perf.json, so Report is empty
	Load     Load
	LoadErr  error
}

// gateTally is one gate over the runs.
type gateTally struct {
	values  []string // what each run read
	failed  bool     // some run breached it or did not measure it
	counted int      // the runs whose failure counts towards red
	hard    bool     // one of those is not a latency or throughput breach
}

// loadNotes says beside a run's value why its failure does not count.
var loadNotes = map[string]string{
	CaseUntrusted: " (load over the ceiling)",
	CaseUnknown:   " (load unknown)",
}

// add folds run n's check of the gate into the tally. A failure, whatever the
// gate measures and whether it breached its limit or was not measured, counts
// from a run under trusted load alone: a run over the ceiling is no verdict.
func (t *gateTally) add(n int, c ReportCheck, loadCase string) {
	t.values = append(t.values, fmt.Sprintf("run %d %s%s", n, reading(c), loadNotes[loadCase]))
	if c.Pass {
		return
	}
	t.failed = true
	if loadCase == CaseTrusted {
		t.counted++
		t.hard = t.hard || !c.Measured || KindOf(c.Metric) == KindResource
	}
}

// reading is what one run read for a gate, and whether that broke the limit.
func reading(c ReportCheck) string {
	switch {
	case !c.Measured:
		return "not measured"
	case c.Pass:
		return fmtNumber(c.Value) + " " + c.Unit
	}
	return fmtNumber(c.Value) + " " + c.Unit + ", breached"
}

// tally is what the runs add up to.
type tally struct {
	final    bool // no further run can follow these
	runs     int
	noReport int // runs that left no readable perf.json
	empty    int // runs that measured no gate, those without a report among them
	trusted  int // runs whose load was known and within the ceiling
	unknown  int // runs whose load is not known
	clean    int // runs with a known load and every gate within its limit
	gates    []gateTally
}

// add judges run n on its own (which records its load case and checks in its
// report) and folds it into the tally.
func (t *tally) add(w io.Writer, n int, run *Run) {
	Judge(io.Discard, &run.Report, run.Load, run.LoadErr)
	c := run.Report.LoadCase
	loadLineOfRun(w, n, c, run)
	t.runs++
	if run.NoReport {
		t.noReport++
	}
	switch c {
	case CaseTrusted:
		t.trusted++
	case CaseUnknown:
		t.unknown++
	}
	clean, measured := t.fold(n, run.Report.Checks, c)
	if clean && c != CaseUnknown {
		t.clean++
	}
	if !measured {
		t.empty++
	}
}

// fold adds run n's checks to the gate tallies and says whether every gate was
// within its limit and whether any was measured.
func (t *tally) fold(n int, checks []ReportCheck, loadCase string) (within, measured bool) {
	within = true
	for i, ck := range checks {
		t.gates[i].add(n, ck, loadCase)
		within = within && ck.Pass
		measured = measured || ck.Measured
	}
	return within, measured
}

func loadLineOfRun(w io.Writer, n int, c string, run *Run) {
	if c == CaseUnknown {
		_, _ = fmt.Fprintf(w, "run %d: load unknown (%v)\n", n, run.LoadErr)
		return
	}
	_, _ = fmt.Fprintf(w, "run %d: load %s (max load1 %s over %d samples, ceiling %s)\n",
		n, c, fmtNumber(run.Load.Max), run.Load.Rows, fmtNumber(LoadCeiling))
}

// broken says why the runs cannot be judged at all, whatever the gates say, or
// "": two runs without load samples, or MaxRuns runs that all left no report or
// measured no gate. When no run can follow, every run without samples or every
// run without a measurement is enough, however few they are.
func (t *tally) broken() string {
	switch {
	case t.unknown >= 2 || t.all(t.unknown):
		return fmt.Sprintf("load samples: unknown in %d runs, so their breaches cannot be judged", t.unknown)
	case t.noReport >= MaxRuns || t.all(t.noReport):
		return fmt.Sprintf("perf report: none in %d runs, so nothing was ever measured", t.noReport)
	case t.empty >= MaxRuns || t.all(t.empty):
		return fmt.Sprintf("measurements: no gate was measured in %d runs", t.empty)
	}
	return ""
}

// all says whether n counts every run there will ever be.
func (t *tally) all(n int) bool { return t.final && n == t.runs }

// red says whether a gate failed in two runs that count or the runs are broken,
// and whether that is on latency and throughput breaches alone.
func (t *tally) red() (red, budgetOnly bool) {
	red = t.broken() != ""
	budgetOnly = !red
	for _, g := range t.gates {
		if g.counted >= 2 {
			red = true
			budgetOnly = budgetOnly && !g.hard
		}
	}
	return red, red && budgetOnly
}

// answer is the verdict of the tally. Short of red, a run with nothing wrong
// settles it, and so does a second run within the load ceiling (nothing failed
// in both) or the last run there is (MaxRuns runs, or no try left for another).
func (t *tally) answer() (Answer, bool) {
	red, budgetOnly := t.red()
	switch {
	case red:
		return AnswerRed, budgetOnly
	case t.clean > 0 || t.trusted >= 2 || t.runs >= MaxRuns || t.final:
		return AnswerGreen, false
	}
	return AnswerAgain, false
}

// lines writes one line for each gate that failed in any run, with what every
// run read: FAIL when it failed in two runs that count, else advisory on a green
// answer and unconfirmed while another run is owed.
func (t *tally) lines(w io.Writer, a Answer) {
	other := "unconfirmed"
	if a == AnswerGreen {
		other = "advisory"
	}
	for i, g := range t.gates {
		if !g.failed {
			continue
		}
		label := other
		if g.counted >= 2 {
			label = "FAIL"
		}
		_, _ = fmt.Fprintf(w, "%s: %s (limit %s %s): %s\n", label, Gates[i].Name,
			fmtNumber(Gates[i].Max), Gates[i].Unit, strings.Join(g.values, "; "))
	}
	if why := t.broken(); why != "" {
		_, _ = fmt.Fprintf(w, "FAIL: %s\n", why)
	}
}

// Verdict judges one to MaxRuns runs, in the order they ran, and writes what it
// found to w. Red needs one gate that fails (breached or not measured) in two
// runs under trusted load; a run over the load ceiling is no verdict on any
// gate. Two runs without load samples, or MaxRuns runs without a report, are
// red as well, since nothing can judge them. Otherwise the answer is green on
// any run with nothing wrong, on two runs within the ceiling, or after MaxRuns
// runs (what still failed is listed as advisory), and another run before that.
// final says no run can follow: the answer is then green or red. Each run's report is left marked as Judge marks it; the last one's Passed and
// TimingBreach (red on latency or throughput breaches alone) are the verdict's.
func Verdict(w io.Writer, runs []*Run, final bool) Answer {
	t := &tally{final: final, gates: make([]gateTally, len(Gates))}
	for i, run := range runs {
		t.add(w, i+1, run)
	}
	a, budgetOnly := t.answer()
	t.lines(w, a)
	last := &runs[len(runs)-1].Report
	last.Passed, last.TimingBreach = a == AnswerGreen, budgetOnly
	_, _ = fmt.Fprintf(w, "perf: %s (%d of %d runs)\n", a, len(runs), MaxRuns)
	return a
}

// runFiles is one -run argument: a run's perf.json and load samples file.
type runFiles struct{ report, load string }

// runList collects the repeated -run flag.
type runList []runFiles

func (l *runList) String() string { return fmt.Sprint(*l) }

func (l *runList) Set(v string) error {
	report, load, ok := strings.Cut(v, ",")
	if !ok || report == "" {
		return errors.New("want <perf.json>,<load samples file>")
	}
	if len(*l) == MaxRuns {
		return fmt.Errorf("at most %d runs", MaxRuns)
	}
	*l = append(*l, runFiles{report, load})
	return nil
}

// readRun reads a run's two files. A perf.json that is missing or is no report
// leaves an empty report marked NoReport, so every gate of that run is not
// measured, and it says so.
func readRun(w io.Writer, n int, f runFiles) *Run {
	run := &Run{}
	run.Load, run.LoadErr = ReadLoad(f.load)
	data, err := os.ReadFile(f.report)
	if err == nil {
		run.Report, err = decodeReport(data)
	}
	if err != nil {
		run.Report, run.NoReport = Report{}, true
		_, _ = fmt.Fprintf(w, "run %d: no perf report (%v), so no gate was measured\n", n, err)
	}
	return run
}

// runOptions is what the Perf unit knows beyond the runs' files.
type runOptions struct {
	final   bool // no further run can follow (-final)
	harness int  // the exit status of the last run's harness (-harness)
}

// harnessFailed says whether the last run's harness failed at something no gate
// shows: it exited non-zero although its report measured every gate.
func harnessFailed(status int, last *Run) bool {
	if status == 0 || last.NoReport {
		return false
	}
	for _, c := range last.Report.Checks {
		if !c.Measured {
			return false
		}
	}
	return true
}

// judgeRuns reads the runs, judges them together, writes each readable
// perf.json back and returns the exit status: 0 green, 1 red (3 when red on
// latency and throughput breaches alone, ExitBudget), a harness that failed
// with every gate measured or a perf.json that cannot be written back,
// ExitAgain when another run is needed.
func judgeRuns(w io.Writer, files runList, opts runOptions) int {
	runs := make([]*Run, len(files))
	for i, f := range files {
		runs[i] = readRun(w, i+1, f)
	}
	a := Verdict(w, runs, opts.final)
	for i, f := range files {
		if runs[i].NoReport {
			continue
		}
		if err := runs[i].Report.WriteJSON(f.report); err != nil {
			_, _ = fmt.Fprintf(w, "FAIL perf.json: %v\n", err)
			return 1
		}
	}
	last := runs[len(runs)-1]
	if harnessFailed(opts.harness, last) {
		_, _ = fmt.Fprintf(w, "FAIL harness: exit status %d although every gate was measured\n", opts.harness)
		return 1
	}
	return answerStatus(a, last.Report.TimingBreach)
}

func answerStatus(a Answer, budgetOnly bool) int {
	switch {
	case a == AnswerGreen:
		return 0
	case a == AnswerAgain:
		return ExitAgain
	case budgetOnly:
		return ExitBudget
	}
	return 1
}
