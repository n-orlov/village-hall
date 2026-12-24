package repocheck

import (
	"bufio"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The Perf stage (R12): testdata/perf.groovy runs the Jenkinsfile's own stage.

// perfTry is what one try's stubs exit with: the harness and the judge.
type perfTry struct {
	Harness int `json:"harness"`
	Judge   int `json:"judge"`
}

type perfScenario struct {
	Name   string            `json:"name"`
	Env    map[string]string `json:"env,omitempty"`
	Online []string          `json:"online"`
	Tries  []perfTry         `json:"tries"`
}

type perfRun struct {
	Name      string                       `json:"name"`
	Labels    []string                     `json:"labels"`
	Nodes     []string                     `json:"nodes"`
	Waits     bool                         `json:"waits"`
	Error     *string                      `json:"error"`
	Outcomes  []*string                    `json:"outcomes"`
	Result    *string                      `json:"result"`
	Stashes   map[string]map[string]string `json:"stashes"`
	Unstashed []string                     `json:"unstashed"`
	Judged    string                       `json:"judged"`
	Runs      int                          `json:"runs"`
}

// stubRun stands for ci/run.sh in a try's workspace: the harness writes a
// report that names its node, and the judge writes down its arguments and what
// each file they name holds.
const stubRun = `#!/bin/sh
case "$1" in
ci/perf.sh)
    printf '{"node": "%s"}\n' "$NODE_NAME" >"$2/perf.json"
    exit "$STUB_HARNESS"
    ;;
ci/goexec.sh)
    shift 2
    echo "call $*" >>"$STUB_LOG"
    while [ $# -gt 0 ]; do
        if [ "$1" = -run ]; then
            report=${2%,*}
            load=${2#*,}
            echo "report $report $(cat "$report" 2>/dev/null || echo missing)" >>"$STUB_LOG"
            echo "load $load $(grep -c load1= "$load")" >>"$STUB_LOG"
            shift
        fi
        shift
    done
    echo "perf: the judge on $NODE_NAME"
    exit "$STUB_JUDGE"
    ;;
esac
`

func runPerfStages(t *testing.T, jf string, scenarios []perfScenario) map[string]perfRun {
	t.Helper()
	in, err := json.Marshal(scenarios)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := os.ReadFile("testdata/perf.groovy")
	if err != nil {
		t.Fatal(err)
	}
	out := runGroovy(t, "perf.groovy", map[string]string{
		"perf.groovy":      string(probe),
		"scenarios.json":   string(in),
		"Jenkinsfile":      jf,
		"run.sh":           stubRun,
		"loadsample.sh":    readRepoFile(t, "ci", "loadsample.sh"),
		"attempt-class.sh": readRepoFile(t, "ci", "attempt-class.sh"),
		"node-label.sh":    readRepoFile(t, "ci", "node-label.sh"),
	})
	runs := map[string]perfRun{}
	lines := bufio.NewScanner(strings.NewReader(out))
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		_, line, found := strings.Cut(lines.Text(), "RESULT ")
		if !found {
			continue
		}
		var r perfRun
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("%v in %q", err, line)
		}
		runs[r.Name] = r
	}
	if len(runs) != len(scenarios) {
		t.Fatalf("%d results for %d scenarios:\n%s", len(runs), len(scenarios), out)
	}
	return runs
}

var perfNodes = []string{"node-a", "node-b", "node-c", "node-d"}

// perfPool is the label Perf asks for under the default settings.
const perfPool = "((" + testPool + ") && arm64) && ((" + testPool + ") && (mem-8g || mem-12g || mem-16g || mem-32g || mem-64g))"

// without is perfPool without the nodes.
func without(nodes ...string) string {
	out := "(" + perfPool + ")"
	for _, n := range nodes {
		out += ` && !"` + n + `"`
	}
	return out
}

func outcomes(r perfRun) string {
	var out []string
	for _, o := range r.Outcomes {
		out = append(out, deref(o))
	}
	return strings.Join(out, " ")
}

// judgeCalls splits the stub judge's log into what each call was given.
func judgeCalls(log string) []string {
	return strings.Split(strings.TrimPrefix(log, "call "), "\ncall ")
}

