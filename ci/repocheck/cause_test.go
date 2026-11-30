package repocheck

import (
	"strings"
	"testing"
)

// causeProblems: a failed build's description gets its one cause from ci/cause.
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
		"before table": replaceOnce(t, jf, "writeFile file: 'ci-results/distributed/timing.md'", "writeFile file: 'ci-results/distributed/timing-x.md'"),
	})
}
