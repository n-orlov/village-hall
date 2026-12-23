package repocheck

import (
	"regexp"
	"strings"
	"testing"
)

// causeProblems: a failed build's description gets its cause line from
// ci/summary.sh --cause, which prints ci/cause.sh's line whole; the step does not
// run ci/cause.sh or filter its line itself. The report node checks out the build's revision first. The post
// step runs the script on the agent itself, never through the CI image or
// Docker (a build that failed on infrastructure, Docker gone among it, still
// gets its cause), after timing.md is written, only for a FAILURE build, and
// appends its line to the description; the Quality unit records the gates'
// status (quality-gates-rc.txt) the timing cause is told apart by.
func causeProblems(jf string) []string {
	var problems []string
	post := strings.Index(jf, "  post {\n    always {")
	if post < 0 {
		return []string{"the Jenkinsfile has no post { always } step"}
	}
	tail := jf[post:]
	timing := strings.Index(tail, "writeFile file: 'ci-results/distributed/timing.md'")
	call := strings.Index(tail, "ci/summary.sh --cause \"$BOARD_CI_OUT\"")
	if call < 0 {
		return []string{"the post step never takes the description's cause from ci/summary.sh --cause over $BOARD_CI_OUT"}
	}
	// The report node runs the script from the build's own checkout: a report
	// workspace no unit used has no ci/summary.sh.
	node := strings.Index(tail, "node(amd64Label()) {")
	checkout := strings.Index(tail, "checkout scm")
	if node < 0 || checkout < node || checkout > call || strings.Contains(tail[node:checkout], "}") {
		problems = append(problems, "the report node does not check out the source before it runs ci/summary.sh --cause")
	}
	step := regexp.MustCompile(`script: '([^']*)'`).FindStringSubmatch(tail[strings.LastIndex(tail[:call], "\n"):])
	switch {
	case step == nil || !strings.Contains(step[1], "ci/summary.sh --cause"):
		problems = append(problems, "ci/summary.sh --cause does not run as an sh step's script")
	case strings.Contains(step[1], "ci/cause.sh") || strings.Contains(step[1], "|"):
		problems = append(problems, "the description's cause does not come from ci/summary.sh alone: the step runs ci/cause.sh or pipes the line itself")
	case dockerish.MatchString(step[1]):
		problems = append(problems, "the cause step goes through the CI image or Docker: an infrastructure failure would get no cause")
	}
	if timing < 0 || timing > call {
		problems = append(problems, "ci/summary.sh --cause does not run after timing.md is written")
	}
	guard := strings.LastIndex(tail[:call], "if (currentBuild.currentResult == 'FAILURE') {")
	if guard < 0 || strings.Contains(tail[guard:call], "\n              }\n") {
		problems = append(problems, "ci/summary.sh --cause does not run only for a FAILURE build")
	}
	if !strings.Contains(tail[call:], "currentBuild.description = (currentBuild.description ?: '') + ' | ' + cause") {
		problems = append(problems, "the cause is not appended to the build description")
	}
	if !strings.Contains(jf, `writeFile file: "${env.BOARD_CI_OUT}/quality-gates-rc.txt", text: "${gates}\n"`) {
		problems = append(problems, "the Quality unit does not record the gates' status in quality-gates-rc.txt")
	}
	if !strings.Contains(jf, `echo "$rc" > "$BOARD_CI_OUT/perf-harness-rc.txt"`) {
		problems = append(problems, "the Perf unit does not record the harness's status in perf-harness-rc.txt")
	}
	return problems
}

// dockerish matches a command that needs the CI image, Docker or Go.
var dockerish = regexp.MustCompile(`\bdocker\b|ci/run\.sh|ci/jenkins-image\.sh|\bgo (run|build)\b`)

// causeScriptProblems: ci/cause.sh itself runs no command that needs Docker,
// the CI image or Go (its comment lines may name them).
func causeScriptProblems(script string) []string {
	var problems []string
	for _, line := range strings.Split(script, "\n") {
		if code := strings.TrimSpace(line); !strings.HasPrefix(code, "#") && dockerish.MatchString(code) {
			problems = append(problems, "ci/cause.sh needs Docker, the CI image or Go: "+code)
		}
	}
	return problems
}

