package repocheck

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The one way a unit takes a node (R5): runUnit, with its bound, its retries
// and its labels. Each property is a pure function of the Jenkinsfile text,
// held on the committed file and lost on a doctored copy; the two shell halves
// (ci/unit-step.sh, ci/shard.sh's Go alarm) are run.

var (
	anyNodeRE     = regexp.MustCompile(`\bnode\s*[({]`)
	literalNodeRE = regexp.MustCompile(`\bnode\s*\(\s*(label:\s*)?['"]`)
)

// codeCount counts the matches of re that are code, not a comment or a string.
func codeCount(t *jfTree, text string, re *regexp.Regexp) int {
	n := 0
	at := strings.Index(t.src, text)
	if at < 0 {
		return 0
	}
	for _, m := range re.FindAllStringIndex(text, -1) {
		if t.code[at+m[0]] {
			n++
		}
	}
	return n
}

// literalLabelProblems: no node() holds a literal label.
func literalLabelProblems(jf string) []string {
	t := parseJenkinsfile(jf)
	if t.err != "" {
		return []string{"the Jenkinsfile does not parse: " + t.err}
	}
	var problems []string
	for _, m := range literalNodeRE.FindAllStringIndex(jf, -1) {
		if t.code[m[0]] {
			problems = append(problems, "line "+strconv.Itoa(t.line(m[0]))+": node() holds a literal label")
		}
	}
	return problems
}

// wrapperNodes are the node() calls the pipeline may hold, by the text each is
// in: runUnit's, the judging of a try whose node was lost, and the two
// housekeeping nodes of post (the report and the notification), which are no
// units.
var wrapperNodes = []struct {
	where, sig string
	calls      []string
}{
	{"runUnit", "def runUnit(Map u) {", []string{"node(label) {"}},
	{"judgeElsewhere", "def judgeElsewhere(Map u, Map a, String pool, List failed) {", []string{"node(elsewhere) {"}},
	{"post", "\n  post {\n", []string{"node(poolLabel()) {", "node(poolLabel()) {"}},
}

// bypassProblems: every node() is the wrapper's, so a unit that takes a node
// by itself is found.
func bypassProblems(jf string) []string {
	t := parseJenkinsfile(jf)
	if t.err != "" {
		return []string{"the Jenkinsfile does not parse: " + t.err}
	}
	var problems []string
	allowed := 0
	for _, w := range wrapperNodes {
		body := functionBody(jf, w.sig)
		if body == "" {
			problems = append(problems, "there is no "+w.where)
			continue
		}
		if n := codeCount(t, body, anyNodeRE); n != len(w.calls) {
			problems = append(problems, w.where+" holds "+strconv.Itoa(n)+" node() calls, want "+strconv.Itoa(len(w.calls)))
		}
		for _, c := range w.calls {
			if !strings.Contains(body, c) {
				problems = append(problems, w.where+" lacks "+c)
			}
		}
		allowed += len(w.calls)
	}
	if n := codeCount(t, jf, anyNodeRE); n != allowed {
		problems = append(problems, "the Jenkinsfile holds "+strconv.Itoa(n)+" node() calls, want the "+strconv.Itoa(allowed)+" of the wrapper and post: a unit takes a node only through runUnit")
	}
	for _, l := range jenkinsfileLines(jf) {
		if strings.Contains(l, "agent {") || strings.Contains(l, "agent any") {
			problems = append(problems, "a stage takes an agent of its own: "+l)
		}
	}
	return problems
}

