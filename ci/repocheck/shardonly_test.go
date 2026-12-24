// shardonly_test.go runs ci/shard.sh --only, the run of a second opinion
// (docs/ci.md "The second opinion"), and the gate file that refuses one.
package repocheck

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShardDryRunOnly(t *testing.T) {
	dir := shardFixture(t)
	writeShardFile(t, filepath.Join(dir, "sel"), "features/a.feature:9\nfeatures/b.feature:12\n", 0o644)
	writeShardFile(t, filepath.Join(dir, "specs"), "e2e/wide.spec.ts\n", 0o644)
	writeShardFile(t, filepath.Join(dir, "specs.part.json"), "{}", 0o644)
	for _, tc := range []struct{ file, id, want, not string }{
		{"sel", "features-sqlite-01", " BOARD_GODOG_PATHS=features/a.feature:9,features/b.feature:12 ", ""},
		{"sel", "features-postgres-01", " BOARD_GODOG_PATHS=features/a.feature:9,features/b.feature:12 ", "c.feature"},
		{"specs", "e2e-02", ` E2E_PART=../specs.part.json npx playwright test --no-deps '/wide\.spec\.ts$'`, "timeline"},
		{"specs", "e2e-04", `E2E_PART=../specs.part.json`, "shardplan"},
		{"sel", "go-01", " --raw-command -- sh -c ", "./ci/a"},
	} {
		out, status := runShard(t, dir, cpuStubs(t, 8), nil, "--dry-run", "--only", tc.file, tc.id)
		if status != 0 || !strings.Contains(out, "ci/run.sh ci/shard.sh --inside --only "+tc.file+" "+tc.id+"\n") ||
			!strings.Contains(out, tc.want) || (tc.not != "" && strings.Contains(out, tc.not)) {
			t.Errorf("dry run of %s --only %s: exit %d, printed\n%s\nwant %q and no %q", tc.id, tc.file, status, out, tc.want, tc.not)
		}
	}
	writeShardFile(t, filepath.Join(dir, "empty"), "", 0o644)
	for _, args := range [][]string{
		{"--only", "none", "go-01"}, {"--only", "empty", "go-01"}, {"--only", "sel", "vitest"},
		{"--only", "sel", "e2e-02"}, {"--only", "/etc/hosts", "go-01"}, {"--only", "go-01"},
	} {
		if out, status := runShard(t, dir, "", nil, append([]string{"--dry-run"}, args...)...); status != 2 || out != "" {
			t.Errorf("ci/shard.sh --dry-run %q: exit %d, printed %q; want exit 2", args, status, out)
		}
	}
}

// A Go selection is one `go test` to a package, each with its own pattern, and
// one JUnit file of them all.
func TestShardRunOnlyGo(t *testing.T) {
	dir := shardFixture(t)
	stubs := cpuStubs(t, 8)
	writeShardFile(t, filepath.Join(stubs, "go"), `#!/bin/sh
case "$1 $2" in
    "run gotest.tools/"*)
        while [ "$1" != -- ]; do
            [ "$1" != --junitfile ] || echo '<testsuites/>' > "$2"
            shift
        done
        shift
        exec "$@"
        ;;
    "test -json")
        echo "go $*"
        for a; do case $a in -test.gocoverdir=*) [ -n "${STUB_NO_COVER:-}" ] || echo c > "${a#*=}/covcounters.1" ;; esac; done
        case "$*" in *TestFails*) exit 1 ;; esac
        ;;
esac
`, 0o755)
	writeShardFile(t, filepath.Join(dir, "sel"), "m/a\t^TestOne$|^TestTwo$/^x$\nm/b\t^TestFails$\n", 0o644)
	console, status := runShard(t, dir, stubs, []string{"BOARD_CI_OUT=second"}, "--inside", "--only", "sel", "go-01")
	if status != 1 {
		t.Errorf("exit %d though the second package failed, want 1:\n%s", status, console)
	}
	for _, want := range []string{
		"go test -json -p=2 -count=1 -skip ^TestFeatures$ -timeout=25m -covermode=set -cover -coverpkg=./... -run ^TestOne$|^TestTwo$/^x$ m/a -args -test.gocoverdir=",
		" -run ^TestFails$ m/b -args ",
	} {
		if !strings.Contains(console, want) {
			t.Errorf("no %q in\n%s", want, console)
		}
	}
	shardVerdict(t, filepath.Join(dir, "second"), "go-01", "failed")

	// The selected tests may be of a package that imports no code of the module
	// (ci/suitecheck), so their run counts nothing and is green all the same:
	// main #174's second opinion passed both tests and was red for it.
	writeShardFile(t, filepath.Join(dir, "passing"), "m/a\t^TestOne$\n", 0o644)
	console, status = runShard(t, dir, stubs, []string{"BOARD_CI_OUT=second", "STUB_NO_COVER=1"}, "--inside", "--only", "passing", "go-01")
	if status != 0 {
		t.Errorf("exit %d for a selection that passed and wrote no coverage data, want 0:\n%s", status, console)
	}
	shardVerdict(t, filepath.Join(dir, "second"), "go-01", "green")
	if _, err := os.Stat(filepath.Join(dir, "second", "gate-go-01.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a gate file for the selection: %v", err)
	}
}

// What fails a shard whose tests passed is written down, and what only follows
// from a failed test is not: a Go test binary that fails writes no counters.
func TestShardGateFile(t *testing.T) {
	stubs := cpuStubs(t, 8)
	writeShardFile(t, filepath.Join(stubs, "go"), shardStubGo, 0o755)
	for _, tc := range []struct {
		env  []string
		gate bool
	}{
		{[]string{"STUB_NO_COVER=1"}, true},
		{[]string{"STUB_NO_COVER=1", "STUB_STATUS=1"}, false},
		{[]string{"STUB_STATUS=1"}, false},
	} {
		dir := shardFixture(t)
		if _, status := runShard(t, dir, stubs, tc.env, "--inside", "go-01"); status != 1 {
			t.Errorf("%v: exit %d, want 1", tc.env, status)
		}
		_, err := os.Stat(filepath.Join(dir, "ci-results", "gate-go-01.txt"))
		if (err == nil) != tc.gate || (err != nil && !errors.Is(err, fs.ErrNotExist)) {
			t.Errorf("%v: gate file: %v, want one: %v", tc.env, err, tc.gate)
		}
	}
}