func TestTheCauseScriptNeedsNoDocker(t *testing.T) {
	sh := readRepoFile(t, "ci/cause.sh")
	expectProblems(t, sh, causeScriptProblems, map[string]string{
		"go run":    replaceOnce(t, sh, "set -eu\n", "set -eu\ngo run ./ci/cause -dir \"$1\"\n"),
		"ci/run.sh": replaceOnce(t, sh, "set -eu\n", "set -eu\nci/run.sh true\n"),
		"docker":    replaceOnce(t, sh, "set -eu\n", "set -eu\ndocker info >/dev/null\n"),
	})
}

// summaryCauseProblems: ci/summary.sh's --cause entry point prints ci/cause.sh's
// line and cuts none of it.
func summaryCauseProblems(script string) []string {
	var problems []string
	i := strings.Index(script, `if [ "${1:-}" = --cause ]; then`)
	if i < 0 {
		return []string{"ci/summary.sh has no --cause entry point"}
	}
	branch := script[i:]
	if end := strings.Index(branch, "\nfi\n"); end >= 0 {
		branch = branch[:end]
	}
	if !strings.Contains(branch, `cause.sh" "$2"`) {
		problems = append(problems, "ci/summary.sh --cause does not run ci/cause.sh over the results directory")
	}
	if regexp.MustCompile(`\b(cut|head|tr|sed|awk)\b`).MatchString(branch) {
		problems = append(problems, "ci/summary.sh --cause rewrites or cuts the cause line")
	}
	return problems
}

func TestTheSummaryCarriesTheCauseLine(t *testing.T) {
	sh := readRepoFile(t, "ci/summary.sh")
	expectProblems(t, sh, summaryCauseProblems, map[string]string{
		"no entry point": replaceOnce(t, sh, `= --cause ]; then`, `= --causes ]; then`),
		"no cause tool":  replaceOnce(t, sh, `sh "$here/cause.sh" "$2"`, `echo "cause: test"`),
		"cut at comma":   replaceOnce(t, sh, `grep '^cause: ' || true`, `cut -d, -f1`),
	})
}

func TestTheDescriptionStepCallsTheCauseTool(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, causeProblems, map[string]string{
		"no tool":     replaceOnce(t, jf, `ci/summary.sh --cause "$BOARD_CI_OUT"`, "true"),
		"other dir":   replaceOnce(t, jf, `ci/summary.sh --cause "$BOARD_CI_OUT"`, `ci/summary.sh --cause /tmp`),
		"any build":   replaceOnce(t, jf, "if (currentBuild.currentResult == 'FAILURE') {\n                    try {", "if (true) {\n                  try {"),
		"not written": replaceOnce(t, jf, "currentBuild.description = (currentBuild.description ?: '') + ' | ' + cause", "echo cause"),
		"no perf rc":  replaceOnce(t, jf, "perf-harness-rc.txt", "perf-harness.txt"),
		"no gates rc": replaceOnce(t, jf, "quality-gates-rc.txt\", text:", "quality-gates.txt\", text:"),
		"no checkout": replaceOnce(t, jf, "                  // unit used may hold another build's.\n                  checkout scm\n", "                  // unit used may hold another build's.\n"),
		"via image":   replaceOnce(t, jf, `script: 'ci/summary.sh --cause "$BOARD_CI_OUT"`, `script: 'ci/jenkins-image.sh >/dev/null && ci/run.sh ci/summary.sh --cause "$BOARD_CI_OUT"`),
		"via docker":  replaceOnce(t, jf, `script: 'ci/summary.sh --cause "$BOARD_CI_OUT"`, `script: 'docker info >/dev/null && ci/summary.sh --cause "$BOARD_CI_OUT"`),
		// The description's own pipeline in place of the summary's entry point.
		"own pipeline": replaceOnce(t, jf, `script: 'ci/summary.sh --cause "$BOARD_CI_OUT"'`, `script: 'ci/cause.sh "$BOARD_CI_OUT" | grep "^cause: " || true'`),
		"cut at comma": replaceOnce(t, jf, `script: 'ci/summary.sh --cause "$BOARD_CI_OUT"'`, `script: 'ci/summary.sh --cause "$BOARD_CI_OUT" | cut -d, -f1'`),
		"before table": replaceOnce(t, jf, "writeFile file: 'ci-results/distributed/timing.md'", "writeFile file: 'ci-results/distributed/timing-x.md'"),
	})
}