// wrapperProblems: runUnit takes its retries from ci/attempt-class.sh and its
// next label from ci/node-label.sh, over the nodes the unit failed on, and its
// labels are the site's settings with defaults.
func wrapperProblems(jf string) []string {
	var problems []string
	want := func(where, body string, wants ...string) {
		for _, w := range wants {
			if !strings.Contains(body, w) {
				problems = append(problems, where+" lacks "+w)
			}
		}
	}
	want("the Jenkinsfile", jf, "@Field final String POOL_LABEL_DEFAULT = 'village-hall-test && docker'\n")
	want("poolLabel()", functionBody(jf, "String poolLabel() {"), "return env.BOARD_CI_POOL_LABEL ?: POOL_LABEL_DEFAULT")
	want("amd64Label()", functionBody(jf, "String amd64Label() {"), "return env.BOARD_CI_AMD64_LABEL ?: '(' + poolLabel() + ') && amd64'")
	run := functionBody(jf, "def runUnit(Map u) {")
	want("runUnit", run,
		"String pool = u.label ?: amd64Label()",
		"String label = pool",
		"judge(a, pool, failed + [a.node], true)",
		"failed << a.node",
		"judgeElsewhere(u, a, pool, failed)",
		"if (!a.verdict.startsWith('retry:')) {",
		"label = a.next ?: nextLabel(pool, failed)\n")
	want("judge", functionBody(jf, "def judge(Map a, String pool, List failed, boolean here) {"),
		"readTrusted('ci/attempt-class.sh')",
		"readTrusted('ci/node-label.sh')",
		"labelNodes(pool)",
		"a.verdict = sh(returnStdout: true, script: \"sh '${dir}/attempt-class.sh' ${a.n} ${a.stage} '${a.status}' ${logs}\")",
		`/node-label.sh' \"\$BOARD_POOL\"`,
		"String excluded = failed.collect { \"'\" + it + \"'\" }.join(' ')")
	// The verdict needs no list of online nodes: a list that cannot be read
	// must not cost a full disk its retry.
	judge := functionBody(jf, "def judge(Map a, String pool, List failed, boolean here) {")
	if v, l := strings.Index(judge, "a.verdict = "), strings.Index(judge, "labelNodes("); v < 0 || l < v {
		problems = append(problems, "judge reads the online nodes before it has the verdict")
	}
	// A failed command whose log its node cannot read is not judged without the
	// log, which would call a full disk a failed test.
	want("judgeElsewhere", functionBody(jf, "def judgeElsewhere(Map u, Map a, String pool, List failed) {"),
		"if (unjudgedCause(a) != 'log not read' && !limitSeen) {",
		"String elsewhere = nextLabel(pool, failed)",
		"  if (!a.verdict) {\n    a.verdict = unjudgedVerdict(a)\n  }")
	// A try nothing could judge has the classifier's causes, count and words.
	want("boundReached", functionBody(jf, "boolean boundReached(Map a) {"),
		"return a.status == 'bound' || (a.stage == 'run' && a.status == '124')")
	want("unjudgedCause", functionBody(jf, "String unjudgedCause(Map a) {"),
		"if (boundReached(a)) {\n    return 'shard bound reached'\n",
		"if (a.status == 'lost') {\n    return 'agent lost'\n",
		"if (a.status == '-1' || a.status == '-2') {\n    return 'agent silent'\n",
		"if (a.stage == 'docker' || (a.stage in ['race', 'run'] && a.status == '125')) {\n    return 'Docker unavailable'\n",
		"return [checkout: 'checkout failed', image: 'image pull failed', unstash: 'unstash failed',\n          race: 'race detector unavailable'][a.stage] ?: 'log not read'")
	want("unjudgedVerdict", functionBody(jf, "String unjudgedVerdict(Map a) {"),
		"  if (a.n < 3) {\n    return 'retry: ' + cause\n  }\n",
		"return boundReached(a) ? 'stop: timed out on 3 nodes' : 'stop: infrastructure: ' + cause + ' on 3 nodes'")
	want("tryUnit", functionBody(jf, "def tryUnit(Map u, Map a, int bound) {"),
		"    if (!a.status || a.status == '0') {\n      a.status = status\n    }\n")
	// A label comes from ci/node-label.sh or from nextLabel, its rule without a
	// node: nothing sends the next try to the pool with the failed nodes in it.
	want("nextLabel", functionBody(jf, "String nextLabel(String pool, List failed) {"),
		"List others = labelNodes(pool).findAll { !failed.contains(it) }\n    if (!others) {\n      return pool\n",
		"return '(' + pool + ')' + failed.collect { ' && !\"' + it + '\"' }.join('')")
	for _, m := range regexp.MustCompile(`\ba\.next = [^\n]*`).FindAllString(jf, -1) {
		if !strings.Contains(m, "/node-label.sh'") {
			problems = append(problems, "a next label that excludes no failed node: "+m)
		}
	}
	for _, gone := range []string{"rerun-decision", "infra++", "maxAttempts"} {
		if strings.Contains(jf, gone) {
			problems = append(problems, "a retry rule beside the classifier's is back: "+gone)
		}
	}
	return problems
}

