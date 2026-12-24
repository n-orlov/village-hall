package repocheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The extended lane of R4: the three stability runs are units of their own on
// any pool node, started beside the Go mutation units, neither waiting for the
// other. testdata/shardmap.groovy runs the Jenkinsfile's own runStability and
// runFullMutation through unitBranch, with runUnit replaced by a recorder.

var stabilityNames = []string{"Stability 1", "Stability 2", "Stability 3"}

// mutationUnitProblems holds one mutation unit of a probe run: bound as one,
// reading the web build; Stryker's alone on amd64 under its own memory cap, a
// Go unit on any pool node under a cap that fits an 8 GB node.
func mutationUnitProblems(u mapUnit, pool string) []string {
	var problems []string
	if deref(u.Kind) != "mutation" || u.Bound != 120 || !slices.Equal(u.Needs, []string{"web-dist"}) || len(u.Commands) != 1 {
		return []string{u.Name + " is not a mutation unit"}
	}
	stryker := strings.HasSuffix(u.Name, "Stryker")
	label, memory := pool, " BOARD_CI_MEMORY=5g "
	if stryker {
		label, memory = "("+pool+") && amd64", " BOARD_CI_MEMORY=12g "
	}
	if deref(u.Label) != label {
		problems = append(problems, u.Name+" runs on "+deref(u.Label)+", want "+label)
	}
	if !strings.Contains(" "+u.Commands[0], memory) {
		problems = append(problems, u.Name+" lacks the memory cap"+memory)
	}
	if strings.HasSuffix(u.Commands[0], " 'stryker'") != stryker {
		problems = append(problems, u.Name+" runs Stryker alone only if it is Stryker's unit")
	}
	return problems
}

// extendedProblems holds a run of runStability, then runFullMutation(null):
// three units on pool bound at 60 minutes, the third at go test -parallel 1,
// then every full mutation unit and the gate, none of them waiting for a unit.
func extendedProblems(run mapRun, pool string) []string {
	var problems []string
	if len(run.Parallels) != 2 || !slices.Equal(run.Parallels[0], stabilityNames) || !slices.Equal(run.Parallels[1], markedFullUnits) {
		problems = append(problems, "the stability runs and the mutation units are not each started together")
	}
	if !slices.Equal(run.Returned, stabilityNames) {
		problems = append(problems, "runStability returns "+strings.Join(run.Returned, ",")+", so Perf is not held to all three runs")
	}
	var names []string
	for _, u := range run.Started {
		names = append(names, u.Name)
		if deref(u.After) != "" || deref(u.Signal) != "" {
			problems = append(problems, u.Name+" waits for "+deref(u.After)+" or raises "+deref(u.Signal))
		}
		i := slices.Index(stabilityNames, u.Name)
		if i < 0 {
			if u.Name != "Mutation gate" {
				problems = append(problems, mutationUnitProblems(u, pool)...)
			}
			continue
		}
		if deref(u.Kind) != "stability" || u.Bound != 60 {
			problems = append(problems, u.Name+" is a "+deref(u.Kind)+" unit bound at "+strconv.Itoa(u.Bound)+" minutes, want a stability run at 60")
		}
		if deref(u.Label) != pool {
			problems = append(problems, u.Name+" asks for "+deref(u.Label)+", want the pool "+pool)
		}
		if !slices.Equal(u.Needs, []string{"web-dist"}) {
			problems = append(problems, u.Name+" does not unstash the web build alone")
		}
		if len(u.Commands) != 1 || strings.Contains(u.Commands[0], "BOARD_STABILITY_PARALLEL=1 ") != (i == 2) {
			problems = append(problems, u.Name+" runs "+strings.Join(u.Commands, "; ")+"; only run 3 is at -parallel 1")
		}
	}
	want := append(append(slices.Clone(stabilityNames), markedFullUnits...), "Mutation gate")
	if !slices.Equal(names, want) {
		problems = append(problems, "started "+strings.Join(names, ",")+", want "+strings.Join(want, ","))
	}
	return problems
}

func TestJenkinsfileRunsEachStabilityRunAsAUnitOfItsOwn(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	runs := runMaps(t, jf, []mapScenario{
		{Name: "extended", Extended: true},
		{Name: "settings", Extended: true, Env: map[string]string{"BOARD_CI_POOL_LABEL": "p"}},
	})
	for _, p := range extendedProblems(runs["extended"], testPool) {
		t.Error(p)
	}
	for _, p := range extendedProblems(runs["settings"], "p") {
		t.Error("the pool from the settings: " + p)
	}
	const unit = "kind: 'stability', label: poolLabel(),"
	const mutation = "return [name: m.name, kind: 'mutation',"
	// The body of runStability, from its own list of units.
	const stability = "  " + stabilityUnits + "\n  def branches = [:]\n  units.each { u -> branches[u.name] = unitBranch(u) }\n  parallel branches\n"
	for name, doctored := range map[string]string{
		"two runs":             replaceOnce(t, jf, ", stabilityUnit(3, 'BOARD_STABILITY_PARALLEL=1 ')]", "]"),
		"no run at -parallel":  replaceOnce(t, jf, "stabilityUnit(3, 'BOARD_STABILITY_PARALLEL=1 ')", "stabilityUnit(3, '')"),
		"amd64 nodes only":     replaceOnce(t, jf, unit, "kind: 'stability', label: amd64Label(),"),
		"the default label":    replaceOnce(t, jf, unit, "kind: 'stability',"),
		"another bound":        replaceOnce(t, jf, unit, "kind: 'mutation', label: poolLabel(),"),
		"runs in series":       replaceOnce(t, jf, stability, strings.Replace(stability, "parallel branches", "branches.each { k, v -> v.call() }", 1)),
		"mutation waits":       replaceOnce(t, jf, mutation, "return [name: m.name, kind: 'mutation', after: 'Stability 1',"),
		"stability waits":      replaceOnce(t, jf, unit, unit+" after: 'Mutation cli',"),
		"the wrapper holds it": replaceOnce(t, jf, "      if (u.after) {\n", "      if (u.kind == 'mutation') {\n        waitUntil(initialRecurrencePeriod: 5000) { signals['Stability'] == true }\n      }\n      if (u.after) {\n"),
	} {
		got := runMaps(t, doctored, []mapScenario{{Name: name, Extended: true}})[name]
		if len(extendedProblems(got, testPool)) == 0 {
			t.Errorf("%s was not caught", name)
		}
	}
}

