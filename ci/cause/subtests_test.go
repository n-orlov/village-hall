package cause

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// subtestCase is one of ci/cause/testdata/subtests/<case>: the title of a
// Godog scenario, and the name go test gave the TestFeatures subtest run with
// that title (go test -json's "Test"; a rune it does not print is the escape
// it wrote).
type subtestCase struct {
	dir, title, name string
}

func subtestCases(t *testing.T) []subtestCase {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join("testdata", "subtests", "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no testdata/subtests case: %v", err)
	}
	var cases []subtestCase
	for _, dir := range dirs {
		title, err := os.ReadFile(filepath.Join(dir, "title"))
		if err != nil {
			t.Fatal(err)
		}
		name, err := os.ReadFile(filepath.Join(dir, "name"))
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, subtestCase{dir, string(title), string(name)})
	}
	return cases
}

// TestSubtestFixturesAreWhatGoNames: the committed name of each fixture is
// what a real go test run of a subtest with that title names it, and the
// Go rewrite of the title is that name.
func TestSubtestFixturesAreWhatGoNames(t *testing.T) {
	fixtures, err := filepath.Abs(filepath.Join("testdata", "subtests"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-count=1", "-json", "./testdata/subtestsdriver")
	cmd.Env = append(os.Environ(), "SUBTEST_FIXTURES="+fixtures)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	var ee *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &ee) {
		t.Fatalf("go test: %v", err)
	}
	ran := map[string]bool{}
	for _, line := range strings.Split(out.String(), "\n") {
		var ev struct{ Action, Test string }
		if json.Unmarshal([]byte(line), &ev) == nil && ev.Action == "run" && ev.Test != "" {
			ran[ev.Test] = true
		}
	}
	if len(ran) != len(subtestCases(t))+1 {
		t.Fatalf("go test ran %d tests for %d fixtures:\n%s", len(ran), len(subtestCases(t)), out.String())
	}
	for _, c := range subtestCases(t) {
		if !ran[c.name] {
			t.Errorf("%s: go test named no subtest %q; it ran %v", c.dir, c.name, ran)
		}
		if want := subtest(c.title); want != c.name {
			t.Errorf("%s: the Go rewrite of the title is %q, go test named it %q", c.dir, want, c.name)
		}
	}
}

// TestCauseMatchesTheNameGoGaveAScenario: a Godog scenario whose title holds
// a zero-width space (U+200B), a soft hyphen (U+00AD) or a tab is the very
// TestFeatures subtest go test named it, so the Suite failure its divergence
// caused is flaky. The names are the ones go test gave (testdata/subtests).
func TestCauseMatchesTheNameGoGaveAScenario(t *testing.T) {
	for _, c := range subtestCases(t) {
		t.Run(filepath.Base(c.dir), func(t *testing.T) {
			name := func(title string) string {
				if title == c.title {
					return c.name
				}
				return subtest(title)
			}
			// Red on the SQLite leg alone, the one leg Godog's JUnit names
			// the scenario on, so the title must pair with the subtest name.
			dir, gate := suiteRecordsNamed(t, []scenario{{c.title, true, false}}, nil, name)
			if gate != 1 {
				t.Fatalf("ci/flakygate.sh: exit %d, want 1 on a leg divergence", gate)
			}
			if rc, out, errb := runScript(t, dir); rc != 0 || errb != "" || out != "cause: flaky\n" {
				t.Errorf("ci/cause.sh: exit %d, stdout %q, stderr %q, want cause: flaky", rc, out, errb)
			}
		})
	}
}
