// Package alonetest runs real Go tests of a scratch module as ci/shard.sh runs a
// go shard, and their failed parents once more as if their subtests passed, for
// the tests of ci/shardmerge and ci/shardmerge/alone.
package alonetest

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/n-orlov/village-hall/ci/shardmerge/alone"
)

// AsShardmerge has a test binary be `shardmerge -learn`, which
// ci/go-test-alone.sh calls.
const AsShardmerge = "TEST_AS_SHARDMERGE"

// Main is the TestMain of a package that calls JudgedWith and is not the command
// itself.
func Main(m *testing.M) {
	if os.Getenv(AsShardmerge) == "" {
		os.Exit(m.Run())
	}
	// -overlay <base> -learn <file> <overlay to write> <package> <parent>
	args := os.Args[1:]
	if len(args) != 7 || args[0] != "-overlay" || args[2] != "-learn" {
		fmt.Fprintf(os.Stderr, "not the arguments of shardmerge -learn: %q\n", args)
		os.Exit(2)
	}
	if err := alone.Learn(".", args[1], args[3], args[4], args[5], args[6]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(0)
}

// Write writes a file of a scratch directory.
func Write(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

var checkout = sync.OnceValues(func() (string, error) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}").Output()
	return strings.TrimSpace(string(out)), err
})

// script is a script of ci/, whichever package's directory the test runs in.
func script(t *testing.T, name string) string {
	t.Helper()
	dir, err := checkout()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "ci", name)
}

// ScratchGo is a go command in the scratch module, with no setting of the run
// this test is part of.
func ScratchGo(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("go", args...) //nolint:gosec // G204: the test's own arguments
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	return cmd
}

// failedRun: the command ran to its end and exited 1, as tests that fail do.
func failedRun(t *testing.T, cmd *exec.Cmd) []byte {
	t.Helper()
	out, err := cmd.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("%q: want failed tests, got %v\n%s", cmd.Args, err, out)
	}
	return out
}

// report runs a scratch module's failing tests as ci/shard.sh runs a go
// shard, and gives the JUnit file they leave and the overlay flag.
func report(t *testing.T, dir string, env []string, flags ...string) (junit []byte, overlay string) {
	t.Helper()
	names := t.TempDir()
	cmd := exec.Command("sh", script(t, "go-test-names.sh"), names) //nolint:gosec // G204: the repository's own script
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%q: %v\n%s", cmd.Args, err, out)
	}
	overlay = "-overlay=" + filepath.Join(names, "overlay.json")
	file := filepath.Join(names, "junit.xml")
	cmd = ScratchGo(dir, append([]string{"run", "gotest.tools/gotestsum@v1.13.0", "--junitfile", file,
		"--packages", "./...", "--", "-count=1", "-cover", "-coverpkg=./...", overlay}, flags...)...)
	cmd.Env = append(cmd.Env, env...)
	failedRun(t, cmd)
	return read(t, file), overlay
}

func read(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(file) //nolint:gosec // G304: a file of the test's own directory
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Judged runs the module's tests and then does what ci/shard.sh does next: the
// parents that ci/shardmerge -alone names, however many, run again as if their
// subtests passed. again is that run's JUnit file, nil when there was nothing to
// run.
func Judged(t *testing.T, dir string, flags ...string) (junit, again []byte, overlay string) {
	t.Helper()
	return JudgedWith(t, dir, nil, flags...)
}

// JudgedWith is Judged with settings for the tests.
func JudgedWith(t *testing.T, dir string, env []string, flags ...string) (junit, again []byte, overlay string) {
	t.Helper()
	junit, overlay = report(t, dir, env, flags...)
	out := t.TempDir()
	Write(t, out, "junit-go-01.xml", string(junit))
	selected := filepath.Join(out, "selected")
	failed, err := alone.FailedCases(out, "junit-go-01.xml")
	if err != nil {
		t.Fatal(err)
	}
	parents := alone.Parents(failed)
	if len(parents) == 0 {
		return junit, nil, overlay
	}
	base := strings.TrimPrefix(overlay, "-overlay=")
	if err := alone.Write(dir, parents, selected, base); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(out, "alone.xml")
	cmd := ScratchGo(dir, append([]string{"run", "gotest.tools/gotestsum@v1.13.0", "--junitfile", file,
		"--raw-command", "--", script(t, "go-test-alone.sh"), selected,
		fmt.Sprintf("env %s=1 '%s' -overlay '%s' -learn", AsShardmerge, self, base), "-count=1", "-vet=off",
		"-overlay=" + selected + ".overlay.json"}, flags...)...)
	cmd.Env = append(cmd.Env, env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("%q: %v\n%s", cmd.Args, err, out)
		}
	}
	return junit, read(t, file), overlay
}

// SuitesOf reads a JUnit file.
func SuitesOf(t *testing.T, junit []byte) []alone.Suite {
	t.Helper()
	var file struct {
		Suites []alone.Suite `xml:"testsuite"`
	}
	if err := xml.Unmarshal(junit, &file); err != nil {
		t.Fatal(err)
	}
	return file.Suites
}

// Counted are the failures of a suite that count, by the runs of again.
func Counted(t *testing.T, suite alone.Suite, again []byte) ([]alone.Case, error) {
	t.Helper()
	failed := slices.DeleteFunc(suite.Cases, func(c alone.Case) bool { return !c.Failed() })
	return alone.Independent(failed, func() ([]alone.Suite, error) { return SuitesOf(t, again), nil })
}

// Control is the JUnit file of the module's tests with these settings, in a run
// of plain `go test`.
func Control(t *testing.T, dir string, env ...string) []byte {
	t.Helper()
	file := filepath.Join(t.TempDir(), "junit.xml")
	cmd := ScratchGo(dir, "run", "gotest.tools/gotestsum@v1.13.0", "--junitfile", file, "--packages", "./...", "--", "-count=1")
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	if _, missing := os.Stat(file); missing != nil {
		t.Fatalf("%v, %v\n%s", err, missing, out)
	}
	return read(t, file)
}

// TrimPackage is the number of the scratch package p0, p1 and on.
func TrimPackage(name string) string { return strings.TrimPrefix(name, "scratch/p") }

// InA names tests of the package a.
func InA(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "a " + n
	}
	return out
}

// Rerun runs a selection's lines as ci/shard.sh --only does (ci/repocheck
// TestShardRunOnlyGo), and gives the tests that ran and those that failed.
func Rerun(t *testing.T, dir, overlay string, lines []string) (ran, failed []string) {
	t.Helper()
	for _, line := range lines {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			t.Fatalf("the line %q is not a package, what to run and what to skip", line)
		}
		out := failedRun(t, ScratchGo(dir, "test", "-json", "-count=1", overlay,
			"-run", fields[1], "-skip", "^TestFeatures$|"+fields[2], fields[0]))
		for event := range strings.Lines(string(out)) {
			var e struct{ Action, Package, Test string }
			if err := json.Unmarshal([]byte(event), &e); err != nil {
				t.Fatal(err)
			}
			switch {
			case e.Test == "":
			case e.Action == "run":
				ran = append(ran, strings.TrimPrefix(e.Package, "scratch/")+" "+e.Test)
			case e.Action == "fail":
				failed = append(failed, strings.TrimPrefix(e.Package, "scratch/")+" "+e.Test)
			}
		}
	}
	slices.Sort(ran)
	slices.Sort(failed)
	return ran, failed
}