func TestJenkinsfileUnitsTakeNodesThroughOneWrapper(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, bypassProblems, map[string]string{
		"a unit body that takes its own node": replaceOnce(t, jf, "body: { unitStep('ci/run.sh ci/lint.sh') }", "body: { node(poolLabel()) { unitStep('ci/run.sh ci/lint.sh') } }"),
		"a stage that takes a node":           replaceOnce(t, jf, "          unitMarkingStage(perf)\n", "          node(poolLabel()) { sh 'ci/run.sh ci/perf.sh out' }\n"),
		"a node without a label":              replaceOnce(t, jf, "          unitMarkingStage(perf)\n", "          node { sh 'ci/run.sh ci/perf.sh out' }\n"),
		"a stage with an agent of its own":    replaceOnce(t, jf, "    stage('Perf') {\n", "    stage('Perf') {\n      agent any\n"),
		"the wrapper takes another label":     replaceOnce(t, jf, "      node(label) {", "      node(pool) {"),
	})
	expectProblems(t, jf, wrapperProblems, map[string]string{
		"no setting":                             replaceOnce(t, jf, "return env.BOARD_CI_POOL_LABEL ?: POOL_LABEL_DEFAULT", "return POOL_LABEL_DEFAULT"),
		"no amd64 setting":                       replaceOnce(t, jf, "return env.BOARD_CI_AMD64_LABEL ?: ", "return "),
		"a failed node not excluded":             replaceOnce(t, jf, "      failed << a.node\n", ""),
		"the next label ignored":                 replaceOnce(t, jf, "    label = a.next ?: nextLabel(pool, failed)\n", ""),
		"no classifier":                          replaceOnce(t, jf, "readTrusted('ci/attempt-class.sh')", "'echo retry: x'"),
		"no label script":                        replaceOnce(t, jf, "readTrusted('ci/node-label.sh')", "'echo x'"),
		"online nodes not asked":                 replaceOnce(t, jf, "labelNodes(pool).join", "[].join"),
		"a stop that is retried":                 replaceOnce(t, jf, "if (!a.verdict.startsWith('retry:')) {", "if (false) {"),
		"a fallback without an end":              replaceOnce(t, jf, "  if (a.n < 3) {\n", "  if (true) {\n"),
		"a third timeout called infrastructure":  replaceOnce(t, jf, "return boundReached(a) ? 'stop: timed out on 3 nodes' : ", "return "),
		"a killed command not a timeout":         replaceOnce(t, jf, "return a.status == 'bound' || (a.stage == 'run' && a.status == '124')", "return a.status == 'bound'"),
		"a failed command judged without a log":  replaceOnce(t, jf, "if (unjudgedCause(a) != 'log not read' && !limitSeen) {", "if (true) {"),
		"a failed command taken as a lost agent": replaceOnce(t, jf, "    if (!a.status || a.status == '0') {\n      a.status = status\n    }\n", "    a.status = status\n"),
		"the online nodes read first":            replaceOnce(t, jf, "    String logs = here ?", "    String up = labelNodes(pool)\n    String logs = here ?"),
		"an unjudged try sent to the whole pool": replaceOnce(t, jf, "    label = a.next ?: nextLabel(pool, failed)\n", "    label = a.next ?: pool\n"),
		"a second next label":                    replaceOnce(t, jf, "    label = a.next ?:", "    a.next = pool\n    label = a.next ?:"),
		"a judge on the failed node":             replaceOnce(t, jf, "String elsewhere = nextLabel(pool, failed)", "String elsewhere = pool"),
		"nextLabel excludes nothing":             replaceOnce(t, jf, "return '(' + pool + ')' + failed.collect", "return pool + [].collect"),
		"nextLabel with no fallback":             replaceOnce(t, jf, "    if (!others) {\n      return pool\n    }\n", ""),
		"a lost node that is not seen":           replaceOnce(t, jf, "      judgeElsewhere(u, a, pool, failed)\n", ""),
	})
}

