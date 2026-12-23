package repocheck

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The report's gate (ci/flakygate.sh, R7): a leg divergence fails the build, a
// flaky list does not. Each check is a pure function of the script's verdicts,
// run against the real script and against a doctored copy that must be caught.
// What a try that did not pass gets is ci/attempt-class.sh's
// (attemptclass_test.go) and the wrapper's (wrapper_test.go).

func shellVerdict(t *testing.T, script string, args ...string) int {
	t.Helper()
	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		return ee.ExitCode()
	default:
		t.Fatalf("run %s %v: %v\n%s", script, args, err, out)
		return -1
	}
}

func shellOutput(t *testing.T, script string, args ...string) string {
	t.Helper()
	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, _ := cmd.Output()
	return string(out)
}

func repoScript(t *testing.T, rel string) string {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	return filepath.Join(root, rel)
}

// flakyGateCase is one results directory: file name -> content.
type flakyGateCase struct {
	name  string
	files map[string]string
	fails bool
}

var flakyGateCases = []flakyGateCase{
	{"no list files", nil, false},
	{"empty flaky-e2e.txt", map[string]string{"flaky-e2e.txt": ""}, false},
	{"flaky-e2e.txt with one line", map[string]string{"flaky-e2e.txt": "tasks.spec.ts restores the filter\n"}, false},
	{"empty leg-divergence.txt", map[string]string{"leg-divergence.txt": "\n"}, false},
	{"leg-divergence.txt with one line", map[string]string{"leg-divergence.txt": "tasks.feature:12 red on postgres, green on sqlite\n"}, true},
}

func flakyGateProblems(t *testing.T, script string) []string {
	t.Helper()
	var problems []string
	for _, c := range flakyGateCases {
		dir := t.TempDir()
		for name, content := range c.files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if got := shellVerdict(t, script, dir) != 0; got != c.fails {
			problems = append(problems, fmt.Sprintf("%s: fails = %v, want %v", c.name, got, c.fails))
		}
	}
	return problems
}

func TestFlakyGatePassesAFlakyListAndFailsALegDivergence(t *testing.T) {
	for _, p := range flakyGateProblems(t, repoScript(t, "ci/flakygate.sh")) {
		t.Error(p)
	}
}

func TestFlakyGateCheckFailsForAGateThatJudgesAListWrongly(t *testing.T) {
	src, err := os.ReadFile(repoScript(t, "ci/flakygate.sh"))
	if err != nil {
		t.Fatal(err)
	}
	doctored := map[string]string{
		"ignores leg divergence": strings.Replace(string(src), `list="$dir/leg-divergence.txt"`, `list="$dir/none.txt"`, 1),
		"never fails":            strings.Replace(string(src), "exit 1\nfi", "exit 0\nfi", 1),
		"fails on an empty file": strings.Replace(string(src), `&& grep -q '[^[:space:]]' "$list"; then`, `; then`, 1),
		"fails on a flaky list":  strings.Replace(string(src), "(listed, not a failure):\"\n", "(listed, not a failure):\"\n        exit 1\n", 1),
	}
	for name, text := range doctored {
		if text == string(src) {
			t.Fatalf("%s: the doctoring changed nothing", name)
		}
		path := filepath.Join(t.TempDir(), "flakygate.sh")
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
		if len(flakyGateProblems(t, path)) == 0 {
			t.Errorf("a gate that %s was not caught", name)
		}
	}
}

// flakyGateWiringProblems: the report fails a diverged build through
// ci/flakygate.sh, over every unit's results.
func flakyGateWiringProblems(jf string) []string {
	var problems []string
	post := cutFrom(jf, "  post {")
	gate := strings.Index(post, "sh 'ci/flakygate.sh")
	if gate < 0 {
		problems = append(problems, "the report never runs ci/flakygate.sh")
	} else {
		before := post[:gate]
		if i := strings.LastIndex(before, "catchError("); i < 0 || !strings.Contains(before[i:], "buildResult: 'FAILURE'") {
			problems = append(problems, "ci/flakygate.sh does not fail the build")
		}
		if !strings.Contains(before, "unstash 'res-'") {
			problems = append(problems, "ci/flakygate.sh runs before the units' results are unstashed")
		}
	}
	head, _, _ := strings.Cut(jf, "@Library(")
	if !strings.Contains(head, "ci/flakygate.sh") {
		problems = append(problems, "the Jenkinsfile header does not name ci/flakygate.sh")
	}
	return problems
}

func TestJenkinsfileFailsOnALegDivergence(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, flakyGateWiringProblems, map[string]string{
		"no flaky gate":          replaceOnce(t, jf, "sh 'ci/flakygate.sh \"$BOARD_CI_OUT\"'", "echo skipped"),
		"a gate that only warns": replaceOnce(t, jf, "catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {\n                    sh 'ci/flakygate.sh", "catchError(buildResult: 'UNSTABLE', stageResult: 'FAILURE') {\n                    sh 'ci/flakygate.sh"),
	})
}

// cutFrom returns the text of s from the first sep on, "" when sep is not
// there.
func cutFrom(s, sep string) string {
	_, after, found := strings.Cut(s, sep)
	if !found {
		return ""
	}
	return sep + after
}
