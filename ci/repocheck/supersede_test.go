// supersede_test.go pins R4's scheduling rule in the Jenkinsfile: a newer push
// build of a branch ends the older push build ABORTED; every other newer build,
// the nightly (timer) first, waits for the running one and aborts nothing; and a
// push stops neither a nightly nor a parameterized (EXTENDED, MUTATION,
// MUTATION_FULL) build. The lock and the options are checked on the text
// (supersedeProblems, over the committed file and doctored copies), who stops
// whom by running the Jenkinsfile's own functions under Groovy.
package repocheck

import (
	"bufio"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

const turnLock = "\n    lock(resource: \"village-hall-ci/${env.JOB_NAME}\")\n"

// supersedeProblems: the pipeline's options take the branch's turn (a lock named
// after the job; the outer limit counts from the turn, and is no option, which
// could count the wait), and nothing else stops a running build: no
// disableConcurrentBuilds, whose abortPrevious the running build sets and any
// newer build, the timer's too, then applies, and no milestone, which stops
// older builds that pass none, the nightly among them. A push build's Core phase,
// report and notification run inside untilSuperseded, and a superseded build ends ABORTED
// (supersededEndProblems).
func supersedeProblems(jf string) []string {
	var problems []string
	options, _, _ := strings.Cut(cutFrom(jf, "\n  options {\n"), "\n  }\n")
	if !strings.Contains(options, turnLock) || strings.Contains(options, "timeout(") {
		problems = append(problems, "the options do not take the branch's turn (a lock per job) before the outer limit starts")
	}
	for _, l := range jenkinsfileLines(jf) {
		for _, stops := range []string{"disableConcurrentBuilds", "abortPrevious", "milestone"} {
			if strings.Contains(l, stops) {
				problems = append(problems, "line "+l+" lets a newer build of any kind stop a running one")
			}
		}
	}
	core, _ := jenkinsStage(jf, "Core")
	if !strings.Contains(core, "\n          turnTaken = nowMs()\n") {
		problems = append(problems, "Core does not note when the build got its turn, where the outer limit counts from")
	}
	watched := strings.Index(core, "\n          runCore {\n")
	if !strings.Contains(jf, "\ndef runCore(Closure body) {\n  withinOuterLimit { untilSuperseded(body) }\n}\n") {
		watched = -1
	}
	if watched < 0 || watched > strings.Index(core, "publishBranches()") || !strings.HasSuffix(strings.TrimRight(core, " \n}"), "env.CORE_RESULT = results['Quality'] == 'pass' && mapped.every { results[it] == 'pass' } ? 'passing' : 'failing'") {
		problems = append(problems, "the Core phase does not run inside untilSuperseded")
	}
	_, post, _ := strings.Cut(jf, "\n  post {\n    always {\n      script {\n")
	report := strings.Index(post, "\n        untilSuperseded {\n          try {\n            timeout(time: 30, unit: 'MINUTES') {\n")
	if report < 0 || report > strings.Index(post, "node(amd64Label())") {
		problems = append(problems, "the report does not run inside untilSuperseded")
	}
	_, cleanup, _ := strings.Cut(post, "\n    cleanup {\n      script {\n")
	notify := strings.Index(cleanup, "\n        untilSuperseded {\n          // agent none")
	if notify < 0 || notify > strings.Index(cleanup, "node(amd64Label())") || !strings.HasSuffix(strings.TrimRight(cleanup, "\n"), "\n          }\n        }\n      }\n    }\n  }\n}") {
		problems = append(problems, "the notification, the build's last work, does not run inside untilSuperseded")
	}
	return append(problems, supersededEndProblems(jf)...)
}

// supersededEndProblems: a superseded build's steps are interrupted (by the
// watch's failFast; by Jenkins' CancelledCause, "Superseded by #N", on a job
// that still has the old property), so the Jenkinsfile: recognises the stop by
// that cause or by a newer push build of a supersedable build existing
// (isSuperseded, supersededBy), and remembers either sighting; lets it propagate from classify with no retry;
// ends the build ABORTED (endSuperseded) from the attempt that sees the stop,
// from the check after every attempt (no rerun, no verdict) and from
// post { always } before the report, which a superseded build skips so it ends
// before Jenkins kills it; takes the Allure history from the newest build that
// is neither ABORTED nor NOT_BUILT; keeps nowMs() @NonCPS, since the timing
// table a superseded build prints (timingReport, @NonCPS) calls it for an
// attempt still running; and never reads an interruption's result, which the
// script sandbox refuses (FlowInterruptedException.getResult).
func supersededEndProblems(jf string) []string {
	var problems []string
	is, ok := groovyFunction(jf, "boolean isSuperseded()")
	if !ok || !strings.Contains(is, "  if (!supersedeSeen) {\n    try {\n      supersedeSeen = supersedable() && newerPushBuild()\n    } catch (Throwable e) {\n      return false\n    }\n  }\n  return supersedeSeen") {
		problems = append(problems, "isSuperseded() does not test for a newer push build of a supersedable build")
	}
	by, ok := groovyFunction(jf, "boolean supersededBy(Throwable e)")
	if !ok || !strings.Contains(by, "String causes = interruptionCauses(e)\n  if (causes.contains('CancelledCause') || causes.contains('Superseded by')) {\n    supersedeSeen = true\n  }\n  return isSuperseded()") {
		problems = append(problems, "supersededBy() does not recognise abortPrevious's stop")
	}
	status, ok := groovyFunction(jf, "String endStatus(Throwable e, Map a)")
	if !ok || !strings.Contains(status, "if (supersededBy(e) || atOuterLimit(e)) {\n      return null\n    }") {
		problems = append(problems, "endStatus does not let a superseded build's interruption propagate")
	}
	end, ok := groovyFunction(jf, "def endSuperseded()")
	if !ok || !strings.Contains(end, "  }\n  currentBuild.result = 'ABORTED'") {
		problems = append(problems, "endSuperseded() does not set the result ABORTED")
	}
	run, ok := groovyFunction(jf, "def runUnit(Map u)")
	aborted, found := groovyFunction(jf, "def endAborted(Map a, Throwable e)")
	if !ok || !found || !strings.Contains(run, "      if (status == null) {\n        endAborted(a, e)\n        throw e\n") ||
		!strings.Contains(aborted, "  a.outcome = 'aborted'\n") || !strings.Contains(aborted, "  if (supersededBy(e)) {\n    endSuperseded()\n  }") {
		problems = append(problems, "an attempt stopped by a newer build does not end the build ABORTED")
	}
	stop, ok := groovyFunction(jf, "def stopSuperseded(Map u, Map a)")
	if !ok || !strings.Contains(stop, "  if (!isSuperseded()) {\n    return\n  }\n  if (a) {\n    a.outcome = 'aborted'\n  }\n  endSuperseded()\n  results[u.name] = 'fail'\n  error(") ||
		!strings.Contains(run, "    stopSuperseded(u, a)\n    if (a.node) {\n      failed << a.node\n") {
		problems = append(problems, "an attempt a newer build cut short can be rerun or judged")
	}
	// The other units run beside this one: each node() of the wrapper has the
	// check right before it.
	elsewhere, ok := groovyFunction(jf, "def judgeElsewhere(Map u, Map a, String pool, List failed)")
	if !ok || !strings.Contains(run, "  while (true) {\n    stopAtLimit(u)\n    // Another unit may have seen the stop while this one waited to start, was\n    // judged or read the online nodes (R8).\n    stopSuperseded(u, a)\n    a = [n:") ||
		!strings.Contains(run, "        judgeElsewhere(u, a, pool, failed)\n        stopSuperseded(u, a)\n") ||
		!strings.Contains(elsewhere, "      String elsewhere = nextLabel(pool, failed)\n      if (isSuperseded()) {\n        return\n      }\n      waiting[u.name] = 'a node'\n      node(elsewhere) {") {
		problems = append(problems, "a unit asks for a node after another one saw that the build is superseded")
	}
	_, post, _ := strings.Cut(jf, "\n  post {\n    always {\n      script {\n")
	skip := strings.Index(post, "        if (isSuperseded() || currentBuild.currentResult == 'NOT_BUILT') {\n          endSuperseded()\n          echo timingReport()\n          return\n        }\n")
	if skip < 0 || skip > strings.Index(post, "node(amd64Label())") {
		problems = append(problems, "post { always } does not end a superseded build ABORTED before the report")
	}
	history, ok := groovyFunction(jf, "String historyBuild()")
	if !ok || !strings.Contains(history, "(b.result == 'ABORTED' || b.result == 'NOT_BUILT')") ||
		!strings.Contains(post, "selector: historyFrom ? specific(historyFrom) : lastCompleted(),") {
		problems = append(problems, "the Allure history can come from a superseded build, which has none")
	}
	problems = append(problems, fieldGetterProblems(jf)...)
	if !strings.Contains(jf, "\n@NonCPS\nlong nowMs() {") {
		problems = append(problems, "nowMs() is not @NonCPS, so timingReport() (a superseded build's timing table) gets no value back from it")
	}
	if strings.Contains(jf, "e.result") || strings.Contains(jf, ".getResult()") {
		problems = append(problems, "the Jenkinsfile reads an interruption's result, which the sandbox refuses")
	}
	return problems
}

var (
	fieldRE    = regexp.MustCompile(`(?m)^@Field (?:final )?\S+ (\w+)`)
	functionRE = regexp.MustCompile(`(?m)^(?:@NonCPS\n)?\w+ ((?:is|get)\w+)\(\) \{`)
)

// fieldGetterProblems: no @Field has a function that Groovy takes for its
// getter (isX() or getX() for field x), which a read of the field calls
// instead of reading it: isSuperseded() beside a field named superseded
// recursed until a StackOverflowError on a superseded build.
func fieldGetterProblems(jf string) []string {
	functions := map[string]bool{}
	for _, m := range functionRE.FindAllStringSubmatch(jf, -1) {
		functions[m[1]] = true
	}
	var problems []string
	for _, m := range fieldRE.FindAllStringSubmatch(jf, -1) {
		name := strings.ToUpper(m[1][:1]) + m[1][1:]
		for _, getter := range []string{"is" + name, "get" + name} {
			if functions[getter] {
				problems = append(problems, "the field "+m[1]+" is read through the function "+getter+"(), its Groovy getter")
			}
		}
	}
	return problems
}

// TestJenkinsfileSupersedesOlderPushBuilds: the branch's turn, the push
// build's watch, and the stop being kept out of the unit retries.
func TestJenkinsfileSupersedesOlderPushBuilds(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, supersedeProblems, map[string]string{
		"no turn":                        replaceOnce(t, jf, turnLock, "\n"),
		"a turn every branch shares":     replaceOnce(t, jf, turnLock, "\n    lock(resource: \"village-hall-ci\")\n"),
		"the wait counted in the limit":  replaceOnce(t, jf, turnLock, "\n    timeout(time: outerMinutes(), unit: 'MINUTES')"+turnLock),
		"a timer that stops a push":      replaceOnce(t, jf, turnLock, turnLock+"    disableConcurrentBuilds(abortPrevious: supersedable())\n"),
		"a milestone":                    replaceOnce(t, jf, "          turnTaken = nowMs()\n", "          turnTaken = nowMs()\n          milestone(1)\n"),
		"the turn not noted":             replaceOnce(t, jf, "          turnTaken = nowMs()\n", ""),
		"the report not watched":         replaceOnce(t, jf, "        untilSuperseded {\n          try {", "        script {\n          try {"),
		"the notification not watched":   replaceOnce(t, jf, "        untilSuperseded {\n          // agent none", "        script {\n          // agent none"),
		"Core not watched":               replaceOnce(t, jf, "          runCore {\n", "          withinOuterLimit {\n"),
		"runCore does not watch":         replaceOnce(t, jf, "withinOuterLimit { untilSuperseded(body) }", "withinOuterLimit(body)"),
		"a superseded attempt retried":   replaceOnce(t, jf, "    if (supersededBy(e) || atOuterLimit(e)) {", "    if (atOuterLimit(e)) {"),
		"the cause not recognised":       replaceOnce(t, jf, "    supersedeSeen = true\n  }\n  return isSuperseded()", "  }\n  return isSuperseded()"),
		"the cause not remembered":       replaceOnce(t, jf, "    supersedeSeen = true\n  }\n  return isSuperseded()", "    return true\n  }\n  return isSuperseded()"),
		"the newer build not looked for": replaceOnce(t, jf, "supersedeSeen = supersedable() && newerPushBuild()", "supersedeSeen = false"),
		"the newer build not remembered": replaceOnce(t, jf, "supersedeSeen = supersedable() && newerPushBuild()", "return supersedable() && newerPushBuild()"),
		"ends NOT_BUILT from a unit":     replaceOnce(t, jf, "  if (supersededBy(e)) {\n    endSuperseded()\n  }\n", ""),
		"an aborted attempt not ended":   replaceOnce(t, jf, "      if (status == null) {\n        endAborted(a, e)\n", "      if (status == null) {\n"),
		"a cut-short attempt rerun":      replaceOnce(t, jf, "    stopSuperseded(u, a)\n    if (a.node) {", "    if (a.node) {"),
		"a retry of a superseded build":  replaceOnce(t, jf, "    stopSuperseded(u, a)\n    a = [n:", "    a = [n:"),
		"judged on a further node":       replaceOnce(t, jf, "      if (isSuperseded()) {\n        return\n      }\n      waiting", "      waiting"),
		"ends NOT_BUILT outside a unit":  replaceOnce(t, jf, "        if (isSuperseded() || currentBuild.currentResult == 'NOT_BUILT') {\n", "        if (false) {\n"),
		"the report runs, then a kill":   replaceOnce(t, jf, "          echo timingReport()\n          return\n", "          echo timingReport()\n"),
		"never set ABORTED":              replaceOnce(t, jf, "  currentBuild.result = 'ABORTED'\n", ""),
		"ABORTED set as FAILURE":         replaceOnce(t, jf, "  currentBuild.result = 'ABORTED'\n", "  currentBuild.result = 'FAILURE'\n"),
		"history from a superseded":      replaceOnce(t, jf, "(b.result == 'ABORTED' || b.result == 'NOT_BUILT')", "false"),
		"history from the last build":    replaceOnce(t, jf, "selector: historyFrom ? specific(historyFrom) : lastCompleted(),", "selector: lastCompleted(),"),
		"a field isSuperseded() reads":   replaceOnce(t, jf, "@Field boolean supersedeSeen = false", "@Field boolean superseded = false"),
		"nowMs a CPS method":             replaceOnce(t, jf, "@NonCPS\nlong nowMs() {", "long nowMs() {"),
		"reads the refused result":       replaceOnce(t, jf, "    return ended\n  }", "    if (e.result?.toString() == 'ABORTED') {\n      return null\n    }\n    return ended\n  }"),
	})
}