// The Jenkinsfile's own verdict on a try no node could judge says what
// ci/attempt-class.sh says for the same stage and status, first try and last.
func TestUnjudgedTryHasTheClassifiersCauses(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	cause := functionBody(jf, "String unjudgedCause(Map a) {")
	verdict := functionBody(jf, "String unjudgedVerdict(Map a) {")
	script := repoScript(t, "ci/attempt-class.sh")
	for _, c := range []struct{ stage, status string }{
		{"run", "bound"}, {"image", "bound"}, {"run", "124"}, {"run", "lost"}, {"checkout", "lost"}, {"run", "-1"},
		{"run", "-2"}, {"docker", "1"}, {"run", "125"}, {"checkout", "1"}, {"image", "1"}, {"unstash", "1"},
	} {
		first, _ := scriptLine(t, script, "1", c.stage, c.status)
		name, retried := strings.CutPrefix(first, "retry: ")
		if !retried || !strings.Contains(cause, "'"+name+"'") {
			t.Errorf("%s of %s: the classifier says %q, which unjudgedCause() does not", c.status, c.stage, first)
		}
		last, _ := scriptLine(t, script, "3", c.stage, c.status)
		want := "'stop: infrastructure: ' + cause + ' on 3 nodes'"
		if name == "shard bound reached" {
			want = "'" + last + "'"
		} else if last != "stop: infrastructure: "+name+" on 3 nodes" {
			t.Errorf("%s of %s: the classifier ends with %q", c.status, c.stage, last)
		}
		if !strings.Contains(verdict, want) {
			t.Errorf("%s of %s: unjudgedVerdict() lacks %s", c.status, c.stage, want)
		}
	}
}

func TestJenkinsfileHoldsNoLiteralLabelInANode(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, literalLabelProblems, map[string]string{
		"a literal in the wrapper":   replaceOnce(t, jf, "      node(label) {", "      node('village-hall-test && arm64') {"),
		"a literal in the report":    replaceOnce(t, jf, "              node(poolLabel()) {\n                try {\n                  sh 'rm -rf", "              node(\"linux\") {\n                try {\n                  sh 'rm -rf"),
		"a literal label argument":   replaceOnce(t, jf, "      node(label) {", "      node(label: 'linux') {"),
		"a literal in a lone branch": replaceOnce(t, jf, "          unitMarkingStage(perf)\n", "          node('arm64') { sh 'true' }\n"),
	})
}

// boundProblems: a unit's bound is its kind's (20 minutes a test shard, 60 a
// Stability run, 120 a Go mutation unit), it is the timeout around the try on
// the node, and nothing bounds the wait for the node.
func boundProblems(jf string) []string {
	t := parseJenkinsfile(jf)
	if t.err != "" {
		return []string{"the Jenkinsfile does not parse: " + t.err}
	}
	var problems []string
	if !strings.Contains(jf, "@Field final Map BOUND_MINUTES = [shard: 20, stability: 60, mutation: 120]\n") {
		problems = append(problems, "the bounds are not 20 (shard), 60 (stability) and 120 (mutation) minutes")
	}
	if !strings.Contains(functionBody(jf, "int boundMinutes(Map u) {"), "return u.kind ? BOUND_MINUTES[u.kind] : u.minutes") {
		problems = append(problems, "boundMinutes() does not take a unit's bound from its kind")
	}
	run := functionBody(jf, "def runUnit(Map u) {")
	if !strings.Contains(run, "int bound = boundMinutes(u)") {
		problems = append(problems, "runUnit does not bound a unit by boundMinutes()")
	}
	node := strings.Index(run, "      node(label) {\n")
	start := strings.Index(run, "a.start = nowMs()")
	try := strings.Index(run, "tryUnit(u, a, bound)")
	if node < 0 || start < node || try < start {
		problems = append(problems, "the try does not start on the node, under its bound")
	}
	tryBody := functionBody(jf, "def tryUnit(Map u, Map a, int bound) {")
	if !strings.Contains(tryBody, "timeout(time: bound, unit: 'MINUTES') {") {
		problems = append(problems, "tryUnit does not run the try under the unit's bound")
	}
	if !strings.Contains(tryBody, "int left = bound * 60 - (int) ((nowMs() - a.start) / 1000) - 120") {
		problems = append(problems, "the command's bound does not count from the node's start")
	}
	// No node is taken inside a timeout: a bound there would count the queue.
	for _, m := range anyNodeRE.FindAllStringIndex(jf, -1) {
		if !t.code[m[0]] {
			continue
		}
		for _, b := range t.chain(m[0]) {
			// post's housekeeping nodes have their own limits: they are no units.
			if strings.HasPrefix(b.header, "timeout(") && t.owner(m[0]) != "post" {
				problems = append(problems, "line "+strconv.Itoa(t.line(m[0]))+": the wait for a unit's node is inside "+b.header)
			}
		}
	}
	if !strings.Contains(functionBody(jf, "String endStatus(Throwable e, Map a) {"), "return a.start ? 'bound' : null") {
		problems = append(problems, "a timeout that ends a wait for a node is taken for the unit's bound")
	}
	return problems
}

