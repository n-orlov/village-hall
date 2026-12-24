package repocheck

import (
	"slices"
	"strings"
	"testing"
)

// R7, R10: a failed Mutation plan fails no build and mutation runs in full; a
// failed mutation unit or Mutation gate fails the build. Neither stops a Perf
// that is otherwise eligible. testdata/waits.groovy runs the whole pipeline.

type mutationFailure struct {
	waitScenario
	result     string
	full, perf bool
}

func mutationFailures() []mutationFailure {
	extended := map[string]any{"EXTENDED": true}
	plan := []string{"Mutation plan"}
	nightly := func(name, ref string, failed ...string) waitScenario {
		return waitScenario{Name: name, Timer: true, Ref: ref, Failed: failed}
	}
	return []mutationFailure{
		{nightly("plan", "7", plan...), "SUCCESS", true, true},
		{waitScenario{Name: "extended plan", Params: extended, Ref: "7", Failed: plan}, "SUCCESS", true, true},
		{nightly("unit", "", "Mutation cli"), "FAILURE", true, true},
		{nightly("gate", "", "Mutation gate"), "FAILURE", true, true},
		{nightly("plan then Stryker", "7", "Mutation plan", "Mutation Stryker"), "FAILURE", true, true},
		{nightly("plan and a shard", "7", "Mutation plan", "go-01"), "FAILURE", true, false},
		{waitScenario{Name: "diff unit", Params: map[string]any{"MUTATION": true}, Failed: []string{"Mutation diff Stryker"}}, "FAILURE", false, false},
	}
}

func mutationFailureProblems(t *testing.T, jenkinsfile string) []string {
	t.Helper()
	cases := mutationFailures()
	var scenarios []waitScenario
	for _, c := range cases {
		scenarios = append(scenarios, c.waitScenario)
	}
	runs := runWaits(t, jenkinsfile, scenarios)
	var problems []string
	for _, c := range cases {
		run := runs[c.Name]
		if run.Result != c.result {
			problems = append(problems, c.Name+": the build ends "+run.Result+", not "+c.result)
		}
		if _, ran := run.At["Perf"]; ran != c.perf {
			problems = append(problems, c.Name+": Perf runs when it should not, or not when it should")
		}
		if !c.full {
			continue
		}
		for _, unit := range append(slices.Clone(markedFullUnits), "Mutation gate") {
			if !slices.Contains(run.Ran, unit) {
				problems = append(problems, c.Name+": full mutation lacks "+unit)
			}
		}
		if c.Ref != "" && !strings.Contains(run.Description, "mutation(full) [the Mutation plan unit made no plan]") {
			problems = append(problems, c.Name+": the description "+run.Description+" does not say that mutation fell back to full")
		}
	}
	return problems
}

func TestAFailedMutationPlanAloneFailsNoBuildAndMutationKeepsNoPerfBack(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	for _, p := range mutationFailureProblems(t, jf) {
		t.Error(p)
	}
	for name, doctored := range map[string]string{
		"a plan that fails the build": replaceOnce(t, jf, "catchError(buildResult: 'SUCCESS', stageResult: 'FAILURE', catchInterruptions: false)",
			"catchError(buildResult: 'FAILURE', stageResult: 'FAILURE', catchInterruptions: false)"),
		"a gate that stops Perf": replaceOnce(t, jf, "env.CORE_RESULT = results['Quality'] == 'pass' &&",
			"env.CORE_RESULT = results['Mutation gate'] != 'fail' && results['Quality'] == 'pass' &&"),
	} {
		if len(mutationFailureProblems(t, doctored)) == 0 {
			t.Errorf("%s was not caught", name)
		}
	}
}