// supersedeScenario is one build of a branch: how it was started (push,
// indexing, timer or user), its parameters and how the newer builds of the
// branch were. Phase: the work the newer builds meet, core or notification (the
// script of post { cleanup }). When: they are there before that work starts,
// appear during it, or after it, once its watch stopped waiting. Stops: a push
// build's newer push build is among them.
type supersedeScenario struct {
	Name   string          `json:"name"`
	Build  string          `json:"build"`
	Params map[string]bool `json:"params"`
	Newer  []string        `json:"newer"`
	Phase  string          `json:"phase"`
	When   string          `json:"when"`
	Stops  bool            `json:"stops"`
}

type supersedeRun struct {
	Jenkinsfile string  `json:"jenkinsfile"`
	Name        string  `json:"name"`
	Ran         bool    `json:"ran"`
	Cut         bool    `json:"cut"`
	Error       *string `json:"error"`
	Result      *string `json:"result"`
	Superseded  bool    `json:"superseded"`
}

var supersedeScenarios = []supersedeScenario{
	{Name: "push, then a push", Build: "push", Newer: []string{"push"}, Stops: true},
	{Name: "push, then the branch indexed", Build: "push", Newer: []string{"indexing"}, Stops: true},
	{Name: "indexed, then a push", Build: "indexing", Newer: []string{"push"}, Stops: true},
	{Name: "a push already there at the turn", Build: "push", Newer: []string{"push"}, When: "before", Stops: true},
	{Name: "the nightly and then a push", Build: "push", Newer: []string{"timer", "push"}, Stops: true},
	{Name: "push alone", Build: "push"},
	{Name: "push, then the nightly", Build: "push", Newer: []string{"timer"}},
	{Name: "push, the nightly there at the turn", Build: "push", Newer: []string{"timer"}, When: "before"},
	{Name: "push, then a build by hand", Build: "push", Newer: []string{"user"}},
	{Name: "nightly, then a push", Build: "timer", Newer: []string{"push"}},
	{Name: "nightly, a push there at the turn", Build: "timer", Newer: []string{"push"}, When: "before"},
	{Name: "EXTENDED, then a push", Build: "user", Params: map[string]bool{"EXTENDED": true}, Newer: []string{"push"}},
	{Name: "MUTATION, then a push", Build: "user", Params: map[string]bool{"MUTATION": true}, Newer: []string{"push"}},
	{Name: "MUTATION_FULL, then a push", Build: "user", Params: map[string]bool{"MUTATION_FULL": true}, Newer: []string{"push"}},
	{Name: "parameterized push cause, then a push", Build: "push", Params: map[string]bool{"EXTENDED": true}, Newer: []string{"push"}},
	{Name: "by hand, then a push", Build: "user", Newer: []string{"push"}},
	{Name: "a push as Core ends", Build: "push", Newer: []string{"push"}, When: "after", Stops: true},
	{Name: "the nightly as Core ends", Build: "push", Newer: []string{"timer"}, When: "after"},
	{Name: "a push during the notification", Phase: "notification", Build: "push", Newer: []string{"push"}, Stops: true},
	{Name: "a push before the notification", Phase: "notification", Build: "push", Newer: []string{"push"}, When: "before", Stops: true},
	{Name: "a push as the notification ends", Phase: "notification", Build: "push", Newer: []string{"push"}, When: "after", Stops: true},
	{Name: "the nightly during the notification", Phase: "notification", Build: "push", Newer: []string{"timer"}},
	{Name: "a push during the nightly's notification", Phase: "notification", Build: "timer", Newer: []string{"push"}},
	{Name: "a push during EXTENDED's notification", Phase: "notification", Build: "user", Params: map[string]bool{"EXTENDED": true}, Newer: []string{"push"}},
	{Name: "the notification alone", Phase: "notification", Build: "push"},
}

