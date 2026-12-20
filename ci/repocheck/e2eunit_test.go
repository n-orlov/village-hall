// e2eunit_test.go probes the Jenkinsfile's E2E unit and its timeout policy
// (operator ruling 001-WAVE, task 035): Playwright runs in a unit of its own,
// beside Suite and not inside it, with its own bound; a unit that runs out its
// own bound on a node fails and is not retried while a wait with no node stays
// an infrastructure failure with its retries; Quality reads both units' results
// and names a unit that left none. E2E's bound (board-64) keeps every run in
// testdata/e2e_unit_minutes.json at most 70 % of it and is no larger than the
// smallest multiple of 5 minutes that does. Each property is a pure function of the
// Jenkinsfile text, fed the committed file and doctored copies, as in
// jenkinsfile_test.go.
package repocheck

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// coreUnitDecl returns the text of the Core unit declaration `units << [name:
// '<name>'` up to the next declaration (or the end of the units), comment
// lines left out.
func coreUnitDecl(core, name string) (string, bool) {
	start := strings.Index(core, "units << [name: '"+name+"'")
	if start < 0 {
		return "", false
	}
	rest := core[start+1:]
	end := len(rest)
	for _, stop := range []string{"units << [", "def branches"} {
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

var unitMinutesRE = regexp.MustCompile(`minutes: ([^,]+),`)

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

// e2eUnitProblems: Playwright is not inside Suite and is the whole of E2E,
// Suite's bound is 45 (120 EXTENDED) and E2E's one whole number of minutes on
// every build (its value is e2eHeadroomProblems' to judge, from measured runs).
func e2eUnitProblems(jf string) []string {
	var problems []string
	core, _ := jenkinsStage(jf, "Core")
	suite, ok := coreUnitDecl(core, "Suite")
	if !ok {
		return []string{"Core has no Suite unit"}
	}
	e2e, ok := coreUnitDecl(core, "E2E")
	if !ok {
		return []string{"Core has no E2E unit"}
	}
	if !strings.Contains(suite, "script: 'BOARD_CI_PLAYWRIGHT=skip ci/run.sh ci/suite.sh'") {
		problems = append(problems, "Suite does not ask ci/suite.sh to skip Playwright (BOARD_CI_PLAYWRIGHT=skip)")
	}
	if strings.Contains(suite, "BOARD_CI_PLAYWRIGHT=only") || strings.Contains(strings.ToLower(suite), "npx") {
		problems = append(problems, "Suite still runs Playwright")
	}
	if !strings.Contains(e2e, "script: 'BOARD_CI_PLAYWRIGHT=only ci/run.sh ci/suite.sh'") {
		problems = append(problems, "E2E does not run only the Playwright step (BOARD_CI_PLAYWRIGHT=only)")
	}
	if m := unitMinutesRE.FindStringSubmatch(suite); m == nil || m[1] != "nightly ? 120 : 45" {
		problems = append(problems, "Suite's bound is not 45 minutes (120 EXTENDED)")
	}
	if e2eBound(jf) <= 0 {
		problems = append(problems, "E2E's bound is not one whole number of minutes on push and EXTENDED builds alike")
	}
	if !strings.Contains(e2e, "signal: 'E2E'") {
		problems = append(problems, "E2E does not signal Quality")
	}
	// The ruling's still-banned list: nothing in the pipeline shards or
	// parallelises Playwright, or retries it (ci/suite.sh runs it once).
	for _, banned := range []string{"--shard", "fullyParallel", "--workers", "--retries", "--repeat-each", "--timeout"} {
		if strings.Contains(jf, banned) {
			problems = append(problems, "the Jenkinsfile passes "+banned+" to Playwright")
		}
	}
	return problems
}

func TestJenkinsfileRunsPlaywrightInItsOwnUnit(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, e2eUnitProblems, map[string]string{
		"Playwright inside Suite":     replaceOnce(t, jf, "BOARD_CI_PLAYWRIGHT=skip ci/run.sh ci/suite.sh", "ci/run.sh ci/suite.sh"),
		"E2E running everything":      replaceOnce(t, jf, "BOARD_CI_PLAYWRIGHT=only ci/run.sh ci/suite.sh", "ci/run.sh ci/suite.sh"),
		"an E2E bound by build kind":  replaceOnce(t, jf, "name: 'E2E', minutes: 60,", "name: 'E2E', minutes: nightly ? 120 : 60,"),
		"a Suite bound of 60":         replaceOnce(t, jf, "minutes: nightly ? 120 : 45, cpus: 4, signal: 'Suite'", "minutes: nightly ? 120 : 60, cpus: 4, signal: 'Suite'"),
		"a Suite bound of 120 always": replaceOnce(t, jf, "minutes: nightly ? 120 : 45, cpus: 4, signal: 'Suite'", "minutes: 120, cpus: 4, signal: 'Suite'"),
		"E2E not signalling Quality":  replaceOnce(t, jf, "signal: 'E2E'", "signal: 'Other'"),
		"a sharded Playwright":        replaceOnce(t, jf, "BOARD_CI_PLAYWRIGHT=only ci/run.sh ci/suite.sh", "BOARD_CI_PLAYWRIGHT=only ci/run.sh ci/suite.sh --shard=1/2"),
	})
}

// e2eUnitTable is testdata/e2e_unit_minutes.json: the E2E unit's measured run
// minutes per build of main, a cut run at the bound that cut it.
type e2eUnitTable struct {
	Headroom float64 `json:"headroom_fraction"`
	Runs     []struct {
		Build   int     `json:"build"`
		Kind    string  `json:"kind"`
		Minutes float64 `json:"minutes"`
		Cut     bool    `json:"cut"`
	} `json:"runs"`
}

func readE2EUnitTable(t *testing.T) e2eUnitTable {
	t.Helper()
	var tb e2eUnitTable
	if err := json.Unmarshal([]byte(readRepoFile(t, "ci", "repocheck", "testdata", "e2e_unit_minutes.json")), &tb); err != nil {
		t.Fatal(err)
	}
	return tb
}

// e2eBound is the E2E unit's minutes in Core, or 0 when it is not one whole
// number (an expression that differs by build kind among them).
func e2eBound(jf string) int {
	core, _ := jenkinsStage(jf, "Core")
	e2e, ok := coreUnitDecl(core, "E2E")
	if !ok {
		return 0
	}
	m := unitMinutesRE.FindStringSubmatch(e2e)
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// e2eHeadroomProblems (board-64): every recorded E2E run at most the table's
// headroom fraction of E2E's bound, and the bound no larger than the smallest
// multiple of 5 minutes that keeps them all inside it. The cap keeps the
// intent of the fixed bound it replaced (task 035 pinned 40 and refused 45,
// 120 and 180): a slower suite is measured and recorded here, not hidden under
// a bound padded past what the runs need.
func e2eHeadroomProblems(jf string, tb e2eUnitTable) []string {
	if tb.Headroom <= 0 || tb.Headroom > 1 {
		return []string{"the E2E table has no usable headroom fraction"}
	}
	if len(tb.Runs) == 0 {
		return []string{"the E2E table records no runs"}
	}
	bound := e2eBound(jf)
	if bound <= 0 {
		return []string{"the Jenkinsfile states no whole-number bound for E2E"}
	}
	var problems []string
	slowest := 0.0
	for _, r := range tb.Runs {
		if r.Build <= 0 || r.Minutes <= 0 {
			problems = append(problems, fmt.Sprintf("an E2E run has no build or minutes: %+v", r))
			continue
		}
		slowest = math.Max(slowest, r.Minutes)
		if limit := tb.Headroom * float64(bound); r.Minutes > limit {
			cut := ""
			if r.Cut {
				cut = ", cut at its bound"
			}
			problems = append(problems, fmt.Sprintf("E2E on #%d (%s%s) took %.1f minutes, over %.0f %% of its %d-minute bound (%.1f)", r.Build, r.Kind, cut, r.Minutes, 100*tb.Headroom, bound, limit))
		}
	}
	if most := int(math.Ceil(slowest/tb.Headroom/5-1e-9)) * 5; len(problems) == 0 && bound > most {
		problems = append(problems, fmt.Sprintf("E2E's %d-minute bound is padded past %d, the smallest multiple of 5 minutes that keeps its slowest recorded run (%.1f) within %.0f %%", bound, most, slowest, 100*tb.Headroom))
	}
	return problems
}

// TestE2EUnitKeepsHeadroomUnderItsBound (board-64): #57 (EXTENDED) and #58
// (nightly) cut E2E at its 40-minute bound with 3 and 17 of 1993 tests unrun;
// full runs took up to 38.2 minutes. The check fails on that old bound and on
// 55 (a cut run's 40 minutes is 73 % of it), and on a padded 65, 120 or 180,
// and the committed bound keeps every recorded run within 70 %.
func TestE2EUnitKeepsHeadroomUnderItsBound(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	tb := readE2EUnitTable(t)
	for _, p := range e2eHeadroomProblems(jf, tb) {
		t.Errorf("the committed Jenkinsfile: %s", p)
	}
	bound := func(n string) string {
		return replaceOnce(t, jf, fmt.Sprintf("name: 'E2E', minutes: %d,", e2eBound(jf)), "name: 'E2E', minutes: "+n+",")
	}
	for n, want := range map[string]string{
		"40":  "E2E on #57 (EXTENDED MUTATION_FULL, f88f11c, cut at its bound) took 40.0 minutes, over 70 % of its 40-minute bound",
		"55":  "E2E on #58 (nightly, f88f11c, cut at its bound) took 40.0 minutes, over 70 % of its 55-minute bound",
		"45":  "E2E on #55 (EXTENDED MUTATION_FULL) took 38.2 minutes, over 70 % of its 45-minute bound",
		"65":  "E2E's 65-minute bound is padded past 60",
		"120": "E2E's 120-minute bound is padded past 60",
		"180": "E2E's 180-minute bound is padded past 60",
	} {
		if got := strings.Join(e2eHeadroomProblems(bound(n), tb), "\n"); !strings.Contains(got, want) {
			t.Errorf("an E2E bound of %s: got %q, want it to name %q", n, got, want)
		}
	}
	// A slower run recorded is caught on the committed bound.
	slow := tb
	slow.Runs = append(append(slow.Runs[:0:0], tb.Runs...), tb.Runs[0])
	slow.Runs[len(slow.Runs)-1].Build, slow.Runs[len(slow.Runs)-1].Minutes = 99, 43
	if got := strings.Join(e2eHeadroomProblems(jf, slow), "\n"); !strings.Contains(got, "E2E on #99") {
		t.Errorf("a 43-minute run keeps its headroom: %q", got)
	}
	for name, doctored := range map[string]e2eUnitTable{
		"no headroom fraction": {Runs: tb.Runs},
		"no runs":              {Headroom: tb.Headroom},
	} {
		if len(e2eHeadroomProblems(jf, doctored)) == 0 {
			t.Errorf("%s was not caught", name)
		}
	}
	if got := e2eHeadroomProblems(bound("nightly ? 120 : 60"), tb); len(got) == 0 {
		t.Error("an E2E bound that differs by build kind was not caught")
	}
}

// timeoutPolicyProblems: a unit that ran out its own bound on a node is a
// failure that runUnit does not retry, before it reaches the branch that decides on a rerun;
// a wait with no node is infrastructure and keeps its retries.
func timeoutPolicyProblems(jf string) []string {
	var problems []string
	classify := functionBody(jf, "String classify(Throwable e, Map a) {")
	if !strings.Contains(classify, "return a.node ? 'fail:timeout' : 'infra:no-node'") {
		problems = append(problems, "classify does not make a timeout on a node a failure and one with no node an infrastructure failure")
	}
	if strings.Contains(classify, "infra:timeout") {
		problems = append(problems, "classify still calls a unit's own timeout infrastructure")
	}
	run := functionBody(jf, "def runUnit(Map u) {")
	own := strings.Index(run, "if (a.outcome == 'fail:timeout') {")
	rerun := strings.Index(run, "if (!again) {")
	if own < 0 {
		problems = append(problems, "runUnit has no branch for a unit's own timeout")
	} else {
		branch := run[own:]
		if end := strings.Index(branch, "\n    }\n"); end >= 0 {
			branch = branch[:end]
		}
		if !strings.Contains(branch, "results[u.name] = 'fail'") || !strings.Contains(branch, "error(") {
			problems = append(problems, "a unit's own timeout does not fail the unit")
		}
		if strings.Contains(branch, "continue") || strings.Contains(branch, "rerun = true") {
			problems = append(problems, "a unit's own timeout is retried")
		}
		if rerun >= 0 && own > rerun {
			problems = append(problems, "the own-timeout branch comes after the rerun branch, which would rerun it")
		}
	}
	if strings.Contains(run, "45 + u.minutes") {
		problems = append(problems, "queue wait is capped at the unit's bound plus 45 minutes again, not at 30 (queuecap_test.go pins the cap)")
	}
	if !strings.Contains(run, "infra++") || !strings.Contains(run, "if (infra >= 3 || attempts.size() >= maxAttempts) {") {
		problems = append(problems, "infrastructure failures no longer keep their retries")
	}
	return problems
}

func TestJenkinsfileDoesNotRetryAUnitsOwnTimeout(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, timeoutPolicyProblems, map[string]string{
		"own timeout counted as infra": replaceOnce(t, jf, "return a.node ? 'fail:timeout' : 'infra:no-node'", "return a.node ? 'infra:timeout' : 'infra:no-node'"),
		"no-node timeout not infra":    replaceOnce(t, jf, "return a.node ? 'fail:timeout' : 'infra:no-node'", "return 'fail:timeout'"),
		"no own-timeout branch":        replaceOnce(t, jf, "if (a.outcome == 'fail:timeout') {", "if (a.outcome == 'fail:never') {"),
		"own timeout rerun":            replaceOnce(t, jf, "      results[u.name] = 'fail'\n      error(\"${u.name}: timed out", "      rerun = true\n      continue\n      results[u.name] = 'fail'\n      error(\"${u.name}: timed out"),
		"infra retries dropped":        replaceOnce(t, jf, "if (infra >= 3 || attempts.size() >= maxAttempts) {", "if (true) {"),
	})
}

// qualityReadsBothUnitsProblems: Quality waits for and unstashes both Suite's
// and E2E's results, and a unit that left no stash is named.
func qualityReadsBothUnitsProblems(jf string) []string {
	var problems []string
	core, _ := jenkinsStage(jf, "Core")
	i := strings.Index(core, "stage('Quality') {")
	if i < 0 {
		return []string{"Core has no Quality stage"}
	}
	quality := core[i:]
	for _, want := range []string{
		"signals['Suite'] == true && signals['E2E'] == true",
		"needs: ['res-suite', 'res-e2e', 'res-image', 'image', 'web-dist']",
		"def lost = ['Suite', 'E2E', 'Image'].findAll { !stashedUnits[it] }",
		"error('Quality: no results to read from ' + lost.join(', ')",
	} {
		if !strings.Contains(quality, want) {
			problems = append(problems, "Quality lacks "+want)
		}
	}
	if !strings.Contains(jf, "stashedUnits[u.name] = true") {
		problems = append(problems, "runUnit does not record which units stashed their results")
	}
	return problems
}

func TestJenkinsfileQualityReadsBothSuiteAndE2E(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, qualityReadsBothUnitsProblems, map[string]string{
		"Quality not waiting for E2E": replaceOnce(t, jf, " && signals['E2E'] == true", ""),
		"no E2E stash read":           replaceOnce(t, jf, "'res-suite', 'res-e2e',", "'res-suite',"),
		"no Suite stash read":         replaceOnce(t, jf, "'res-suite', 'res-e2e',", "'res-e2e',"),
		"a missing stash not named":   replaceOnce(t, jf, "error('Quality: no results to read from '", "error('Quality: failed'"),
		"stashes not recorded":        strings.ReplaceAll(jf, "stashedUnits[u.name] = true", ""),
	})
}

