package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// realReport runs a scratch module's failing tests as ci/shard.sh runs a go
// shard, and gives the JUnit file they leave and the overlay flag.
func realReport(t *testing.T, dir string, env []string, flags ...string) (report []byte, overlay string) {
	t.Helper()
	names := t.TempDir()
	script, err := filepath.Abs("../go-test-names.sh")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("sh", script, names).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	overlay = "-overlay=" + filepath.Join(names, "overlay.json")
	file := filepath.Join(names, "junit.xml")
	cmd := scratchGo(dir, append([]string{"run", "gotest.tools/gotestsum@v1.13.0", "--junitfile", file,
		"--packages", "./...", "--", "-count=1", "-cover", "-coverpkg=./...", overlay}, flags...)...)
	cmd.Env = append(cmd.Env, env...)
	failedRun(t, cmd)
	if report, err = os.ReadFile(file); err != nil {
		t.Fatal(err)
	}
	return report, overlay
}

// judgedReport is realReport and what ci/shard.sh does next: the parents that
// ci/shardmerge -alone names, however many, run again as if their subtests passed.
// alone is that run's JUnit file, nil when there was nothing to run.
func judgedReport(t *testing.T, dir string, flags ...string) (report, alone []byte, overlay string) {
	t.Helper()
	return judgedWith(t, dir, nil, flags...)
}

// judgedWith is judgedReport with settings for the tests.
func judgedWith(t *testing.T, dir string, env []string, flags ...string) (report, alone []byte, overlay string) {
	t.Helper()
	report, overlay = realReport(t, dir, env, flags...)
	out := t.TempDir()
	write(t, out, "junit-go-01.xml", string(report))
	selected := filepath.Join(out, "selected")
	failed, err := goCases(out, "junit-go-01.xml")
	if err != nil {
		t.Fatal(err)
	}
	parents := parentsToJudge(failed)
	if len(parents.lines) == 0 {
		return report, nil, overlay
	}
	if err := writeAlone(dir, parents, selected, strings.TrimPrefix(overlay, "-overlay=")); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../go-test-alone.sh")
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(out, "alone.xml")
	cmd := scratchGo(dir, append([]string{"run", "gotest.tools/gotestsum@v1.13.0", "--junitfile", file,
		"--raw-command", "--", script, selected,
		fmt.Sprintf("env %s=1 '%s' -overlay '%s' -learn", asShardmerge, self, strings.TrimPrefix(overlay, "-overlay=")), "-count=1", "-vet=off",
		"-overlay=" + selected + ".overlay.json"}, flags...)...)
	cmd.Env = append(cmd.Env, env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("%q: %v\n%s", cmd.Args, err, out)
		}
	}
	alone, err = os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return report, alone, overlay
}

func suitesOf(t *testing.T, report []byte) []junitSuite {
	t.Helper()
	var file struct {
		Suites []junitSuite `xml:"testsuite"`
	}
	if err := xml.Unmarshal(report, &file); err != nil {
		t.Fatal(err)
	}
	return file.Suites
}

// A test that failed through a subtest counts beside it when it would have
// failed anyway, and not when it only passed the failure on by a call of its own.
// The tests of testdata/propagated are named for which they are.
func TestPassedOnFailuresDoNotCount(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/propagated")); err != nil {
		t.Fatal(err)
	}
	report, again, _ := judgedReport(t, dir)
	judged := map[string]bool{}
	for _, suite := range suitesOf(t, report) {
		for _, c := range suite.Cases {
			name := c.Name[strings.LastIndex(c.Name, "/")+1:]
			passedOn, own := strings.Contains(name, "PassedOn"), strings.HasPrefix(name, "TestOwn")
			if !passedOn && !own {
				continue
			}
			judged[name] = true
			if ownFailure(c) != failedByCall {
				t.Errorf("%s did not fail both ways:\n%+v", c.Name, c.Failure)
				continue
			}
			alone := func() (bool, error) {
				return failsAlone(func() ([]junitSuite, error) { return suitesOf(t, again), nil }, c)
			}
			if got, err := byItself(c, alone); err != nil || got != own {
				t.Errorf("%s: counts %v (%v), want %v:\n%s", c.Name, got, err, own, c.Failure.Text)
			}
		}
	}
	source, err := os.ReadFile("testdata/propagated/a/a_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range regexp.MustCompile(`(?m)^func (Test\w+)`).FindAllStringSubmatch(string(source), -1) {
		if !judged[name[1]] {
			t.Errorf("%s was not judged: it is named for neither kind, or did not fail", name[1])
		}
	}
}

// A data race is a failure of the test it is found in, whether that is the parent
// or a subtest of it.
func TestARaceCountsWhereItIsFound(t *testing.T) {
	const races = `package scratch

import "testing"

func race() {
	n, done := 0, make(chan bool)
	go func() { n++; close(done) }()
	n++
	<-done
}

func TestOwnRace(t *testing.T) {
	t.Run("a", func(t *testing.T) { t.Error("no") })
	race()
	if t.Failed() {
		t.Log("see above")
	}
}

func TestOwnBesideRace(t *testing.T) {
	t.Run("a", func(t *testing.T) { race() })
	t.Error("own")
}

func TestPassedOnRace(t *testing.T) {
	if !t.Run("a", func(t *testing.T) { race() }) {
		t.Error("a raced")
	}
}
`
	dir := t.TempDir()
	write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
	write(t, dir, "a/a_test.go", races)
	report, again, _ := judgedReport(t, dir, "-race")
	var got []string
	for _, suite := range suitesOf(t, report) {
		failures, err := independent(slices.DeleteFunc(suite.Cases, func(c junitCase) bool { return !c.failed() }),
			func() ([]junitSuite, error) { return suitesOf(t, again), nil })
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range failures {
			got = append(got, f.name)
		}
	}
	slices.Sort(got)
	if want := []string{"TestOwnBesideRace", "TestOwnBesideRace/a", "TestOwnRace", "TestOwnRace/a", "TestPassedOnRace/a"}; !slices.Equal(got, want) {
		t.Errorf("counted %q, want %q\n%s", got, want, report)
	}
}

// What a test says of itself stands on the line after its own "--- FAIL:".
func TestOwnFailureIsReadFromTheReport(t *testing.T) {
	alone := func() (bool, error) { return false, errors.New("asked") }
	for text, want := range map[string]struct {
		line string
		own  bool
	}{
		"--- FAIL: TestX (0.00s)\n    " + failedByCall + "\n":                                    {failedByCall, false},
		"--- FAIL: TestX (0.00s)\n    " + failedByRace + "\n":                                    {failedByRace, true},
		"=== RUN   TestX\n    --- FAIL: TestX (0.00s)\n        " + failedByCall + "\n":           {failedByCall, false},
		"--- FAIL: TestX (0.00s)\n    --- FAIL: TestX/a (0.00s)\n        " + failedByCall + "\n": {},
		"    " + failedByCall + "\n--- FAIL: TestX (0.00s)\n    a_test.go:3: no\n":               {},
		"--- FAIL: TestX (0.00s)": {},
		"panic: no":               {},
	} {
		c := junitCase{Name: "TestX", Failure: &junitText{Text: text}}
		if got := ownFailure(c); got != want.line {
			t.Errorf("%q says %q, want %q", text, got, want.line)
		}
		if own, err := byItself(c, alone); own != want.own || (err == nil) != own {
			t.Errorf("%q: counts %v (%v), want %v and to ask the run made for it otherwise", text, own, err, want.own)
		}
	}
	if got := ownFailure(junitCase{Name: "TestX"}); got != "" {
		t.Errorf("a test that passed says %q", got)
	}
}