// TestMutationUnitsRunOnThePoolAndStrykerOnAmd64 runs runFullMutation and
// runDiffMutation: every Go mutation unit may run on any node of the pool
// under a memory cap that fits an 8 GB node, Stryker is a unit of its own on
// amd64, and diff mode holds both, and its gate, to the lines since the base.
func TestMutationUnitsRunOnThePoolAndStrykerOnAmd64(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	runs := runMaps(t, jf, []mapScenario{
		{Name: "full", Extended: true, Env: map[string]string{"BOARD_CI_POOL_LABEL": "p"}},
		{Name: "diff", Diff: true, Env: map[string]string{"BOARD_CI_POOL_LABEL": "p"}},
	})
	var names []string
	for _, u := range runs["full"].Started {
		if !slices.Contains(stabilityNames, u.Name) && u.Name != "Mutation gate" {
			names = append(names, u.Name)
			for _, p := range mutationUnitProblems(u, "p") {
				t.Error(p)
			}
		}
	}
	if !slices.Equal(names, markedFullUnits) {
		t.Errorf("full mode starts %v, want %v", names, markedFullUnits)
	}

	diff := runs["diff"]
	names = nil
	for _, u := range diff.Started {
		names = append(names, u.Name)
	}
	if want := append(slices.Clone(markedDiffUnits), "Mutation gate"); !slices.Equal(names, want) {
		t.Fatalf("diff mode starts %v, want %v", names, want)
	}
	if len(diff.Parallels) != 1 || !slices.Equal(diff.Parallels[0], markedDiffUnits) {
		t.Errorf("diff mode's units do not run side by side: %v", diff.Parallels)
	}
	for _, u := range diff.Started[:2] {
		for _, p := range mutationUnitProblems(u, "p") {
			t.Error(p)
		}
		if len(u.Commands) != 1 || !strings.HasPrefix(u.Commands[0], "BOARD_MUTATION_DIFF=abc1234 ") {
			t.Errorf("%s is not held to the diff: %v", u.Name, u.Commands)
		}
	}
	for i, want := range []string{"ci/quality.json 'go'", "ci/quality.json 'stryker'"} {
		if len(diff.Started[i].Commands) != 1 || !strings.HasSuffix(diff.Started[i].Commands[0], want) {
			t.Errorf("%s runs %v, want %s", diff.Started[i].Name, diff.Started[i].Commands, want)
		}
	}
	gate := "BOARD_MUTATION_DIFF=abc1234 ci/run.sh ci/mutation-merge.sh ci-results/mutation ci/quality.json ci-results/mutation-units/diff ci-results/mutation-units/diff-stryker"
	if c := diff.Started[2].Commands; len(c) != 1 || c[0] != gate {
		t.Errorf("diff mode's gate runs %v, want %s", c, gate)
	}
}

// TestStabilityUnitCommandRunsTheScript runs each unit's own command line
// against a stub ci/stability.sh: one run of the script, its records under a
// directory of the run's own (ci/cause.sh reads them there), run 3 alone at
// -parallel 1, and a failed run fails the unit.
func TestStabilityUnitCommandRunsTheScript(t *testing.T) {
	t.Parallel()
	run := runMaps(t, readRepoFile(t, "Jenkinsfile"), []mapScenario{{Name: "extended", Extended: true}})["extended"]
	if len(run.Started) < 3 {
		t.Fatal("no stability units")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "ci"), 0o755); err != nil {
		t.Fatal(err)
	}
	stub := "#!/bin/sh\necho \"$1 ${BOARD_STABILITY_PARALLEL:-default}\" > \"$TMPDIR/args\"\nexit ${STUB_STATUS:-0}\n"
	if err := os.WriteFile(filepath.Join(root, "ci", "stability.sh"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, u := range run.Started[:3] {
		if len(u.Commands) != 1 {
			t.Fatalf("%s runs %d commands", u.Name, len(u.Commands))
		}
		for status, fails := range map[string]bool{"0": false, "1": true} {
			cmd := exec.Command("sh", "-c", u.Commands[0])
			cmd.Dir = root
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "WORKSPACE=" + root, "BOARD_CI_OUT=ci-results", "STUB_STATUS=" + status}
			out, err := cmd.CombinedOutput()
			if (err != nil) != fails {
				t.Errorf("%s with the script exiting %s: %v\n%s", u.Name, status, err, out)
			}
		}
		want := "1 default\n"
		if i == 2 {
			want = "1 1\n"
		}
		got, err := os.ReadFile(filepath.Join(root, "ci-results", "stability", "run-"+strconv.Itoa(i+1), "args"))
		if err != nil || string(got) != want {
			t.Errorf("%s: the script got %q (%v), want %q", u.Name, got, err, want)
		}
	}
}
