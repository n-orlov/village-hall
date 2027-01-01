package repocheck

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The attempt classifier (ci/attempt-class.sh, R5): what ended a unit's try,
// whether it is tried again, and the cause after the last try.

// scriptLine runs a script with PATH alone and returns its stdout and status.
func scriptLine(t *testing.T, script string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, err := cmd.Output()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return strings.TrimSuffix(string(out), "\n"), 0
	case errors.As(err, &ee):
		return strings.TrimSuffix(string(out), "\n"), ee.ExitCode()
	default:
		t.Fatalf("run %s %q: %v", script, args, err)
		return "", -1
	}
}

func TestAttemptClassTable(t *testing.T) {
	script := repoScript(t, "ci/attempt-class.sh")
	cases := []struct {
		cause  string
		stage  string
		status string
		log    string
		// after3 is the line after the third try; a cause that is not
		// retried stops with its own name on every try.
		retried bool
		after3  string
	}{
		{"agent lost", "run", "lost", "", true, "infrastructure: agent lost on 3 nodes"},
		{"agent silent", "run", "-1", "", true, "infrastructure: agent silent on 3 nodes"},
		{"Docker unavailable", "docker", "1", "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\n", true, "infrastructure: Docker unavailable on 3 nodes"},
		{"disk full", "run", "1", "go: writing stat cache: write /go-cache/x: no space left on device\n", true, "infrastructure: disk full on 3 nodes"},
		{"checkout failed", "checkout", "1", "fatal: unable to access the repository\n", true, "infrastructure: checkout failed on 3 nodes"},
		{"image pull failed", "image", "1", "ERROR: failed to solve: dial tcp: lookup cache: no such host\n", true, "infrastructure: image pull failed on 3 nodes"},
		{"unstash failed", "unstash", "1", "No such saved stash 'web-dist'\n", true, "infrastructure: unstash failed on 3 nodes"},
		{"shard bound reached", "run", "bound", "", true, "timed out on 3 nodes"},
		// As main #171's features shard printed it on a phone with a 39-bit kernel.
		{"race detector unavailable", "run", "1", "=== FAIL: features  (0.00s)\nFATAL: ThreadSanitizer: unsupported VMA range\nFATAL: Found 39 - Supported 48\nFAIL\tgithub.com/n-orlov/village-hall/features\t0.023s\n", true, "infrastructure: race detector unavailable on 3 nodes"},
		{"race detector unavailable", "race", "1", "", true, "infrastructure: race detector unavailable on 3 nodes"},
		{"Docker unavailable", "race", "125", "", true, "infrastructure: Docker unavailable on 3 nodes"},
		{"test failure", "run", "1", "--- FAIL: TestX (0.01s)\nFAIL\n", false, "test failure"},
		{"abort", "run", "abort", "", false, "abort"},
	}
	for _, c := range cases {
		t.Run(c.cause, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "try.log")
			if err := os.WriteFile(log, []byte(c.log), 0o644); err != nil {
				t.Fatal(err)
			}
			for try := 1; try <= 4; try++ {
				want := "stop: " + c.cause
				switch {
				case c.retried && try < 3:
					want = "retry: " + c.cause
				case c.retried:
					want = "stop: " + c.after3
				}
				got, rc := scriptLine(t, script, strconv.Itoa(try), c.stage, c.status, log)
				if rc != 0 || got != want {
					t.Errorf("try %d: %q (exit %d), want %q", try, got, rc, want)
				}
			}
		})
	}
}

// The other ways the Jenkinsfile and the tools say the same causes.
func TestAttemptClassReadsStatusAndLog(t *testing.T) {
	script := repoScript(t, "ci/attempt-class.sh")
	cases := []struct {
		name, stage, status, log, want string
	}{
		{"silent by name", "checkout", "silent", "", "retry: agent silent"},
		{"a step that lost its command", "run", "-1", "no space left on device\n", "retry: agent silent"},
		{"a step that never started its command", "run", "-2", "", "retry: agent silent"},
		{"ci/unitrun.sh cut the command", "run", "124", "", "retry: shard bound reached"},
		{"the bound during the image build", "image", "bound", "", "retry: shard bound reached"},
		{"abort during checkout", "checkout", "abort", "fatal: no space left on device\n", "stop: abort"},
		{"docker info failed, nothing printed", "docker", "1", "", "retry: Docker unavailable"},
		{"docker run failed", "run", "125", "", "retry: Docker unavailable"},
		{"the daemon went during the run", "run", "1", "ok\ndocker: Cannot connect to the Docker daemon at tcp://x. Is the docker daemon running?\n", "retry: Docker unavailable"},
		{"the daemon gone during the image pull", "image", "1", "error during connect: Get \"http://x\": EOF\n", "retry: Docker unavailable"},
		{"a test quoting the Docker client", "run", "1", "    x_test.go:1: stderr: Cannot connect to the Docker daemon\n", "stop: test failure"},
		// As main #174's go shard printed it: ci/suitecheck on a 39-bit phone.
		{"a run under -race that a test started", "run", "1", "        FATAL: ThreadSanitizer: unsupported VMA range\n        FATAL: Found 39 - Supported 48\n        FAIL unit\n--- FAIL: TestSuiteScript (42.75s)\n", "retry: race detector unavailable"},
		{"a test that quotes the race detector", "run", "1", "    x_test.go:1: got FATAL: ThreadSanitizer: unsupported VMA range\n", "stop: test failure"},
		{"npm's disk full", "run", "1", "npm error code ENOSPC\n", "retry: disk full"},
		{"disk full in a checkout", "checkout", "128", "error: unable to write file: No space left on device\n", "retry: disk full"},
		{"124 outside a run is the step's failure", "checkout", "124", "", "retry: checkout failed"},
		{"an OOM-killed command", "run", "137", "", "stop: test failure"},
	}
	for _, c := range cases {
		dir := t.TempDir()
		log := filepath.Join(dir, "try.log")
		if err := os.WriteFile(log, []byte(c.log), 0o644); err != nil {
			t.Fatal(err)
		}
		// A log that was never written is skipped.
		got, rc := scriptLine(t, script, "1", c.stage, c.status, filepath.Join(dir, "none.log"), log)
		if rc != 0 || got != c.want {
			t.Errorf("%s: %q (exit %d), want %q", c.name, got, rc, c.want)
		}
	}
}

