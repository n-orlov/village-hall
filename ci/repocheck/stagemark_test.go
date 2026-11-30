package repocheck

import (
	"strings"
	"testing"
)

// A Jenkinsfile unit that fails the build must also draw its own stage red in
// the stage view. catchError's stageResult marks the nearest enclosing stage,
// so the mark lands on the stage the unit's catchError runs in:
//   - a unit in a parallel branch (Core's units, the full mutation units) runs
//     in the stage unitBranch opens for it, around unitMarkingStage;
//   - a unit run straight in a declarative stage (Stability runs, Mutation
//     diff, Mutation gate, Perf) marks that stage, and opens no stage of its
//     own: a nested stage takes the mark and leaves the declarative stage
//     green (build 463's Perf failure drew every stage green).

const stageMark = "catchError(buildResult: 'FAILURE', stageResult: 'FAILURE')"

// stageMarkProblems names every listed unit whose failure would not mark its
// stage.
func stageMarkProblems(jf string) []string {
	var problems []string
	bad := func(unit, why string) { problems = append(problems, unit+": "+why) }

	// The one helper the parallel-branch units and the direct units share.
	marking := strings.TrimSpace(functionBody(jf, "def unitMarkingStage(Map u) {"))
	helperOK := strings.HasPrefix(marking, stageMark+" {") && strings.Contains(marking, "runUnit(u)")
	branchBody := functionBody(jf, "def unitBranch(Map u) {")
	branchOK := strings.Contains(branchBody, "stage(u.name) {") && strings.Contains(branchBody, "unitMarkingStage(u)")

	// A unit in a parallel branch: its own stage, marked by the helper.
	core, _ := jenkinsStage(jf, "Core")
	coreBranches := strings.Contains(core, "units.each { u -> branches[u.name] = unitBranch(u) }")
	for _, name := range []string{"Lint", "Web UI", "Suite", "E2E", "Image", "Allure smoke"} {
		switch {
		case !helperOK:
			bad(name, "unitMarkingStage does not run the unit inside "+stageMark)
		case !branchOK:
			bad(name, "unitBranch does not run the unit in its own stage through unitMarkingStage")
		case !coreBranches || !strings.Contains(core, "units << [name: '"+name+"',"):
			bad(name, "Core does not declare the unit and run it through unitBranch")
		}
	}
	full := functionBody(jf, "def runFullMutation(Map plan) {")
	for _, name := range []string{"Mutation ops+logic", "Mutation streams+cli", "Mutation core+base+Stryker"} {
		switch {
		case !helperOK:
			bad(name, "unitMarkingStage does not run the unit inside "+stageMark)
		case !branchOK:
			bad(name, "unitBranch does not run the unit in its own stage through unitMarkingStage")
		case !strings.Contains(jf, "[name: '"+name+"', dir:") || !strings.Contains(full, "branches[u.name] = unitBranch(u)"):
			bad(name, "the full mutation unit does not run through unitBranch")
		}
	}

	// Quality: its own stage, the catchError around the unit.
	quality, _ := jenkinsStage(jf, "Quality")
	if i, j := strings.Index(quality, stageMark), strings.Index(quality, "runUnit([name: 'Quality'"); i < 0 || j < i {
		bad("Quality", "runUnit is not inside "+stageMark+" in the Quality stage")
	}

	// Units run straight in a declarative stage: the helper, and no stage of
	// their own between the declarative stage and the catchError.
	direct := func(unit, declarative, call string) {
		text, ok := jenkinsStage(jf, declarative)
		switch {
		case !ok:
			bad(unit, "there is no "+declarative+" stage")
		case !helperOK:
			bad(unit, "unitMarkingStage does not run the unit inside "+stageMark)
		case !strings.Contains(text, call):
			bad(unit, "the "+declarative+" stage does not run the unit through "+call)
		case strings.Contains(text, "unitBranch(") || strings.Contains(text, "stage(u.name)") || strings.Contains(text, "stage(perf.name)"):
			bad(unit, "it opens a stage inside the declarative "+declarative+" stage, which takes the mark and leaves "+declarative+" green")
		}
	}
	direct("Stability runs", "Stability", "unitMarkingStage(u)")
	direct("Perf", "Perf", "unitMarkingStage(perf)")

	mutation, _ := jenkinsStage(jf, "Mutation")
	if !strings.Contains(mutation, stageMark+" {\n                  runUnit(u)") || strings.Contains(mutation, "stage(u.name)") {
		bad("Mutation diff", "it is not run inside "+stageMark+" straight in the Mutation stage")
	}
	if !strings.Contains(full, stageMark+" {\n    runUnit(gate)") || strings.Contains(full, "stage(gate.name)") {
		bad("Mutation gate", "it is not run inside "+stageMark+" straight in the Mutation stage")
	}

	// The report's flakygate step is in the post section's report.
	if !strings.Contains(jf, stageMark+" {\n                sh 'ci/flakygate.sh") {
		bad("flakygate", "the report's flakygate step is not inside "+stageMark)
	}
	return problems
}

