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

// A plan is reused only when the Mutation plan unit passed: one that failed
// after its command had made the plan stashed no reused reports for the gate, so
// mutation runs in full. The unit runs through the Jenkinsfile's own runUnit.

type planFailure struct {
	waitScenario
	outcomes []string
	result   string
	full     bool
}

func planFailures() []planFailure {
	nightly := func(name string, tries ...string) waitScenario {
		return waitScenario{Name: name, Timer: true, Ref: "7", Tries: tries, Plan: "mode=incremental\nref=0\nrun=1\nreused=9\ngroup.cli=cli\n"}
	}
	thrice := func(what string) []string { return []string{what, what, what} }
	lost := thrice("infra:agent-lost")
	red := nightly("every stash fails and a unit is red", thrice("stash fails")...)
	red.Failed = []string{"Mutation cli"}
	branch := nightly("extended", thrice("stash fails")...)
	branch.Timer, branch.Params = false, map[string]any{"EXTENDED": true}
	return []planFailure{
		{nightly("every stash fails", thrice("stash fails")...), lost, "SUCCESS", true},
		{branch, lost, "SUCCESS", true},
		{red, lost, "FAILURE", true},
		{nightly("the agent is lost at every stash", thrice("agent lost at the stash")...), lost, "SUCCESS", true},
		{nightly("the bound is reached at every stash", thrice("bound reached at the stash")...), thrice("fail:timeout"), "SUCCESS", true},
		{nightly("a stash fails, then the command", "stash fails", "command fails"), []string{"infra:agent-lost", "fail:1"}, "SUCCESS", true},
		{nightly("the stash step exits 1", "stash finds no disk"), []string{"fail:1"}, "SUCCESS", true},
		{nightly("a stash fails, then the unit passes", "stash fails", "passes"), []string{"infra:agent-lost", "pass"}, "SUCCESS", false},
		{nightly("the unit passes", "passes"), []string{"pass"}, "SUCCESS", false},
	}
}

func planFailureProblems(t *testing.T, jenkinsfile string) []string {
	t.Helper()
	cases := planFailures()
	var scenarios []waitScenario
	for _, c := range cases {
		scenarios = append(scenarios, c.waitScenario)
	}
	runs := runWaits(t, jenkinsfile, scenarios)
	var problems []string
	for _, c := range cases {
		run := runs[c.Name]
		if !slices.Equal(run.PlanTries, c.outcomes) {
			problems = append(problems, c.Name+": the plan's tries end "+strings.Join(run.PlanTries, ", ")+", not "+strings.Join(c.outcomes, ", "))
		}
		if run.Result != c.result {
			problems = append(problems, c.Name+": the build ends "+run.Result+", not "+c.result)
		}
		if _, ran := run.At["Perf"]; !ran {
			problems = append(problems, c.Name+": Perf did not run")
		}
		want, says := []string{"Mutation cli"}, "mutation(incremental: 1 run, 9 reused from #7)"
		if c.full {
			want, says = markedFullUnits, "mutation(full) [the Mutation plan unit made no plan]"
		}
		var ran []string
		for _, unit := range run.Ran {
			if slices.Contains(markedFullUnits, unit) {
				ran = append(ran, unit)
			}
		}
		if !slices.Equal(ran, want) || !slices.Contains(run.Ran, "Mutation gate") {
			problems = append(problems, c.Name+": the mutation units are "+strings.Join(ran, ", ")+", not "+strings.Join(want, ", "))
		}
		if !strings.Contains(run.Description, says) {
			problems = append(problems, c.Name+": the description "+run.Description+" does not say "+says)
		}
	}
	return problems
}

func TestAMutationPlanUnitThatFailsAfterItsPlanWasReadFallsBackToFull(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	for _, p := range planFailureProblems(t, jf) {
		t.Error(p)
	}
	doctored := replaceOnce(t, jf, "if (results[u.name] != 'pass' || !mutationPlanText) {", "if (!mutationPlanText) {")
	if problems := planFailureProblems(t, doctored); len(problems) == 0 {
		t.Error("a plan kept from a failed unit was not caught")
	} else {
		t.Logf("the plan text alone: %s", strings.Join(problems, "\n"))
	}
}
