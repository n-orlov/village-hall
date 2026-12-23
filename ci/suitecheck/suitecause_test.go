package suitecheck

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// A leg divergence is a gate cause, and a failed command a test cause beside it
// (R7): the real ci/suite.sh runs the database leg fixture through the real
// ci/unitrun.sh, with a scenario red on the Postgres leg alone and, where
// asked, a JUnit-to-Allure converter that exits 42. ci/summary.sh --cause then
// reads the results directory and prints the cause the build description gets.

// brokenConverter is a ci/junit2allure that fails as a report converter can.
const brokenConverter = "package main\n\nimport \"os\"\n\nfunc main() { os.Exit(42) }\n"

// suiteCause runs the Suite unit over the fixture and returns the cause line
// ci/summary.sh --cause prints for its results.
func suiteCause(t *testing.T, redOn string, converterFails bool) string {
	t.Helper()
	module, run, env := legFixtureModule(t, redOn, "BOARD_CI_PLAYWRIGHT=skip")
	if converterFails {
		if err := os.WriteFile(filepath.Join(module, "ci", "junit2allure", "main.go"), []byte(brokenConverter), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return suiteCauseIn(t, module, run, env)
}

// suiteCauseIn runs the Suite unit under ci/unitrun.sh in a fixture module
// legFixtureModule made and returns the cause line ci/summary.sh --cause prints.
func suiteCauseIn(t *testing.T, module string, run legFixtureRun, env []string) string {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	copyFile(t, filepath.Join(root, "ci", "unitrun.sh"), filepath.Join(module, "ci", "unitrun.sh"), 0o755)
	cmd := exec.Command("sh", filepath.Join(module, "ci", "unitrun.sh"), "Suite", "600", run.outdir, "--",
		"sh", filepath.Join(module, "ci", "suite.sh"))
	cmd.Dir = module
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	t.Logf("ci/unitrun.sh Suite output:\n%s", out)
	outcome := "pass"
	result := "pass"
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		outcome = "fail:" + strconv.Itoa(exit.ExitCode())
		result = "fail"
	default:
		t.Fatalf("ci/unitrun.sh: %v", err)
	}
	timing := filepath.Join(run.outdir, "distributed", "timing.md")
	if err := os.MkdirAll(filepath.Dir(timing), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(timing, []byte(causeTimingHead+"| Suite | "+result+" | 1 | int21h-ws | 0.1 | 5.0 | "+outcome+" |\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return causeOf(t, filepath.Join(root, "ci", "summary.sh"), run.outdir)
}

func TestSuiteCommandErrorBesideADivergenceIsTestAndGate(t *testing.T) {
	if got, want := suiteCause(t, "postgres", true), "cause: test, gate\n"; got != want {
		t.Fatalf("a converter exit 42 beside a Postgres-only divergence: cause %q, want %q", got, want)
	}
}

// The controls: the diverged scenario alone is a red test and a divergence, the
// converter error alone the test cause.
func TestSuiteDivergenceAddsAGateAndConverterErrorAloneIsTest(t *testing.T) {
	if got, want := suiteCause(t, "postgres", false), "cause: test, gate\n"; got != want {
		t.Errorf("a Postgres-only divergence alone: cause %q, want %q", got, want)
	}
	if got, want := suiteCause(t, "", true), "cause: test\n"; got != want {
		t.Errorf("a converter exit 42 alone: cause %q, want %q", got, want)
	}
}
