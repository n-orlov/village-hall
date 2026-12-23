// Package alonetest runs real Go tests of a scratch module as ci/shard.sh runs a
// go shard, and their failed parents once more as if their subtests passed, for
// the tests of ci/shardmerge and ci/shardmerge/alone.
package alonetest

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/n-orlov/village-hall/ci/shardmerge/alone"
)

// asLearn has a test binary be `shardmerge -learn`, which ci/go-test-alone.sh
// calls: it hands its arguments to the test over the socket that this names, so
// that the test's own process does the work and has the coverage of it.
const asLearn = "TEST_AS_SHARDMERGE_LEARN"

// Main is the TestMain of a package that calls JudgedWith; after is called when
// its tests are through.
func Main(m *testing.M, after ...func()) {
	if socket := os.Getenv(asLearn); socket != "" {
		os.Exit(askToLearn(socket, os.Args[1:]))
	}
	code := m.Run()
	for _, f := range after {
		f()
	}
	os.Exit(code)
}

// askToLearn gives the exit code of the command.
func askToLearn(socket string, args []string) int {
	conn, err := net.Dial("unix", socket) //nolint:gosec // G704: a socket that serveLearn made
	if err == nil {
		defer func() { _ = conn.Close() }()
		err = json.NewEncoder(conn).Encode(args)
	}
	var said string
	if err == nil {
		err = json.NewDecoder(conn).Decode(&said)
	}
	if err != nil {
		said = err.Error()
	}
	if said != "" {
		fmt.Fprintln(os.Stderr, "shardmerge -learn:", said)
		return 2
	}
	return 0
}

// serveLearn does what askToLearn asks for until the test ends, for the scratch
// module in dir, and gives the command that asks.
func serveLearn(t *testing.T, dir, base string) string {
	t.Helper()
	// Not under t.TempDir: a socket's path may have some 100 characters only.
	at, err := os.MkdirTemp("", "learn")
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(at, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan struct{})
	go func() {
		defer close(served)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = json.NewEncoder(conn).Encode(learn(conn, dir))
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-served
		_ = os.RemoveAll(at)
	})
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("env %s='%s' '%s' -overlay '%s' -learn", asLearn, socket, self, base)
}

// learn does it once, and says why it could not.
func learn(asked io.Reader, dir string) string {
	var args []string
	if err := json.NewDecoder(asked).Decode(&args); err != nil {
		return err.Error()
	}
	// -overlay <base> -learn <file> <overlay to write> <package> <parent>
	if len(args) != 7 || args[0] != "-overlay" || args[2] != "-learn" {
		return fmt.Sprintf("not its arguments: %q", args)
	}
	if err := alone.Learn(dir, args[1], args[3], args[4], args[5], args[6]); err != nil {
		return err.Error()
	}
	return ""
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
	file := filepath.Join(out, "alone.xml")
	cmd := ScratchGo(dir, append([]string{"run", "gotest.tools/gotestsum@v1.13.0", "--junitfile", file,
		"--raw-command", "--", script(t, "go-test-alone.sh"), selected,
		serveLearn(t, dir, base), "-count=1", "-vet=off",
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
		ran = append(ran, testsWith(t, out, "run")...)
		failed = append(failed, testsWith(t, out, "fail")...)
	}
	slices.Sort(ran)
	slices.Sort(failed)
	return ran, failed
}

// testsWith are the tests that `go test -json` reports this of.
func testsWith(t *testing.T, said []byte, action string) []string {
	t.Helper()
	var tests []string
	for event := range strings.Lines(string(said)) {
		var e struct{ Action, Package, Test string }
		if err := json.Unmarshal([]byte(event), &e); err != nil {
			t.Fatal(err)
		}
		if e.Test != "" && e.Action == action {
			tests = append(tests, strings.TrimPrefix(e.Package, "scratch/")+" "+e.Test)
		}
	}
	return tests
}