// supersedeRuns runs testdata/supersede.groovy over the given Jenkinsfiles and
// returns each one's runs by scenario.
func supersedeRuns(t *testing.T, jenkinsfiles map[string]string) map[string]map[string]supersedeRun {
	t.Helper()
	var names []string
	files := map[string]string{}
	for name, text := range jenkinsfiles {
		names = append(names, name)
		files[name] = text
	}
	scenarios := make([]supersedeScenario, len(supersedeScenarios))
	copy(scenarios, supersedeScenarios)
	for i := range scenarios {
		if scenarios[i].Params == nil {
			scenarios[i].Params = map[string]bool{}
		}
		if scenarios[i].Newer == nil {
			scenarios[i].Newer = []string{}
		}
		if scenarios[i].Phase == "" {
			scenarios[i].Phase = "core"
		}
		if scenarios[i].When == "" {
			scenarios[i].When = "during"
		}
	}
	in, err := json.Marshal(map[string]any{"jenkinsfiles": names, "scenarios": scenarios})
	if err != nil {
		t.Fatal(err)
	}
	probe, err := os.ReadFile("testdata/supersede.groovy")
	if err != nil {
		t.Fatal(err)
	}
	files["supersede.groovy"] = string(probe)
	files["scenarios.json"] = string(in)
	out := runGroovy(t, "supersede.groovy", files)
	runs := map[string]map[string]supersedeRun{}
	lines := bufio.NewScanner(strings.NewReader(out))
	for lines.Scan() {
		_, line, ok := strings.Cut(lines.Text(), "RESULT ")
		if !ok {
			continue
		}
		var r supersedeRun
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("%v: %s", err, line)
		}
		if runs[r.Jenkinsfile] == nil {
			runs[r.Jenkinsfile] = map[string]supersedeRun{}
		}
		runs[r.Jenkinsfile][r.Name] = r
	}
	for _, name := range names {
		if len(runs[name]) != len(scenarios) {
			t.Fatalf("%s: %d runs of %d scenarios:\n%s", name, len(runs[name]), len(scenarios), out)
		}
	}
	return runs
}