// TestFailingUnitsMarkTheirStage: the units named in stageMarkProblems each
// mark their stage FAILURE when they fail, and removing the marking from any
// one of them is caught.
func TestFailingUnitsMarkTheirStage(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	doctored := map[string]string{
		"the helper marks nothing":               replaceOnce(t, jf, "def unitMarkingStage(Map u) {\n  "+stageMark, "def unitMarkingStage(Map u) {\n  catchError(buildResult: 'FAILURE')"),
		"a branch stage without the helper":      replaceOnce(t, jf, "      unitMarkingStage(u)\n    }\n  }\n}", "      runUnit(u)\n    }\n  }\n}"),
		"Perf in a stage of its own":             replaceOnce(t, jf, "          unitMarkingStage(perf)\n", "          unitBranch(perf).call()\n"),
		"Stability runs in a stage of its own":   replaceOnce(t, jf, "              unitMarkingStage(u)\n              env.STABILITY_RESULT", "              unitBranch(u).call()\n              env.STABILITY_RESULT"),
		"Perf unmarked":                          replaceOnce(t, jf, "          unitMarkingStage(perf)\n", "          runUnit(perf)\n"),
		"Mutation diff unmarked":                 replaceOnce(t, jf, stageMark+" {\n                  runUnit(u)", "catchError(buildResult: 'FAILURE') {\n                  runUnit(u)"),
		"Mutation diff in a stage of its own":    replaceOnce(t, jf, "                catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {\n                  runUnit(u)\n                }\n", "                stage(u.name) {\n                  "+stageMark+" {\n                  runUnit(u)\n                }\n                }\n"),
		"Mutation gate unmarked":                 replaceOnce(t, jf, stageMark+" {\n    runUnit(gate)", "catchError(buildResult: 'FAILURE') {\n    runUnit(gate)"),
		"Mutation gate in a stage of its own":    replaceOnce(t, jf, "  "+stageMark+" {\n    runUnit(gate)\n  }\n", "  stage(gate.name) {\n    "+stageMark+" {\n    runUnit(gate)\n  }\n  }\n"),
		"Quality unmarked":                       replaceOnce(t, jf, "              catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {\n                env.QUALITY_RESULT = 'failing'", "              catchError(buildResult: 'FAILURE') {\n                env.QUALITY_RESULT = 'failing'"),
		"flakygate unmarked":                     replaceOnce(t, jf, stageMark+" {\n                sh 'ci/flakygate.sh", "catchError(buildResult: 'FAILURE') {\n                sh 'ci/flakygate.sh"),
		"full mutation units outside unitBranch": replaceOnce(t, jf, "    branches[u.name] = unitBranch(u)\n  }\n  if (branches)", "    branches[u.name] = { runUnit(u) }\n  }\n  if (branches)"),
		"a Core unit run outside unitBranch":     replaceOnce(t, jf, "units.each { u -> branches[u.name] = unitBranch(u) }", "units.each { u -> branches[u.name] = { runUnit(u) } }"),
	}
	expectProblems(t, jf, stageMarkProblems, doctored)
	// Each named unit is reported by name when its marking goes.
	for _, name := range []string{"Lint", "Web UI", "Suite", "E2E", "Image", "Allure smoke", "Mutation ops+logic", "Mutation streams+cli", "Mutation core+base+Stryker"} {
		got := strings.Join(stageMarkProblems(doctored["the helper marks nothing"]), "\n")
		if !strings.Contains(got, name+": ") {
			t.Errorf("%s is not named when the marking is removed", name)
		}
	}
	for want, key := range map[string]string{"Perf": "Perf in a stage of its own", "Stability runs": "Stability runs in a stage of its own", "Mutation gate": "Mutation gate in a stage of its own", "Mutation diff": "Mutation diff in a stage of its own", "Quality": "Quality unmarked", "flakygate": "flakygate unmarked"} {
		if got := strings.Join(stageMarkProblems(doctored[key]), "\n"); !strings.Contains(got, want+": ") {
			t.Errorf("%s: %s did not name it:\n%s", want, key, got)
		}
	}
}
