package suitecheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The build description's cause line comes from ci/summary.sh --cause, which
// carries ci/cause.sh's line whole. These tests run ci/summary.sh itself, not the
// Jenkinsfile's step and not ci/cause.sh alone, over a results directory whose
// records yield "cause: test, flaky": a listed leg divergence explains the Suite
// unit's failure, and the Lint unit failed on a command error no list explains.

const causeTimingHead = "| unit | result | attempt | node | queue (min) | run (min) | outcome |\n" +
	"|------|--------|---------|------|-------------|-----------|---------|\n"

const causeSuiteFailure = "unit Suite: failed with exit status 1 after 20 min 0 s\nfailing tests: 2\n" +
	"  junit-features-gotestsum.xml: board/features :: TestFeatures\n" +
	"  junit-features-gotestsum.xml: board/features :: TestFeatures/A_booked_slot_clashes\n"

// causeRecords writes the records of that build into a fresh directory.
func causeRecords(t *testing.T, flaky bool) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"distributed/timing.md": causeTimingHead +
			"| Suite | fail | 1 | int21h-ws | 0.1 | 20.0 | fail:1 |\n" +
			"| Lint | fail | 1 | int21h-ws | 0.1 | 1.0 | fail:2 |\n",
		"unit-failure-suite.txt": causeSuiteFailure,
	}
	if flaky {
		files["leg-divergence.txt"] = "DIVERGENT board/features TestFeatures/A_booked_slot_clashes: sqlite=green postgres=red\n"
	}
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// summaryTree makes a directory holding a copy of ci/summary.sh in which the line
// that carries ci/cause.sh's line is replaced by repl (nothing is replaced when
// repl is empty), and ci/cause.sh beside it (the script finds it next to
// itself). awk does the replacement, so the copy is the real script but for that
// line. It returns the copy's path.
func summaryTree(t *testing.T, root, carry, repl string) string {
	t.Helper()
	tree := t.TempDir()
	copyPath := filepath.Join(tree, "summary.sh")
	out, err := os.Create(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = out.Close() }()
	cmd := exec.Command("awk", `BEGIN { carry = ENVIRON["carry"]; repl = ENVIRON["repl"] } repl != "" && $0 == carry { print repl; hit = 1; next } { print } END { exit repl != "" && !hit }`,
		filepath.Join(root, "ci", "summary.sh"))
	cmd.Env = append(os.Environ(), "carry="+carry, "repl="+repl)
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		t.Fatalf("ci/summary.sh no longer holds the line %q: %v", carry, err)
	}
	if err := os.Symlink(filepath.Join(root, "ci", "cause.sh"), filepath.Join(tree, "cause.sh")); err != nil {
		t.Fatal(err)
	}
	return copyPath
}

// causeOf runs `summary.sh --cause <dir>` and returns its stdout.
func causeOf(t *testing.T, script, dir string) string {
	t.Helper()
	out, err := exec.Command("sh", script, "--cause", dir).Output()
	if err != nil {
		t.Fatalf("ci/summary.sh --cause: %v", err)
	}
	return string(out)
}

const wantJoined = "cause: test, flaky\n"

func TestSummaryCarriesTheJoinedCauseLineWhole(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "ci", "summary.sh")
	if got := causeOf(t, script, causeRecords(t, true)); got != wantJoined {
		t.Fatalf("ci/summary.sh --cause printed %q, want %q", got, wantJoined)
	}
	// With no list the same records are a single test cause, and with no
	// record at all there is nothing for the description.
	if got, want := causeOf(t, script, causeRecords(t, false)), "cause: test\n"; got != want {
		t.Fatalf("ci/summary.sh --cause without the list printed %q, want %q", got, want)
	}
	if got := causeOf(t, script, t.TempDir()); got != "" {
		t.Fatalf("ci/summary.sh --cause over no records printed %q, want nothing", got)
	}
}

// The check above must fail for a summary.sh that drops the line or cuts it at
// the ", ": each breakage is applied to a copy and run the same way.
func TestSummaryCauseCheckFailsWhenTheLineIsDroppedOrCut(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	const carry = `    sh "$here/cause.sh" "$2" | grep '^cause: ' || true`
	for name, replacement := range map[string]string{
		"drops the line":     `true`,
		"cuts at the comma":  `sh "$here/cause.sh" "$2" | grep '^cause: ' | cut -d, -f1 || true`,
		"keeps one cause":    `sh "$here/cause.sh" "$2" | grep '^cause: ' | sed 's/, .*//' || true`,
		"prints no newline":  `printf '%s' "$(sh "$here/cause.sh" "$2" | grep '^cause: ')" || true`,
		"first word only":    `sh "$here/cause.sh" "$2" | grep '^cause: ' | awk '{print $1, $2}' || true`,
		"prints another one": `echo "cause: test"`,
	} {
		t.Run(name, func(t *testing.T) {
			script := summaryTree(t, root, carry, "    "+replacement)
			if got := causeOf(t, script, causeRecords(t, true)); got == wantJoined {
				t.Fatalf("the broken ci/summary.sh still printed %q", got)
			}
		})
	}
	// The unbroken copy passes, so the failures above are the breakage's.
	if got := causeOf(t, summaryTree(t, root, carry, ""), causeRecords(t, true)); got != wantJoined {
		t.Fatalf("copy of ci/summary.sh printed %q, want %q", got, wantJoined)
	}
}