// keptRuns checks that the stash holds the report and the load samples of runs
// 1 to n, each under its run's name, the report the one of that run's node.
func keptRuns(stash map[string]string, nodes []string) []string {
	var problems []string
	for i, node := range nodes {
		n := strconv.Itoa(i + 1)
		if got := stash["ci-results/perf-run-"+n+".json"]; !strings.Contains(got, `"node": "`+node+`"`) {
			problems = append(problems, "perf-run-"+n+".json is not the report of "+node+": "+got)
		}
		if got := stash["ci-results/load-samples-perf-"+n+".txt"]; !strings.Contains(got, "load1=") {
			problems = append(problems, "load-samples-perf-"+n+".txt holds no sample")
		}
	}
	return problems
}

// judgedProblems holds judge call n to the reports and samples of runs 1 to n,
// all of them there, and to -final when it is the last try's.
func judgedProblems(call string, nodes []string, final bool) []string {
	var problems []string
	head, _, _ := strings.Cut(call, "\n")
	if strings.Count(head, "-run ") != len(nodes) || strings.Contains(head, " -final") != final {
		problems = append(problems, "the judge got "+head)
	}
	for i, node := range nodes {
		n := strconv.Itoa(i + 1)
		if !strings.Contains(call, "report ci-results/perf-run-"+n+`.json {"node": "`+node+`"}`) {
			problems = append(problems, "the judge does not read run "+n+" of "+node+":\n"+call)
		}
		if !strings.Contains(call, "load ci-results/load-samples-perf-"+n+".txt ") || strings.Contains(call, "load-samples-perf-"+n+".txt 0") {
			problems = append(problems, "the judge does not read the samples of run "+n+":\n"+call)
		}
	}
	return problems
}

// againProblems: the judge asks for another run twice and then answers red. The
// whole of Perf runs three times, each on a node no try before it used, and
// each run keeps its report and samples under its own name.
func againProblems(r perfRun) []string {
	var problems []string
	want := []string{perfPool, without("node-a"), without("node-a", "node-b")}
	if !slices.Equal(r.Labels, want) {
		problems = append(problems, "asked for "+strings.Join(r.Labels, " | "))
	}
	if !slices.Equal(r.Nodes, perfNodes[:3]) || r.Waits {
		problems = append(problems, "ran on "+strings.Join(r.Nodes, ","))
	}
	if got := outcomes(r); got != "again again fail:1" || deref(r.Result) != "fail" {
		problems = append(problems, "outcomes "+got+", result "+deref(r.Result))
	}
	calls := judgeCalls(r.Judged)
	if len(calls) != 3 {
		return append(problems, "the judge ran "+strconv.Itoa(len(calls))+" times")
	}
	for i, call := range calls {
		problems = append(problems, judgedProblems(call, perfNodes[:i+1], i == 2)...)
	}
	for _, p := range keptRuns(r.Stashes["res-perf"], perfNodes[:3]) {
		problems = append(problems, "res-perf: "+p)
	}
	if got := r.Stashes["res-perf"]["ci-results/perf.json"]; !strings.Contains(got, "node-c") {
		problems = append(problems, "perf.json is not the last run's: "+got)
	}
	if got := r.Stashes["res-perf"]["ci-results/perf-verdict.txt"]; !strings.Contains(got, "perf: the judge on node-c") {
		problems = append(problems, "perf-verdict.txt is not the last judge's: "+got)
	}
	return problems
}

var againScenario = perfScenario{Name: "red", Online: perfNodes, Tries: []perfTry{{0, 4}, {0, 4}, {0, 1}}}

