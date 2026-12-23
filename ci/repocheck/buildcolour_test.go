package repocheck

import (
	"regexp"
	"strings"
	"testing"
)

// The colour of a build (R7): SUCCESS when every lane and shard ended green,
// FAILURE otherwise, never UNSTABLE. ABORTED is a superseded build's alone
// (supersede_test.go).

var (
	resultOfACatchRE = regexp.MustCompile(`\b(?:buildResult|stageResult):\s*['"]([A-Z_]+)['"]`)
	resultSetRE      = regexp.MustCompile(`currentBuild\.result\s*=\s*([^\s/]+)`)
	// The steps that mark a build UNSTABLE by themselves.
	unstableStepRE = regexp.MustCompile(`(^|[^\w.])(unstable\s*\(|warnError\b)`)
	junitStepRE    = regexp.MustCompile(`(?s)\bjunit\s+testResults:.*?skipPublishingChecks: \w+`)
)

func buildColourProblems(jf string) []string {
	var problems []string
	code := strings.Join(jenkinsfileLines(jf), "\n")
	if strings.Contains(code, "UNSTABLE") {
		problems = append(problems, "the pipeline names UNSTABLE")
	}
	if unstableStepRE.MatchString(code) {
		problems = append(problems, "a step marks the build UNSTABLE")
	}
	for _, m := range resultOfACatchRE.FindAllStringSubmatch(code, -1) {
		if m[1] != "SUCCESS" && m[1] != "FAILURE" {
			problems = append(problems, "a catchError sets "+m[1])
		}
	}
	superseding := functionBody(jf, "def endSuperseded() {")
	for _, m := range resultSetRE.FindAllStringSubmatch(code, -1) {
		switch m[1] {
		case "'SUCCESS'", "'FAILURE'":
		case "'ABORTED'":
			if strings.Count(code, "currentBuild.result = 'ABORTED'") != strings.Count(superseding, "currentBuild.result = 'ABORTED'") {
				problems = append(problems, "a build that was not superseded is set ABORTED")
			}
		default:
			problems = append(problems, "the pipeline sets the result "+m[1])
		}
	}
	// junit marks a build with a failed testcase UNSTABLE unless told not to,
	// and the colour is the lanes' and shards' to give.
	junit := junitStepRE.FindAllString(code, -1)
	if len(junit) != strings.Count(code, "junit testResults:") {
		problems = append(problems, "a junit step is not of the form this check reads")
	}
	for _, step := range junit {
		if !strings.Contains(step, "skipMarkingBuildUnstable: true") {
			problems = append(problems, "a junit step may mark the build UNSTABLE")
		}
	}
	return problems
}

func TestTheBuildIsGreenOrRedAndNeverUnstable(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	report := "catchError(buildResult: 'SUCCESS', stageResult: 'FAILURE') {\n                    sh 'ALLURE_CACHE_DIR"
	expectProblems(t, jf, buildColourProblems, map[string]string{
		"a report that fails yellow": replaceOnce(t, jf, report, strings.Replace(report, "'SUCCESS'", "'UNSTABLE'", 1)),
		"a yellow stage":             replaceOnce(t, jf, report, strings.Replace(report, "stageResult: 'FAILURE'", "stageResult: 'NOT_BUILT'", 1)),
		"junit marks":                replaceOnce(t, jf, "skipMarkingBuildUnstable: true", "skipMarkingBuildUnstable: false"),
		"junit by default":           replaceOnce(t, jf, "skipMarkingBuildUnstable: true, ", ""),
		"the unstable step":          replaceOnce(t, jf, "echo timingReport()\n          return", "unstable('flaky')\n          return"),
		"warnError":                  replaceOnce(t, jf, report, "warnError('report') {\n                    sh 'ALLURE_CACHE_DIR"),
		"a result set by hand":       replaceOnce(t, jf, "noteOuterLimit()\n        // The report", "currentBuild.result = 'NOT_BUILT'\n        // The report"),
		"aborted outside a supersede": replaceOnce(t, jf, "noteOuterLimit()\n        // The report",
			"currentBuild.result = 'ABORTED'\n        // The report"),
	})
}