func TestJenkinsfileBoundsRunTimeAndNotQueueTime(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, boundProblems, map[string]string{
		"a longer shard":          replaceOnce(t, jf, "[shard: 20,", "[shard: 45,"),
		"a shorter Stability run": replaceOnce(t, jf, "stability: 60,", "stability: 40,"),
		"the old mutation bound":  replaceOnce(t, jf, "mutation: 120]", "mutation: 145]"),
		"a kind ignored":          replaceOnce(t, jf, "return u.kind ? BOUND_MINUTES[u.kind] : u.minutes", "return u.minutes"),
		"a try with no bound":     replaceOnce(t, jf, "timeout(time: bound, unit: 'MINUTES') {", "stage('x') {"),
		"a bound around the queue": replaceOnce(t, replaceOnce(t, jf, "      node(label) {\n", "      timeout(time: bound, unit: 'MINUTES') {\n      node(label) {\n"),
			"          cleanUpTry(u, a, bound)\n        }\n      }\n", "          cleanUpTry(u, a, bound)\n        }\n      }\n      }\n"),
		"the queue counted in the command": replaceOnce(t, jf, "(nowMs() - a.start) / 1000) - 120", "(nowMs() - a.queued) / 1000) - 120"),
		"a queue timeout taken as a bound": replaceOnce(t, jf, "return a.start ? 'bound' : null", "return 'bound'"),
	})
}

// outerLimitProblems: no queue cap; a push build's outer limit is 3 hours, an
// extended one's 300 minutes; and a build that reaches it names the units still
// waiting.
func outerLimitProblems(jf string) []string {
	var problems []string
	want := func(where, body string, wants ...string) {
		for _, w := range wants {
			if !strings.Contains(body, w) {
				problems = append(problems, where+" lacks "+w)
			}
		}
	}
	for _, gone := range []string{"QUEUE_CAP", "queueCapped", "queue-cap", "infra:queue-wait"} {
		if strings.Contains(jf, gone) {
			problems = append(problems, "the queue cap is back: "+gone)
		}
	}
	want("withinOuterLimit()", functionBody(jf, "def withinOuterLimit(Closure body) {"),
		"int left = outerMinutes() * 60 - (int) ((nowMs() - turnTaken) / 1000)",
		"timeout(time: left > 1 ? left : 1, unit: 'SECONDS') {\n      body()\n")
	want("outerMinutes()", functionBody(jf, "int outerMinutes() {"),
		"boolean extended = timer || params.EXTENDED == true || params.MUTATION == true || params.MUTATION_FULL == true",
		"return extended ? 300 : 180")
	want("outerLimitReached()", functionBody(jf, "boolean outerLimitReached() {"),
		"return turnTaken > 0 && nowMs() - turnTaken >= (outerMinutes() - 1) * 60000L")
	want("stillWaiting()", functionBody(jf, "String stillWaiting(int minutes) {"),
		`"outer limit of ${minutes} minutes reached"`, "return reached + '; still waiting: ' +",
		"waiting.keySet().sort().collect { it + ' (for ' + waiting[it] + ')' }.join(', ')")
	want("noteOuterLimit()", functionBody(jf, "def noteOuterLimit() {"),
		"if (!limitSeen || limitText) {",
		"currentBuild.description = (currentBuild.description ?: '') + ' | ' + limitText")
	run := functionBody(jf, "def runUnit(Map u) {")
	want("runUnit", run,
		"      waiting[u.name] = 'a node'\n      node(label) {\n        waiting.remove(u.name)\n",
		"        endAborted(a, e)\n        throw e\n")
	want("endAborted", functionBody(jf, "def endAborted(Map a, Throwable e) {"), "    noteOuterLimit()\n    error(")
	want("judgeElsewhere", functionBody(jf, "def judgeElsewhere(Map u, Map a, String pool, List failed) {"),
		"      waiting[u.name] = 'a node'\n      node(elsewhere) {\n        waiting.remove(u.name)\n",
		"        endAborted(a, e)\n        throw e\n")
	want("unitMarkingStage", functionBody(jf, "def unitMarkingStage(Map u) {"),
		`waiting[u.name] = "the ${u.after} unit"`)
	want("Core", jf, "waiting['Quality'] = 'the map to end'\n            List mapped = runMap(", "waiting.remove('Quality')\n            stage('Quality') {")
	post := cutFrom(jf, "  post {")
	note, report := strings.Index(post, "noteOuterLimit()"), strings.Index(post, "node(poolLabel())")
	if note < 0 || note > report {
		problems = append(problems, "post does not name the waiting units before the report")
	}
	return problems
}