func TestPerfStageRunsAgainOnAnotherNodeAsTheJudgeAsks(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	runs := runPerfStages(t, jf, []perfScenario{
		againScenario,
		{Name: "green at once", Online: perfNodes, Tries: []perfTry{{0, 0}}},
		{Name: "green on the second", Online: perfNodes, Tries: []perfTry{{0, 4}, {0, 0}}},
		{Name: "asked a fourth time", Online: perfNodes, Tries: []perfTry{{0, 4}, {0, 4}, {0, 4}, {0, 0}}},
		{Name: "docker lost between the runs", Online: perfNodes, Tries: []perfTry{{0, 4}, {125, 0}, {0, 3}}},
		{Name: "docker lost first", Online: perfNodes, Tries: []perfTry{{125, 0}, {0, 4}, {0, 0}}},
		{Name: "docker lost twice after a run", Online: perfNodes, Tries: []perfTry{{0, 4}, {125, 0}, {125, 0}}},
		{Name: "one node", Online: perfNodes[:1], Tries: []perfTry{{0, 4}}},
		{Name: "one node and docker lost", Online: perfNodes[:1], Tries: []perfTry{{125, 0}, {0, 0}}},
		{Name: "settings", Env: map[string]string{"BOARD_CI_ARM64_LABEL": "phones", "BOARD_CI_DOCKER_LABEL": "big"},
			Online: perfNodes, Tries: []perfTry{{0, 0}}},
	})
	for _, p := range againProblems(runs["red"]) {
		t.Error(p)
	}

	one := runs["green at once"]
	if !slices.Equal(one.Labels, []string{perfPool}) || outcomes(one) != "pass" || deref(one.Result) != "pass" || one.Runs != 0 {
		t.Errorf("green at once: %+v", one)
	}
	two := runs["green on the second"]
	if !slices.Equal(two.Labels, []string{perfPool, without("node-a")}) || outcomes(two) != "again pass" || deref(two.Result) != "pass" {
		t.Errorf("green on the second: %q %s", two.Labels, outcomes(two))
	}
	for _, p := range keptRuns(two.Stashes["res-perf"], perfNodes[:2]) {
		t.Error("green on the second: " + p)
	}

	four := runs["asked a fourth time"]
	if len(four.Nodes) != 3 || deref(four.Result) != "fail" || outcomes(four) != "again again fail:4" {
		t.Errorf("a unit has 3 tries in all: ran on %v, %s, %s", four.Nodes, outcomes(four), deref(four.Result))
	}

	// An infrastructure failure is one of the 3 tries, is no run for the judge,
	// and the try after it uses a node of its own too.
	between := runs["docker lost between the runs"]
	if want := []string{perfPool, without("node-a"), without("node-a", "node-b")}; !slices.Equal(between.Labels, want) ||
		outcomes(between) != "again infra:docker-unavailable fail:3" {
		t.Errorf("docker lost between the runs: %q %s", between.Labels, outcomes(between))
	}
	if calls := judgeCalls(between.Judged); len(calls) != 2 {
		t.Errorf("docker lost between the runs: the judge ran %d times", len(calls))
	} else {
		for _, p := range judgedProblems(calls[1], []string{"node-a", "node-c"}, true) {
			t.Error("docker lost between the runs: " + p)
		}
	}
	first := runs["docker lost first"]
	if want := []string{perfPool, without("node-a"), without("node-a", "node-b")}; !slices.Equal(first.Labels, want) ||
		outcomes(first) != "infra:docker-unavailable again pass" {
		t.Errorf("docker lost first: %q %s", first.Labels, outcomes(first))
	}
	if calls := judgeCalls(first.Judged); len(calls) != 2 {
		t.Errorf("docker lost first: the judge ran %d times", len(calls))
	} else {
		for _, p := range judgedProblems(calls[1], []string{"node-b", "node-c"}, true) {
			t.Error("docker lost first: " + p)
		}
	}
	// The run the judge saw stays kept when the tries after it are cut off.
	lost := runs["docker lost twice after a run"]
	if deref(lost.Result) != "fail" || lost.Runs != 1 || outcomes(lost) != "again infra:docker-unavailable infra:docker-unavailable" {
		t.Errorf("docker lost twice after a run: %d runs, %s", lost.Runs, outcomes(lost))
	}
	for _, p := range keptRuns(lost.Stashes["perf-runs"], perfNodes[:1]) {
		t.Error("docker lost twice after a run, perf-runs: " + p)
	}

	// Another run waits for a node no try used; an infrastructure retry with no
	// run judged yet may come back to the only node there is (R5).
	alone := runs["one node"]
	if !alone.Waits || !slices.Equal(alone.Labels, []string{perfPool, without("node-a")}) || len(alone.Nodes) != 1 {
		t.Errorf("one node: waits %v, asked for %q, ran on %v", alone.Waits, alone.Labels, alone.Nodes)
	}
	back := runs["one node and docker lost"]
	if back.Waits || !slices.Equal(back.Labels, []string{perfPool, perfPool}) || deref(back.Result) != "pass" {
		t.Errorf("one node and docker lost: %q %s", back.Labels, outcomes(back))
	}
	if got := runs["settings"].Labels; !slices.Equal(got, []string{"(phones) && (big)"}) {
		t.Errorf("Perf under the settings' labels asks for %q", got)
	}
}

