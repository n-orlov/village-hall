// unitresults_test.go probes what a unit that was cut leaves behind: an attempt
// cut off before its stash keeps and archives what its command wrote, and a
// cut e2e shard has a partial JUnit file the merge reads. Each property is a
// pure function of the Jenkinsfile and script text, fed the committed files and
// doctored copies, as in jenkinsfile_test.go. It also holds the helpers that
// find a unit's declaration and a function's body.
package repocheck

import (
	"strings"
	"testing"
)

// coreUnitDecl returns the text of the unit declaration `units << [name:
// '<name>'` up to the next declaration (or the end of the units), comment
// lines left out.
func coreUnitDecl(core, name string) (string, bool) {
	start := strings.Index(core, "units << [name: '"+name+"'")
	if start < 0 {
		return "", false
	}
	rest := core[start+1:]
	end := len(rest)
	for _, stop := range []string{"units << [", "return units"} {
		if i := strings.Index(rest, stop); i >= 0 && i < end {
			end = i
		}
	}
	var code []string
	for _, l := range strings.Split(core[start:start+1+end], "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "//") {
			code = append(code, l)
		}
	}
	return strings.Join(code, "\n"), true
}

// lanesBody is the body of laneUnits(), where the map's lanes are declared.
func lanesBody(jf string) string { return functionBody(jf, "List laneUnits() {") }

// webUnitDecl is the Core stage's declaration of the Web UI unit.
func webUnitDecl(jf string) (string, bool) {
	core, _ := jenkinsStage(jf, "Core")
	i := strings.Index(core, "def webUI = [name: 'Web UI',")
	j := strings.Index(core, "def before = ")
	if i < 0 || j < i {
		return "", false
	}
	return core[i:j], true
}

// functionBody returns the text of the Jenkinsfile function whose signature
// starts with sig, up to the next top-level function or the pipeline.
func functionBody(jf, sig string) string {
	i := strings.Index(jf, sig)
	if i < 0 {
		return ""
	}
	rest := jf[i+len(sig):]
	end := len(rest)
	if j := strings.Index(rest, "\n}\n"); j >= 0 {
		end = j
	}
	return rest[:end]
}

// partialResultsProblems: an attempt cut off before its stash (its own bound,
// a lost agent) archives the logs and JUnit files its command wrote so far,
// since the post report wipes ci-results in the same workspace and E2E's first
// run is otherwise the only record of which tests failed.
func partialResultsProblems(jf string) []string {
	var problems []string
	if !strings.Contains(functionBody(jf, "def tryUnit(Map u, Map a, int bound) {"), "a.stashed = true") {
		problems = append(problems, "tryUnit does not record that a try stashed")
	}
	run := functionBody(jf, "def cleanUpTry(Map u, Map a, int bound) {")
	i := strings.Index(run, "if (!a.stashed && (a.stage == 'run' || a.status == 'bound')) {")
	if i < 0 {
		return append(problems, "cleanUpTry does not archive a try cut off before its stash")
	}
	if !strings.Contains(run[i:], "archiveArtifacts artifacts: 'ci-results/*.log, ci-results/junit-*.xml") {
		problems = append(problems, "a cut-off attempt does not archive its logs and JUnit files")
	}
	return problems
}

func TestJenkinsfileArchivesACutOffUnitsPartialResults(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, partialResultsProblems, map[string]string{
		"stash not recorded": replaceOnce(t, jf, "      a.stashed = true\n", ""),
		"no archive branch":  replaceOnce(t, jf, "if (!a.stashed && (a.stage == 'run' || a.status == 'bound')) {", "if (false) {"),
		"logs not archived":  replaceOnce(t, jf, "archiveArtifacts artifacts: 'ci-results/*.log, ci-results/junit-*.xml", "archiveArtifacts artifacts: 'ci-results/none"),
	})
}

// cutUnitStashProblems (task 006): an attempt cut off before its stash also stashes
// what its command wrote, with a note naming how it was cut, so Quality and the report
// read the partial JUnit files (ci/qualitycheck's units gate) instead of a missing
// stash; and an e2e shard writes a partial JUnit file as tests end, since
// Playwright's own file only exists once its run ends.
func cutUnitStashProblems(jf, config, shard string) []string {
	var problems []string
	run := functionBody(jf, "def cleanUpTry(Map u, Map a, int bound) {")
	i := strings.Index(run, "if (!a.stashed && (a.stage == 'run' || a.status == 'bound')) {")
	if i < 0 {
		return append(problems, "cleanUpTry has no branch for a try cut off before its stash")
	}
	branch := run[i:]
	for _, want := range []string{"unit-cut-${slug(u.name)}.txt", "stash name: 'res-' + slug(u.name)", "stashedUnits[u.name] = true"} {
		if !strings.Contains(branch, want) {
			problems = append(problems, "a cut-off attempt does not keep its results: no "+want)
		}
	}
	if !strings.Contains(config, "'./partial-junit-reporter.ts'") {
		problems = append(problems, "e2e/playwright.config.ts has no partial JUnit reporter")
	}
	if !strings.Contains(shard, `"E2E_PARTIAL_JUNIT=$sub_outdir/junit-$id-partial.xml"`) {
		problems = append(problems, "ci/shard.sh does not point the partial JUnit reporter at junit-<id>-partial.xml")
	}
	return problems
}

func TestJenkinsfileStashesACutOffUnitsPartialResults(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	config := readRepoFile(t, "e2e/playwright.config.ts")
	shard := readRepoFile(t, "ci/shard.sh")
	if problems := cutUnitStashProblems(jf, config, shard); len(problems) > 0 {
		t.Fatalf("%s", strings.Join(problems, "\n"))
	}
	for name, mutated := range map[string][3]string{
		"no cut note":        {replaceOnce(t, jf, "ci-results/unit-cut-${slug(u.name)}.txt\n", "ci-results/none\n"), config, shard},
		"no partial stash":   {replaceOnce(t, jf, "stash name: 'res-' + slug(u.name), includes: 'ci-results/**',\n              excludes", "stash name: 'none', includes: 'x',\n              excludes"), config, shard},
		"no reporter":        {jf, replaceOnce(t, config, "'./partial-junit-reporter.ts'", "'./none.ts'"), shard},
		"reporter not wired": {jf, config, replaceOnce(t, shard, `"E2E_PARTIAL_JUNIT=$sub_outdir/junit-$id-partial.xml"`, "E2E_NONE=1")},
	} {
		if len(cutUnitStashProblems(mutated[0], mutated[1], mutated[2])) == 0 {
			t.Errorf("%s: the probe did not notice", name)
		}
	}
}
