// shardalone_test.go: what ci/shard.sh runs after a go shard failed, for
// ci/shardmerge to judge its failed parents by (docs/ci.md "The second
// opinion"), with a stand-in for go.
package repocheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shardAloneGo stands in for go. ci/shardmerge -alone selects a parent unless
// STUB_NONE is set; a test run says what it was given and which parent it is made
// for. That of TestP/sub crashes, but for one with its failing subtests stopped, and
// that of TestP notes a failure that the changed files do not know of.
const shardAloneGo = `#!/bin/sh
if [ "$2" = ./ci/junit2allure ]; then exit 0; fi
if [ "$2" = ./ci/shardmerge ]; then
    echo "shardmerge $*"
    [ -z "${STUB_NONE:-}" ] || exit 0
    case " $* " in *" -learn "*) exit 0 ;; esac
    while [ "$1" != -select ]; do shift; done
    printf 'm/a\t^TestP$\tTestP\t61\nm/a\t^TestP$\tTestP/sub\t61\n' > "$2"
    exit 0
fi
case "$1 $2" in
    "run gotest.tools/"*)
        junit= raw=
        while [ $# -gt 0 ] && [ "$1" != -- ]; do
            [ "$1" != --junitfile ] || junit=$2
            [ "$1" != --raw-command ] || raw=yes
            shift
        done
        echo '<testsuites/>' > "$junit"
        if [ -n "$raw" ]; then shift; exec "$@"; fi
        echo "first run, alone=${GOTEST_SUBTESTS_ALONE:-no}"
        exit "${STUB_STATUS:-0}"
        ;;
    "test -json")
        echo "go $* alone=${GOTEST_SUBTESTS_ALONE:-no} stop=${GOTEST_SUBTESTS_STOP:-no}"
        if [ "${GOTEST_SUBTESTS_ALONE:-no} ${GOTEST_SUBTESTS_STOP:-no}" = "TestP/sub 0" ]; then
            echo '{"Action":"output","Output":"panic: gone on too far\n"}'
        fi
        [ "$GOTEST_SUBTESTS_ALONE" != TestP ] || echo "a_test.go:7" >> "$GOTEST_SUBTESTS_FAILURES"
        exit 1
        ;;
esac
`

// aloneRun is what a run for a parent of the stand-in's ends in.
func aloneRun(parent string) string {
	return "-timeout=61s -run ^TestP$ -skip ^TestFeatures$ m/a alone=" + parent + " stop=0"
}

func TestShardRunJudgesFailedParentsAlone(t *testing.T) {
	stubs := cpuStubs(t, 8)
	writeShardFile(t, filepath.Join(stubs, "go"), shardAloneGo, 0o755)
	for name, c := range map[string]struct {
		env    []string
		only   bool
		status int
		alone  bool
	}{
		"failed":             {env: []string{"STUB_STATUS=1"}, status: 1, alone: true},
		"no parent to judge": {env: []string{"STUB_STATUS=1", "STUB_NONE=1"}, status: 1},
		"green":              {status: 1}, // the stub leaves no coverage data
		"a second opinion":   {only: true, status: 1},
	} {
		dir := shardFixture(t)
		// The overlay's script makes the directory that the selection goes into.
		writeShardFile(t, filepath.Join(dir, "ci", "go-test-names.sh"), "#!/bin/sh\nmkdir -p \"$1\"\n", 0o755)
		writeShardFile(t, filepath.Join(dir, "ci", "go-test-alone.sh"), readRepoFile(t, "ci", "go-test-alone.sh"), 0o755)
		args := []string{"--inside", "go-01"}
		if c.only {
			writeShardFile(t, filepath.Join(dir, "sel"), "m/a\t^TestOne$\t\n", 0o644)
			args = []string{"--inside", "--only", "sel", "go-01"}
		}
		tmp := t.TempDir()
		console, status := runShard(t, dir, stubs, append(c.env, "TMPDIR="+tmp), args...)
		if status != c.status {
			t.Errorf("%s: exit %d, want %d:\n%s", name, status, c.status, console)
		}
		ran := strings.Contains(console, "alone=TestP")
		if ran != c.alone {
			t.Errorf("%s: parents run alone %v, want %v:\n%s", name, ran, c.alone, console)
		}
		if _, err := os.Stat(filepath.Join(dir, "ci-results", "alone-go-01.xml")); (err == nil) != c.alone {
			t.Errorf("%s: alone-go-01.xml: %v, want one: %v", name, err, c.alone)
		}
		if !c.alone {
			continue
		}
		names := tmp + "/shard-test-names-go-01"
		for _, want := range []string{
			"first run, alone=no",
			"shardmerge run ./ci/shardmerge -dir " + filepath.Join(dir, "ci-results") + " -alone go-01 -select " + names + "/alone -overlay " + names + "/overlay.json",
			// No coverage: go test -coverpkg would not build the changed helpers.
			"go test -json -p=2 -count=1 -vet=off -overlay=" + names + "/alone.overlay.json -overlay=",
			// A crashed run says nothing: the one after it stands for it.
			"m/a alone=TestP/sub stop=1",
		} {
			if !strings.Contains(console, want) {
				t.Errorf("%s: no %q in\n%s", name, want, console)
			}
		}
		// What the run of TestP noted has its test files changed again and the run made
		// once more, which notes nothing new: that one is reported, and no other.
		learns := "shardmerge run ./ci/shardmerge -overlay " + names + "/overlay.json -learn "
		if strings.Count(console, learns) != 1 || strings.Count(console, "/overlay.json "+aloneRun("TestP")) != 1 || strings.Count(console, aloneRun("TestP")) != 1 {
			t.Errorf("%s: want the run of TestP made again once with what it noted:\n%s", name, console)
		}
		if strings.Contains(console, "m/a alone=TestP stop=1") || strings.Contains(console, "gone on too far") {
			t.Errorf("%s: a run that ended was made again, or one that crashed is reported:\n%s", name, console)
		}
		shardVerdict(t, filepath.Join(dir, "ci-results"), "go-01", "failed")
	}
}