// TestPerfStageCheckCatchesAStageThatDoesNotRepeat doctors the Jenkinsfile: the
// properties above are caught when they go.
func TestPerfStageCheckCatchesAStageThatDoesNotRepeat(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	for name, doctored := range map[string]string{
		"no other node asked": replaceOnce(t, jf, "      pool = withoutNodesOf(home, attempts)\n", "      pool = home\n"),
		"one name for every run": replaceOnce(t, jf, `-- ci/run.sh ci/perf.sh "$BOARD_CI_OUT" || rc=$?`,
			"-- ci/run.sh ci/perf.sh \"$BOARD_CI_OUT\" || rc=$?\nrun=1"),
		"earlier runs not brought along": replaceOnce(t, jf, "      unstash 'perf-runs'\n    }\n  }\n  u.body", "      echo 'none'\n    }\n  }\n  u.body"),
		"the last try not final":         replaceOnce(t, jf, "? ' -final' : ''", "? '' : ''"),
	} {
		got := runPerfStages(t, doctored, []perfScenario{againScenario})["red"]
		if len(againProblems(got)) == 0 {
			t.Errorf("%s was not caught", name)
		}
	}
}

// perfPlaceProblems: Perf is one stage after Core, which holds the map and
// Quality, its unit is perfUnit's and no other phase starts it, and it asks for
// an arm64 node of 8 GB or more and names no amd64 one. The report brings the
// earlier runs along before the units' stashes, which are newer, and archives
// each run's report.
func perfPlaceProblems(jf string) []string {
	var problems []string
	if got := strings.Join(topStages(jf), ","); got != "Core,Perf" {
		problems = append(problems, "top-level stages are "+got+", want Core then Perf")
	}
	if n := strings.Count(jf, "perfUnit()"); n != 2 {
		problems = append(problems, "perfUnit() is named "+strconv.Itoa(n)+" times, want its definition and the Perf stage")
	}
	perf, ok := jenkinsStage(jf, "Perf")
	if !ok || !strings.Contains(perf, "def perf = perfUnit()") || !strings.Contains(perf, "unitMarkingStage(perf)") {
		problems = append(problems, "the Perf stage does not run perfUnit()")
	}
	label := functionBody(jf, "String perfLabel() {")
	if !strings.Contains(label, "arm64Label()") || !strings.Contains(label, "dockerLabel()") || strings.Contains(label, "amd64") {
		problems = append(problems, "perfLabel() is not the arm64 nodes of 8 GB or more: "+label)
	}
	if !strings.Contains(functionBody(jf, "Map perfUnit() {"), "label: perfLabel()") {
		problems = append(problems, "the Perf unit does not ask for perfLabel()")
	}
	runs, units := strings.Index(jf, "unstash 'perf-runs'\n                    } catch"), strings.Index(jf, "for (String name : attemptLog")
	if runs < 0 || units < runs {
		problems = append(problems, "the report does not unstash the earlier Perf runs before the units' stashes")
	}
	if !strings.Contains(jf, "ci-results/perf-run-*.json, ci-results/distributed/**") {
		problems = append(problems, "the report does not archive each run's perf.json")
	}
	return problems
}

func TestPerfRunsOnAnArm64NodeAfterEveryOtherUnit(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, perfPlaceProblems, map[string]string{
		"on amd64":     replaceOnce(t, jf, "name: 'Perf', minutes: 30, label: perfLabel()", "name: 'Perf', minutes: 30"),
		"any size":     replaceOnce(t, jf, "return '(' + arm64Label() + ') && (' + dockerLabel() + ')'", "return arm64Label()"),
		"in the map":   replaceOnce(t, jf, "  def branches = extendedBranches()\n", "  units << perfUnit()\n  def branches = extendedBranches()\n"),
		"not restored": replaceOnce(t, jf, "unstash 'perf-runs'\n                    } catch", "echo 'no'\n                    } catch"),
		"not archived": replaceOnce(t, jf, " ci-results/perf-run-*.json,", ""),
	})
}
