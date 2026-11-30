package repocheck

import (
	"strings"
	"testing"
)

// causeProblems: a failed build's description gets its one cause from ci/cause.
// The report node checks out the build's revision and has the CI image first.
// The post step runs the tool after timing.md is written, only for a FAILURE
// build, and appends its line to the description; the Quality unit records the
// gates' status (quality-gates-rc.txt) the timing cause is told apart by.
func causeProblems(jf string) []string {
	var problems []string
	post := strings.Index(jf, "  post {\n    always {")
	if post < 0 {
		return []string{"the Jenkinsfile has no post { always } step"}
	}
	tail := jf[post:]
	timing := strings.Index(tail, "writeFile file: 'ci-results/distributed/timing.md'")
	call := strings.Index(tail, "go run ./ci/cause -dir \"$BOARD_CI_OUT\"")
	if call < 0 {
		return []string{"the post step never runs ci/cause over $BOARD_CI_OUT"}
	}
	// The report node runs the tool from the build's own checkout: a report
	// workspace no unit used has no ci/run.sh.
	node := strings.Index(tail, "node(AMD) {")
	checkout := strings.Index(tail, "checkout scm")
	if node < 0 || checkout < node || checkout > call || strings.Contains(tail[node:checkout], "}") {
		problems = append(problems, "the report node does not check out the source before it runs ci/cause")
	}
	if !strings.Contains(tail, "ci/jenkins-image.sh >/dev/null && ci/run.sh go run ./ci/cause") {
		problems = append(problems, "ci/cause does not run after the report node has the CI image (ci/jenkins-image.sh)")
	}
	if timing < 0 || timing > call {
		problems = append(problems, "ci/cause does not run after timing.md is written")
	}
	guard := strings.LastIndex(tail[:call], "if (currentBuild.currentResult == 'FAILURE') {")
	if guard < 0 || strings.Contains(tail[guard:call], "\n              }\n") {
		problems = append(problems, "ci/cause does not run only for a FAILURE build")
	}
	if !strings.Contains(tail[call:], "currentBuild.description = (currentBuild.description ?: '') + ' | ' + cause") {
		problems = append(problems, "the cause is not appended to the build description")
	}
	if !strings.Contains(jf, `writeFile file: "${env.BOARD_CI_OUT}/quality-gates-rc.txt", text: "${gates}\n"`) {
		problems = append(problems, "the Quality unit does not record the gates' status in quality-gates-rc.txt")
	}
	return problems
}

func TestTheDescriptionStepCallsTheCauseTool(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, causeProblems, map[string]string{
		"no tool":      replaceOnce(t, jf, "go run ./ci/cause", "true"),
		"other dir":    replaceOnce(t, jf, `./ci/cause -dir "$BOARD_CI_OUT"`, `./ci/cause -dir /tmp`),
		"any build":    replaceOnce(t, jf, "if (currentBuild.currentResult == 'FAILURE') {\n                try {", "if (true) {\n                try {"),
		"not written":  replaceOnce(t, jf, "currentBuild.description = (currentBuild.description ?: '') + ' | ' + cause", "echo cause"),
		"no gates rc":  replaceOnce(t, jf, "quality-gates-rc.txt\", text:", "quality-gates.txt\", text:"),
		"no checkout":  replaceOnce(t, jf, "              // unit used may hold another build's.\n              checkout scm\n", "              // unit used may hold another build's.\n"),
		"no image":     replaceOnce(t, jf, "ci/jenkins-image.sh >/dev/null && ci/run.sh go run ./ci/cause", "ci/run.sh go run ./ci/cause"),
		"before table": replaceOnce(t, jf, "writeFile file: 'ci-results/distributed/timing.md'", "writeFile file: 'ci-results/distributed/timing-x.md'"),
	})
}
