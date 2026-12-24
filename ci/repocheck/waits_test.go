package repocheck

import (
	"bufio"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// R4: Quality and the report start only when every unit of the map has ended,
// passed or failed, the extended lane's units included. testdata/waits.groovy
// runs the whole pipeline block and records what had ended when each started.

type waitScenario struct {
	Name   string            `json:"name"`
	Params map[string]any    `json:"params"`
	Env    map[string]string `json:"env"`
	Timer  bool              `json:"timer"`
	// Failed names units that end in failure; every other one passes.
	Failed []string `json:"failed"`
	// Lost names units that left no stash.
	Lost []string `json:"lost"`
	// Ref is the last full mutation run's number, which an incremental plan
	// reuses; empty when there is none.
	Ref string `json:"ref"`
	// Tries are how each try of the Mutation plan unit ends ("passes" or a
	// fault of testdata/waits.groovy): the Jenkinsfile's own runUnit runs it.
	// Plan is the plan file its command writes.
	Tries []string `json:"tries"`
	Plan  string   `json:"plan"`
}

type waitRun struct {
	Name string              `json:"name"`
	Ran  []string            `json:"ran"`
	At   map[string][]string `json:"at"`
	// Needs are the stashes each unit that ran unstashes first.
	Needs map[string][]string `json:"needs"`
	// PlanTries are the outcomes of the Mutation plan's tries (Tries).
	PlanTries   []string `json:"planTries"`
	Result      string   `json:"result"`
	Description string   `json:"description"`
}

func runWaits(t *testing.T, jenkinsfile string, scenarios []waitScenario) map[string]waitRun {
	t.Helper()
	in, err := json.Marshal(scenarios)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := os.ReadFile("testdata/waits.groovy")
	if err != nil {
		t.Fatal(err)
	}
	out := runGroovy(t, "waits.groovy", map[string]string{
		"waits.groovy":     string(probe),
		"scenarios.json":   string(in),
		"shards.json":      readRepoFile(t, "ci", "shards.json"),
		"attempt-class.sh": readRepoFile(t, "ci", "attempt-class.sh"),
		"node-label.sh":    readRepoFile(t, "ci", "node-label.sh"),
		"Jenkinsfile":      jenkinsfile,
	})
	runs := map[string]waitRun{}
	lines := bufio.NewScanner(strings.NewReader(out))
	lines.Buffer(nil, 1<<22)
	for lines.Scan() {
		_, line, found := strings.Cut(lines.Text(), "RESULT ")
		if !found {
			continue
		}
		var r waitRun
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

// waitScenarios are the builds the waits are held in: a push build, one where
// lanes failed, an extended one (full mutation) with and without failures, a
// diff-mode mutation build, and the two of branchScenarios.
func waitScenarios() []waitScenario {
	extended := map[string]any{"EXTENDED": true}
	failed := []string{"go-01", "Lint", "Vitest", "Allure smoke", "Deployed check", "Release dry run"}
	return []waitScenario{
		{Name: "push"},
		{Name: "push with failed lanes", Failed: failed},
		{Name: "push with no image", Failed: []string{"Image build"}},
		{Name: "extended", Params: extended},
		{Name: "extended with failed units", Params: extended, Failed: append([]string{"Stability 2", "Mutation cli", "Mutation Stryker", "Mutation gate"}, failed...)},
		{Name: "nightly", Timer: true},
		{Name: "diff", Params: map[string]any{"MUTATION": true}},
		branchScenarios()[0],
		branchScenarios()[1],
	}
}

// branchScenarios are a branch's builds that start one of the two kinds without
// the other: Stability or mutation.
func branchScenarios() []waitScenario {
	branch := map[string]string{"BRANCH_NAME": "feature"}
	return []waitScenario{
		{Name: "branch full mutation", Env: branch, Params: map[string]any{"MUTATION_FULL": true}},
		{Name: "branch extended", Env: branch, Params: map[string]any{"EXTENDED": true}},
	}
}

// secondKinds are the Stability and mutation units a scenario's build starts.
// EXTENDED counts as the nightly's mutation on main only.
func secondKinds(sc waitScenario) []string {
	var units []string
	if sc.Params["EXTENDED"] == true || sc.Timer {
		units = append(units, markedStability...)
	}
	onMain := sc.Env["BRANCH_NAME"] == ""
	switch {
	case sc.Params["MUTATION_FULL"] == true || sc.Timer || (sc.Params["EXTENDED"] == true && onMain):
		units = append(append(units, markedFullUnits...), "Mutation gate")
	case sc.Params["MUTATION"] == true:
		units = append(append(units, markedDiffUnits...), "Mutation gate")
	}
	return units
}

// waitedFor are the units a scenario's Quality and report wait for.
func waitedFor(sc waitScenario, shards []string) []string {
	want := append([]string{"Lint", "Vitest", "Allure smoke", "Two builds", "Image build"}, shards...)
	// The two checks do not run without an image to check.
	if !slices.Contains(sc.Failed, "Image build") {
		want = append(want, "Deployed check", "Release dry run")
	}
	return append(want, secondKinds(sc)...)
}

// kindProblems are the Stability and mutation units a build started that it
// should not have, and those it should have and did not.
func kindProblems(sc waitScenario, ran []string) []string {
	var problems []string
	want := secondKinds(sc)
	for _, unit := range ran {
		second := strings.HasPrefix(unit, "Stability ") || strings.HasPrefix(unit, "Mutation ")
		if second && !slices.Contains(want, unit) {
			problems = append(problems, sc.Name+": "+unit+" starts")
		}
	}
	for _, unit := range want {
		if !slices.Contains(ran, unit) {
			problems = append(problems, sc.Name+": "+unit+" does not start")
		}
	}
	return problems
}

func waitProblems(scenarios []waitScenario, runs map[string]waitRun, shards []string) []string {
	var problems []string
	for _, sc := range scenarios {
		run := runs[sc.Name]
		problems = append(problems, kindProblems(sc, run.Ran)...)
		for _, start := range []string{"Quality", "report"} {
			ended, started := run.At[start]
			if !started {
				problems = append(problems, sc.Name+": "+start+" does not start")
				continue
			}
			for _, unit := range waitedFor(sc, shards) {
				if !slices.Contains(ended, unit) {
					problems = append(problems, sc.Name+": "+start+" starts before "+unit+" has ended")
				}
			}
		}
	}
	return problems
}

func TestQualityAndTheReportStartAfterTheWholeMapHasEnded(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	var plan mapPlan
	if err := json.Unmarshal([]byte(readRepoFile(t, "ci", "shards.json")), &plan); err != nil {
		t.Fatal(err)
	}
	var shards []string
	for _, s := range plan.Shards {
		shards = append(shards, s.ID)
	}
	runs := runWaits(t, jf, waitScenarios())
	for _, p := range waitProblems(waitScenarios(), runs, shards) {
		t.Error(p)
	}
	// Perf is after every other unit, and only of a build whose lanes, shards
	// and gates passed; a red mutation gate alone does not cost it its numbers.
	if ended := runs["extended"].At["Perf"]; !slices.Contains(ended, "Quality") || !slices.Contains(ended, "Mutation gate") {
		t.Errorf("Perf starts after %v, want every other unit", ended)
	}
	if _, ran := runs["extended with failed units"].At["Perf"]; ran {
		t.Error("Perf ran in a build with failed units")
	}
	red := runWaits(t, jf, []waitScenario{{Name: "red gate", Params: map[string]any{"EXTENDED": true}, Failed: []string{"Mutation cli", "Mutation gate"}}})["red gate"]
	if _, ran := red.At["Perf"]; !ran {
		t.Error("a red mutation gate kept Perf from running")
	}

	const marker = "  units.each { u -> branches[u.name] = unitBranch(u) }\n  parallel branches\n  return units.collect { it.name } + secondUnits\n"
	// without drops a lane from the map; late starts it after the step at.
	without := func(lane string) string {
		return replaceOnce(t, jf, marker, strings.Replace(marker, "units.each { u -> branches[u.name] = unitBranch(u) }",
			"units.each { u -> if (u.name != '"+lane+"') { branches[u.name] = unitBranch(u) } }", 1))
	}
	late := func(text, lane, at string) string {
		return replaceOnce(t, text, at, at+"unitBranch(laneUnits().find { it.name == '"+lane+"' })()\n")
	}
	const (
		afterQuality = "env.QUALITY_RESULT = results['Quality'] == 'fail' ? 'failing' : 'passing'\n"
		afterReport  = "  cleanup {\n      script {\n"
		beforePerf   = "          def perf = perfUnit()"
		stability    = "if (env.CI_NIGHTLY == 'true') {\n    branches['Stability']"
		mutation     = "if (env.CI_MUTATION == 'true') {\n    branches['Mutation']"
	)
	for name, doctored := range map[string]string{
		"Quality's wait without Lint":            late(without("Lint"), "Lint", afterQuality),
		"the report's wait without Allure smoke": late(without("Allure smoke"), "Allure smoke", afterReport),
		"a wait without the Stability units": replaceOnce(t, replaceOnce(t, jf, stability, "if (false) {\n    branches['Stability']"),
			beforePerf, "          if (env.CI_NIGHTLY == 'true') { runStability() }\n"+beforePerf),
		"a wait without the mutation units": replaceOnce(t, replaceOnce(t, jf, mutation, "if (false) {\n    branches['Mutation']"),
			beforePerf, "          if (env.CI_MUTATION == 'true') { runMutation() }\n"+beforePerf),
		"a wait that needs a lane to have passed": replaceOnce(t, jf, "            stage('Quality') {\n              catchError(",
			"            stage('Quality') {\n              if (mapped.every { results[it] == 'pass' }) catchError("),
	} {
		if len(waitProblems(waitScenarios(), runWaits(t, doctored, waitScenarios()), shards)) == 0 {
			t.Errorf("%s was not caught", name)
		}
	}

	// A copy that starts both kinds in either of a branch's two builds fails.
	for i, doctored := range []string{
		replaceOnce(t, jf, "boolean nightly = params.EXTENDED || timer\n",
			"boolean nightly = params.EXTENDED || params.MUTATION_FULL || timer\n"),
		replaceOnce(t, jf, "boolean nightlyMutation = timer || (params.EXTENDED && env.BRANCH_NAME == 'main')",
			"boolean nightlyMutation = timer || params.EXTENDED"),
	} {
		sc := branchScenarios()[i : i+1]
		if len(waitProblems(sc, runWaits(t, doctored, sc), shards)) == 0 {
			t.Errorf("%s: a copy that starts both kinds was not caught", sc[0].Name)
		}
	}
}

// A Web UI unit that left nothing does not keep Quality's gates from their
// verdicts: Quality does not ask for the stash that is not there.
func TestQualityRunsWithoutTheWebBuildALostUnitDidNotLeave(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	scenarios := []waitScenario{{Name: "built"}, {Name: "lost", Failed: []string{"Web UI"}, Lost: []string{"Web UI"}}}
	runs := runWaits(t, jf, scenarios)
	if got := runs["built"].Needs["Quality"]; !slices.Equal(got, []string{"web-dist"}) {
		t.Errorf("Quality unstashes %v, want web-dist", got)
	}
	lost := runs["lost"]
	if _, started := lost.At["Quality"]; !started || len(lost.Needs["Quality"]) != 0 {
		t.Errorf("with no web build, Quality started: %t, and unstashes %v, want nothing", started, lost.Needs["Quality"])
	}
}