// partialResultsProblems: an attempt cut off before its stash (its own bound,
// a lost agent) archives the logs and JUnit files its command wrote so far,
// since the post report wipes ci-results in the same workspace and E2E's first
// run is otherwise the only record of which tests failed.
func partialResultsProblems(jf string) []string {
	var problems []string
	run := functionBody(jf, "def runUnit(Map u) {")
	if !strings.Contains(run, "a.stashed = true") {
		problems = append(problems, "runUnit does not record that an attempt stashed")
	}
	i := strings.Index(run, "if (!a.stashed && a.outcome == null) {")
	if i < 0 {
		return append(problems, "runUnit does not archive an attempt cut off before its stash")
	}
	if !strings.Contains(run[i:], "archiveArtifacts artifacts: 'ci-results/*.log, ci-results/junit-*.xml") {
		problems = append(problems, "a cut-off attempt does not archive its logs and JUnit files")
	}
	return problems
}

func TestJenkinsfileArchivesACutOffUnitsPartialResults(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, partialResultsProblems, map[string]string{
		"stash not recorded": replaceOnce(t, jf, "              a.stashed = true\n", ""),
		"no archive branch":  replaceOnce(t, jf, "if (!a.stashed && a.outcome == null) {", "if (false) {"),
		"logs not archived":  replaceOnce(t, jf, "archiveArtifacts artifacts: 'ci-results/*.log, ci-results/junit-*.xml", "archiveArtifacts artifacts: 'ci-results/none"),
	})
}