// supersedeRunProblems: a build that stops is cut short (or starts nothing when
// the newer push build was there before, or has nothing left to cut when it came
// after) and ends ABORTED; every other build runs its work to the end, unmarked.
func supersedeRunProblems(runs map[string]supersedeRun) []string {
	var problems []string
	for _, sc := range supersedeScenarios {
		r := runs[sc.Name]
		ended := r.Result != nil && *r.Result == "ABORTED" && r.Superseded && r.Error != nil
		switch {
		case sc.Stops && sc.When == "before" && (r.Ran || !ended):
			problems = append(problems, sc.Name+": want no work and ABORTED")
		case sc.Stops && sc.When == "after" && (!r.Ran || r.Cut || !ended):
			problems = append(problems, sc.Name+": want the work done and ABORTED")
		case sc.Stops && sc.When == "" && (!r.Cut || !ended):
			problems = append(problems, sc.Name+": want the work cut short and ABORTED")
		case !sc.Stops && (!r.Ran || r.Cut || r.Result != nil || r.Superseded || r.Error != nil):
			problems = append(problems, sc.Name+": want the build run to its end, unstopped")
		}
	}
	return problems
}

// TestANewerPushBuildStopsAPushBuildOnly: who stops whom, on the committed
// Jenkinsfile and on copies where the wrong build stops it.
func TestANewerPushBuildStopsAPushBuildOnly(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	doctored := map[string]string{
		"timer-supersedes":        replaceOnce(t, jf, "    if (startedByPush(b)) {", "    if (b != null) {"),
		"any-build-stopped":       replaceOnce(t, jf, "return startedByPush(currentBuild) && !parameterized", "return true"),
		"parameterized-stopped":   replaceOnce(t, jf, "return startedByPush(currentBuild) && !parameterized", "return startedByPush(currentBuild)"),
		"only-the-next-looked-at": replaceOnce(t, jf, "b != null; b = b.nextBuild) {", "b != null; b = null) {"),
		"notification-unwatched":  replaceOnce(t, jf, "        untilSuperseded {\n          // agent none", "        timeout(time: 10) {\n          // agent none"),
		"no-last-look":            replaceOnce(t, jf, "done || isSuperseded() }\n      if (isSuperseded()) {", "done || isSuperseded() }\n      if (!done) {"),
		"never-watched":           replaceOnce(t, jf, "waitUntil(initialRecurrencePeriod: 15000, quiet: true) { done || isSuperseded() }\n      if (isSuperseded()) {", "waitUntil(initialRecurrencePeriod: 15000, quiet: true) { done }\n      if (false) {"),
	}
	all := map[string]string{"committed": jf}
	for name, text := range doctored {
		all[name] = text
	}
	runs := supersedeRuns(t, all)
	for _, p := range supersedeRunProblems(runs["committed"]) {
		t.Errorf("the committed Jenkinsfile: %s", p)
	}
	for name := range doctored {
		if len(supersedeRunProblems(runs[name])) == 0 {
			t.Errorf("%s was not caught", name)
		}
	}
}
