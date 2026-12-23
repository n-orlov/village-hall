package suitecheck

import (
	"os"
	"path/filepath"
	"testing"
)

// ci/legcompare unable to compare the legs is a command error of the Suite
// unit, never the divergence verdict (R5): the real ci/suite.sh runs the
// database leg fixture through the real ci/unitrun.sh with a scenario red on
// the SQLite leg alone, and ci/legcompare either exits 2 (the status it gives
// an input error, a leg's JUnit missing among them) or does not build.
// ci/suite.sh must record that as an "error:" line in suite-failures.txt and
// write no leg-divergence.txt line, so ci/summary.sh --cause prints "cause:
// test" alone. Recorded as "divergence" (what a `go run` of the tool, which
// exits 1 for any failing status, made of it) the build would blame the product.

// legcompareInputError fails as ci/legcompare does on an input error.
const legcompareInputError = "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\n" +
	"func main() {\n\tfmt.Fprintln(os.Stderr, \"legcompare: open junit-features-postgres.xml: no such file or directory\")\n\tos.Exit(2)\n}\n"

// legcompareBroken is a ci/legcompare that does not compile.
const legcompareBroken = "package main\n\nfunc main() { undefined() }\n"

// legcompareCase runs the Suite unit with ci/legcompare's source replaced by
// source ("" keeps the real one) and returns the Suite's failure record and
// the cause line ci/summary.sh --cause prints.
func legcompareCase(t *testing.T, source string) (string, string) {
	t.Helper()
	module, run, env := legFixtureModule(t, "sqlite", "BOARD_CI_PLAYWRIGHT=skip")
	if source != "" {
		if err := os.WriteFile(filepath.Join(module, "ci", "legcompare", "main.go"), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cause := suiteCauseIn(t, module, run, env)
	return run.read(t, "suite-failures.txt"), cause
}

func TestSuiteRecordsLegcompareInputErrorAsCommandError(t *testing.T) {
	record, cause := legcompareCase(t, legcompareInputError)
	if want := "scenarios sqlite\nerror: ci/legcompare exit 2\n"; record != want {
		t.Errorf("ci/legcompare exit 2: suite-failures.txt %q, want %q", record, want)
	}
	if want := "cause: test\n"; cause != want {
		t.Errorf("ci/legcompare exit 2 beside a SQLite failure: cause %q, want %q", cause, want)
	}
}

func TestSuiteRecordsLegcompareBuildFailureAsCommandError(t *testing.T) {
	record, cause := legcompareCase(t, legcompareBroken)
	if want := "scenarios sqlite\nerror: ci/legcompare build\n"; record != want {
		t.Errorf("ci/legcompare that does not build: suite-failures.txt %q, want %q", record, want)
	}
	if want := "cause: test\n"; cause != want {
		t.Errorf("ci/legcompare that does not build beside a SQLite failure: cause %q, want %q", cause, want)
	}
}

// The control: with the real ci/legcompare the legs are compared, the
// divergence is recorded as such, and it is a gate cause beside the failed
// test.
func TestSuiteRecordsARealDivergenceAsDivergence(t *testing.T) {
	record, cause := legcompareCase(t, "")
	if want := "scenarios sqlite\ndivergence\n"; record != want {
		t.Errorf("a SQLite-only divergence: suite-failures.txt %q, want %q", record, want)
	}
	if want := "cause: test, gate\n"; cause != want {
		t.Errorf("a SQLite-only divergence: cause %q, want %q", cause, want)
	}
}