// cutUnitStashProblems (task 006): an attempt cut off before its stash also stashes
// what its command wrote, with a note naming how it was cut, so Quality and the report
// read the partial JUnit files (ci/qualitycheck's units gate) instead of a missing
// stash; and the E2E unit writes a partial JUnit file as tests end, since Playwright's
// own file only exists once its run ends.
func cutUnitStashProblems(jf, config, suite string) []string {
	var problems []string
	run := functionBody(jf, "def runUnit(Map u) {")
	i := strings.Index(run, "if (!a.stashed && a.outcome == null) {")
	if i < 0 {
		return append(problems, "runUnit has no branch for an attempt cut off before its stash")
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
	if !strings.Contains(suite, `E2E_PARTIAL_JUNIT="$playwright_partial"`) || !strings.Contains(suite, `playwright_partial="$outdir/junit-playwright-partial.xml"`) {
		problems = append(problems, "ci/suite.sh does not point the partial JUnit reporter at junit-playwright-partial.xml")
	}
	return problems
}

func TestJenkinsfileStashesACutOffUnitsPartialResults(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	config := readRepoFile(t, "e2e/playwright.config.ts")
	suite := readRepoFile(t, "ci/suite.sh")
	if problems := cutUnitStashProblems(jf, config, suite); len(problems) > 0 {
		t.Fatalf("%s", strings.Join(problems, "\n"))
	}
	for name, mutated := range map[string][3]string{
		"no cut note":        {replaceOnce(t, jf, "ci-results/unit-cut-${slug(u.name)}.txt\n", "ci-results/none\n"), config, suite},
		"no partial stash":   {replaceOnce(t, jf, "stash name: 'res-' + slug(u.name), includes: 'ci-results/**',\n                        excludes", "stash name: 'none', includes: 'x',\n                        excludes"), config, suite},
		"no reporter":        {jf, replaceOnce(t, config, "'./partial-junit-reporter.ts'", "'./none.ts'"), suite},
		"reporter not wired": {jf, config, replaceOnce(t, suite, `E2E_PARTIAL_JUNIT="$playwright_partial"`, "E2E_NONE=1")},
	} {
		if len(cutUnitStashProblems(mutated[0], mutated[1], mutated[2])) == 0 {
			t.Errorf("%s: the probe did not notice", name)
		}
	}
}