func TestJenkinsfileNamesTheUnitsStillWaitingAtTheOuterLimit(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, outerLimitProblems, map[string]string{
		"a queue cap again":           replaceOnce(t, jf, "@Field def waiting = [:]", "@Field final int QUEUE_CAP_MINUTES = 30\n@Field def waiting = [:]"),
		"a push limit of 300":         replaceOnce(t, jf, "return extended ? 300 : 180", "return 300"),
		"an extended limit of 180":    replaceOnce(t, jf, "return extended ? 300 : 180", "return 180"),
		"a fixed limit":               replaceOnce(t, jf, "int left = outerMinutes() * 60", "int left = 300 * 60"),
		"waiting not recorded":        replaceOnce(t, jf, "      waiting[u.name] = 'a node'\n      node(label) {", "      node(label) {"),
		"waiting never cleared":       replaceOnce(t, jf, "        waiting.remove(u.name)\n        a.node", "        a.node"),
		"nothing named":               replaceOnce(t, jf, "waiting.keySet().sort().collect { it + ' (for ' + waiting[it] + ')' }.join(', ')", "''"),
		"not in the description":      replaceOnce(t, jf, "' | ' + limitText", "''"),
		"not named by an aborted try": replaceOnce(t, jf, "    noteOuterLimit()\n    error(\"stopped", "    error(\"stopped"),
		"not named in post":           replaceOnce(t, jf, "        noteOuterLimit()\n        // The report", "        // The report"),
		"a signal wait not recorded":  replaceOnce(t, jf, `        waiting[u.name] = "the ${u.after} unit"`+"\n", ""),
		"Quality's wait not recorded": replaceOnce(t, jf, "            waiting['Quality'] = 'the map to end'\n", ""),
	})
	for _, script := range []string{"queue-cap.sh", "rerun-decision.sh"} {
		if _, err := os.Stat(repoScript(t, "ci/"+script)); err == nil {
			t.Errorf("ci/%s is still there", script)
		}
	}
}

// shardGoTimeouts runs ci/shard.sh's dry run and returns every -timeout of its
// `go test`, in minutes.
func shardGoTimeouts(t *testing.T, id string, env ...string) []int {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "ci/shard.sh", "--dry-run", id)
	cmd.Dir = root
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ci/shard.sh --dry-run %s: %v\n%s", id, err, out)
	}
	var minutes []int
	for _, m := range regexp.MustCompile(`-timeout=(\d+)m\b`).FindAllStringSubmatch(string(out), -1) {
		n, _ := strconv.Atoi(m[1])
		minutes = append(minutes, n)
	}
	return minutes
}