// A Stability run keeps its log in a file and prints an excerpt of it, which is
// what the classifier reads. As main #182's Stability 1 on a 39-bit phone:
// ci/suitecheck's -race fixtures printed the race detector's refusal inside a
// test's output, far above the log's tail, and the unit ended red.
func TestAStabilityRunTheRaceDetectorRefusedIsRetried(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ printed, want string }{
		"refused":       {"        FATAL: ThreadSanitizer: unsupported VMA range\n        FATAL: Found 39 - Supported 48\n", "retry: race detector unavailable"},
		"a test failed": {"", "stop: test failure"},
	} {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "ci"), 0o755); err != nil {
			t.Fatal(err)
		}
		run := "#!/bin/sh\ncat <<'EOF'\n--- FAIL: TestSuiteScript (8.40s)\n" + c.printed +
			strings.Repeat("a line of another package\n", 100) + "FAIL\nEOF\nexit 1\n"
		for file, content := range map[string]string{"stability.sh": readRepoFile(t, "ci", "stability.sh"), "run.sh": run} {
			if err := os.WriteFile(filepath.Join(root, "ci", file), []byte(content), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("sh", filepath.Join(root, "ci", "stability.sh"), "1")
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TMPDIR=" + root}
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("%s: a failed run passed:\n%s", name, out)
		}
		log := filepath.Join(root, "try.log")
		if err := os.WriteFile(log, out, 0o644); err != nil {
			t.Fatal(err)
		}
		if got, rc := scriptLine(t, repoScript(t, "ci/attempt-class.sh"), "1", "run", "1", log); rc != 0 || got != c.want {
			t.Errorf("%s: %q (exit %d), want %q; the script printed:\n%s", name, got, rc, c.want, out)
		}
	}
}

func TestAttemptClassRefusesWhatItCannotRead(t *testing.T) {
	script := repoScript(t, "ci/attempt-class.sh")
	for _, args := range [][]string{
		{},
		{"1", "run"},
		{"0", "run", "1"},
		{"x", "run", "1"},
		{"1", "lint", "1"},
		{"1", "run", "0"},
		{"1", "run", ""},
		{"1", "run", "timeout"},
	} {
		if got, rc := scriptLine(t, script, args...); rc != 2 || got != "" {
			t.Errorf("%q: %q (exit %d), want exit 2 and no line", args, got, rc)
		}
	}
}

func TestNodeLabelExcludesFailedNodes(t *testing.T) {
	script := repoScript(t, "ci/node-label.sh")
	const pool = "pool && docker"
	online := "node-a\nnode-b\nnode-c"
	cases := []struct {
		name   string
		online string
		failed []string
		want   string
	}{
		{"no failure yet", online, nil, pool},
		{"one failed node", online, []string{"node-a"}, `(pool && docker) && !"node-a"`},
		{"two failed nodes", online, []string{"node-a", "node-b"}, `(pool && docker) && !"node-a" && !"node-b"`},
		{"the same node twice", online, []string{"node-a", "node-a"}, `(pool && docker) && !"node-a"`},
		{"a try that got no node", online, []string{"", "node-b"}, `(pool && docker) && !"node-b"`},
		{"a lost node is offline", "node-b", []string{"node-a"}, `(pool && docker) && !"node-a"`},
		{"a name that holds another", "node-1\nnode-10", []string{"node-1"}, `(pool && docker) && !"node-1"`},
		{"no other node online after one", "node-a", []string{"node-a"}, pool},
		{"no other node online after two", "node-a\nnode-b\n", []string{"node-a", "node-b"}, pool},
		{"no node online", "", []string{"node-a"}, pool},
	}
	for _, c := range cases {
		got, rc := scriptLine(t, script, append([]string{pool, c.online}, c.failed...)...)
		if rc != 0 || got != c.want {
			t.Errorf("%s: %q (exit %d), want %q", c.name, got, rc, c.want)
		}
	}
	for _, args := range [][]string{{pool}, {"", online}, {pool, online, `a"b`}, {pool, online, `a\b`}} {
		if got, rc := scriptLine(t, script, args...); rc != 2 || got != "" {
			t.Errorf("%s: %q (exit %d), want exit 2 and no line", fmt.Sprintf("%q", args), got, rc)
		}
	}
}
