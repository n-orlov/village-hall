package alonetest

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const failing = `package a

import "testing"

func TestP(t *testing.T) {
	t.Run("x", func(t *testing.T) {
		if len(t.Name()) > 0 {
			t.Error("no")
		}
	})
	if t.Failed() {
		t.Error("a subtest")
	}
}
`

// What the packages beside this one hold ci/shardmerge/alone to: a run as
// ci/shard.sh makes it, the run of its parents alone, and one of the failed tests.
func TestAScratchModuleRunsAsAShardDoes(t *testing.T) {
	dir := t.TempDir()
	Write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
	Write(t, dir, "p0/a_test.go", failing)
	junit, again, overlay := Judged(t, dir)
	for _, suite := range SuitesOf(t, junit) {
		counted, err := Counted(t, suite, again)
		if err != nil || len(counted) != 1 || counted[0].Name != "TestP/x" {
			t.Errorf("%s: counted %v (%v), want TestP/x alone", suite.Name, counted, err)
		}
		if n := TrimPackage(suite.Name); n != "0" {
			t.Errorf("the package is number %q", n)
		}
	}
	ran, failed := Rerun(t, dir, overlay, []string{"scratch/p0\t^TestP$/^x$\t^TestP$/^x$/.*"})
	if got := strings.Join(ran, ",") + " " + strings.Join(failed, ","); got != "p0 TestP,p0 TestP/x p0 TestP,p0 TestP/x" {
		t.Errorf("ran and failed %q", got)
	}
	if control := SuitesOf(t, Control(t, dir)); len(control) != 1 || len(control[0].Cases) != 2 {
		t.Errorf("the control ran %v", control)
	}
	if got := InA([]string{"TestP"}); got[0] != "a TestP" {
		t.Errorf("in a: %q", got)
	}
	Write(t, dir, "p0/a_test.go", "package a\n\nimport \"testing\"\n\nfunc TestQ(t *testing.T) { t.Error(\"no\") }\n")
	if _, again, _ := Judged(t, dir); again != nil {
		t.Errorf("no parent failed, and yet some ran alone:\n%s", again)
	}
}

// A test binary that is `shardmerge -learn` has the test do the work, and fails with
// what the test says.
func TestLearningIsAskedOfTheTest(t *testing.T) {
	dir := t.TempDir()
	Write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
	Write(t, dir, "p0/a_test.go", failing)
	Write(t, dir, "base.json", `{"Replace": {}}`)
	Write(t, dir, "noted", filepath.Join(dir, "p0/a_test.go")+":8\n")
	base := filepath.Join(dir, "base.json")
	command := serveLearn(t, dir, base)
	socket := regexp.MustCompile(asLearn + "='([^']*)'").FindStringSubmatch(command)
	if socket == nil {
		t.Fatalf("no socket in %q", command)
	}
	learned := filepath.Join(dir, "learned.json")
	of := func(noted string) []string {
		return []string{"-overlay", base, "-learn", filepath.Join(dir, noted), learned, "scratch/p0", "TestP"}
	}
	if code := askToLearn(socket[1], of("noted")); code != 0 {
		t.Errorf("exit %d", code)
	}
	if data, err := os.ReadFile(learned); err != nil || !strings.Contains(string(data), "a_test.go") {
		t.Errorf("the overlay is %s (%v)", data, err)
	}
	for name, args := range map[string][]string{"nothing noted": of("none"), "other arguments": {"-learn"}} {
		if code := askToLearn(socket[1], args); code != 2 {
			t.Errorf("%s: exit %d, want 2", name, code)
		}
	}
	if code := askToLearn(filepath.Join(dir, "none"), of("noted")); code != 2 {
		t.Errorf("nobody to ask: exit %d, want 2", code)
	}
	if said := learn(strings.NewReader("{"), dir); said == "" {
		t.Error("a question that cannot be read is taken")
	}
}

func TestMain(m *testing.M) { Main(m) }