// Go's own test alarm is longer than the shard bound, so a slow node ends as a
// timed-out shard, which moves, and not as a failed test.
func TestGoTestAlarmIsLongerThanTheShardBound(t *testing.T) {
	m := regexp.MustCompile(`BOUND_MINUTES = \[shard: (\d+),`).FindStringSubmatch(readRepoFile(t, "Jenkinsfile"))
	if m == nil {
		t.Fatal("the Jenkinsfile sets no shard bound")
	}
	bound, _ := strconv.Atoi(m[1])
	var plan struct {
		Shards []struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		} `json:"shards"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "ci", "shards.json")), &plan); err != nil {
		t.Fatal(err)
	}
	ran := map[string]bool{}
	for _, s := range plan.Shards {
		if s.Kind == "e2e" || ran[s.Kind] {
			continue
		}
		ran[s.Kind] = true
		for _, flags := range []string{"", "-race"} {
			got := shardGoTimeouts(t, s.ID, "BOARD_CI_GO_EXTRA_FLAGS="+flags)
			if len(got) == 0 {
				t.Errorf("shard %s (%s) sets no -timeout: Go's default of 10 minutes is under the bound", s.ID, flags)
			}
			for _, n := range got {
				if n <= bound {
					t.Errorf("shard %s (%s) alarms at %d minutes, not after its %d-minute bound", s.ID, flags, n, bound)
				}
			}
		}
	}
	for _, kind := range []string{"go", "features-sqlite", "features-postgres"} {
		if !ran[kind] {
			t.Errorf("the plan has no %s shard, so its alarm was not checked", kind)
		}
	}
}

func runUnitStep(t *testing.T, command string) (console, log string, status int, took time.Duration) {
	t.Helper()
	dir := t.TempDir()
	commandFile, logFile := filepath.Join(dir, "command.sh"), filepath.Join(dir, "logs", "step.log")
	if err := os.WriteFile(commandFile, []byte(command), 0o600); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	cmd := exec.Command("sh", repoScript(t, "ci/unit-step.sh"), logFile, commandFile)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	// A file, not a pipe: a process the command leaves behind keeps no
	// reader of this test waiting.
	out, err := os.Create(filepath.Join(dir, "console"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	cmd.Stdout, cmd.Stderr = out, out
	err = cmd.Run()
	took = time.Since(started)
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatal(err)
		}
		status = ee.ExitCode()
	}
	shown, _ := os.ReadFile(out.Name())
	kept, _ := os.ReadFile(logFile)
	return string(shown), string(kept), status, took
}

// ci/unit-step.sh shows a command's output, keeps it for the classifier, and
// ends with the command's status, whatever the command leaves running.
func TestUnitStepKeepsTheOutputAndTheStatus(t *testing.T) {
	console, log, status, _ := runUnitStep(t, "echo first\necho second >&2\nexit 7\n")
	if status != 7 {
		t.Errorf("exit status %d, want the command's 7", status)
	}
	for _, line := range []string{"first\n", "second\n"} {
		if !strings.Contains(console, line) || !strings.Contains(log, line) {
			t.Errorf("%q is not on both the console (%q) and the log (%q)", line, console, log)
		}
	}
	// A failing line ends the command, as in a Jenkins sh step.
	if _, log, status, _ := runUnitStep(t, "false\necho after\n"); status != 1 || strings.Contains(log, "\nafter\n") {
		t.Errorf("status %d, log %q: the command went on past a failing line", status, log)
	}
	if _, _, status, took := runUnitStep(t, "sleep 60 &\necho done\n"); status != 0 || took > 30*time.Second {
		t.Errorf("status %d after %s: a process left behind holds the step", status, took)
	}
	// What the log holds is what ci/attempt-class.sh reads.
	_, log, _, _ = runUnitStep(t, "echo 'write /tmp/x: no space left on device'\nexit 1\n")
	logFile := filepath.Join(t.TempDir(), "step.log")
	if err := os.WriteFile(logFile, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(shellOutput(t, repoScript(t, "ci/attempt-class.sh"), "1", "run", "1", logFile)); got != "retry: disk full" {
		t.Errorf("the classifier read the step's log as %q, want %q", got, "retry: disk full")
	}
}
