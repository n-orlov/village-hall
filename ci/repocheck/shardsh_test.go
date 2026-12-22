// shardsh_test.go runs ci/shard.sh: its dry run on a fixture plan (the commands
// and the container limits), its container half against a stub go (the result
// files and the exit status), and the names it may write for every shard of the
// committed plan (docs/ci.md "Running one shard").
package repocheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// shardFixture is a checkout holding ci/shard.sh and a plan of one shard of each
// kind the script runs, and one e2e shard.
func shardFixture(t *testing.T) string {
	t.Helper()
	plan := shardPlan{Build: "main #1", Shards: []planShard{
		{ID: "go-01", Kind: "go", Class: "light", Members: []string{"./ci/a", "./internal/b"}},
		{ID: "features-sqlite-01", Kind: "features-sqlite", Class: "light", Members: []string{"features/a.feature", "features/b.feature"}},
		{ID: "features-postgres-01", Kind: "features-postgres", Class: "docker", Members: []string{"features/c.feature"}},
		{ID: "e2e-01", Kind: "e2e", Class: "docker", Members: []string{"e2e/a.spec.ts"}, Tests: []string{`a "go-01" › "id": "go-02",`}},
	}, Pinned: []planPin{}}
	var data bytes.Buffer
	encoder := json.NewEncoder(&data) // as ci/shardplan writes it
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(plan); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeShardFile(t, filepath.Join(dir, "ci", "shards.json"), data.String(), 0o644)
	writeShardFile(t, filepath.Join(dir, "ci", "shard.sh"), readRepoFile(t, "ci", "shard.sh"), 0o755)
	return dir
}

func writeShardFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// runShard runs dir's ci/shard.sh with nothing in the environment but PATH (with
// stubs first) and env, and gives its standard output and exit status.
func runShard(t *testing.T, dir, stubs string, env []string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{filepath.Join(dir, "ci", "shard.sh")}, args...)...)
	path := os.Getenv("PATH")
	if stubs != "" {
		path = stubs + string(os.PathListSeparator) + path
	}
	cmd.Env = append([]string{"PATH=" + path, "HOME=" + t.TempDir()}, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		t.Logf("ci/shard.sh %v: %v\n%s%s", args, err, stdout.String(), stderr.String())
		return stdout.String(), exit.ExitCode()
	case err != nil:
		t.Fatalf("ci/shard.sh %v: %v", args, err)
	}
	return stdout.String(), 0
}

// cpuStubs is a PATH directory whose getconf reports a node of n CPUs.
func cpuStubs(t *testing.T, n int) string {
	t.Helper()
	dir := t.TempDir()
	writeShardFile(t, filepath.Join(dir, "getconf"), "#!/bin/sh\necho "+strconv.Itoa(n)+"\n", 0o755)
	return dir
}

func TestShardDryRun(t *testing.T) {
	dir := shardFixture(t)
	const gotestsum = "go run gotest.tools/gotestsum@v1.13.0"
	features := func(leg, id, paths, mode, race string) string {
		return "env BOARD_DB_LEG=" + leg + " BOARD_GODOG_PATHS=" + paths +
			" BOARD_GODOG_JUNIT=ci-results/junit-" + id + ".xml BOARD_GODOG_ALLURE=ci-results/allure-results-" + id +
			" BOARD_FEATURES_COVERMODE=" + mode + " GOCOVERDIR=ci-results/covdata-" + id + " " + gotestsum +
			" --format standard-verbose --junitfile ci-results/junit-" + id + "-gotestsum.xml --packages ./features/" +
			" -- -p=1 -count=1 -run '^TestFeatures$' -timeout=25m" + race
	}
	goTest := func(timeout, mode, race string) string {
		return gotestsum + " --format testname --junitfile ci-results/junit-go-01.xml --packages './ci/a ./internal/b'" +
			" -- -p=2 -count=1 -skip '^TestFeatures$' -timeout=" + timeout + " -covermode=" + mode +
			" -cover -coverpkg=./..." + race + " -args -test.gocoverdir=ci-results/covdata-go-01"
	}
	sqlite := "features/a.feature,features/b.feature"
	light := "BOARD_CI_CPUS=4 BOARD_CI_MEMORY=2500m ci/run.sh ci/shard.sh --inside "
	docker := "BOARD_CI_CPUS=4 BOARD_CI_MEMORY=3g ci/run.sh ci/shard.sh --inside "
	race := []string{"BOARD_CI_GO_EXTRA_FLAGS=-race"}
	for _, tc := range []struct {
		id            string
		env           []string
		limits, tests string
	}{
		{"go-01", nil, light, goTest("25m", "set", "")},
		{"go-01", race, light, goTest("40m", "atomic", " -race")},
		{"features-sqlite-01", nil, light, features("sqlite", "features-sqlite-01", sqlite, "set", "")},
		{"features-sqlite-01", race, light, features("sqlite", "features-sqlite-01", sqlite, "atomic", " -race")},
		{"features-postgres-01", nil, docker, features("postgres", "features-postgres-01", "features/c.feature", "set", "")},
		{"features-postgres-01", race, docker, features("postgres", "features-postgres-01", "features/c.feature", "atomic", " -race")},
	} {
		out, status := runShard(t, dir, cpuStubs(t, 8), tc.env, "--dry-run", tc.id)
		if want := tc.limits + tc.id + "\n" + tc.tests + "\n"; status != 0 || out != want {
			t.Errorf("dry run of %s %v: exit %d, printed\n%s\nwant\n%s", tc.id, tc.env, status, out, want)
		}
	}
}

// Two shards of a class fit on the smallest node the class may use: 6 GB for a
// light one, 8 GB for a docker one, which also holds each shard's Postgres
// container and the node's own processes; and on the CPUs of any node.
func TestShardLimitsFitTwoToANode(t *testing.T) {
	dir := shardFixture(t)
	limits := regexp.MustCompile(`^BOARD_CI_CPUS=(\d+) BOARD_CI_MEMORY=(\d+)([mg]) `)
	const gib = 1024 // MiB
	for _, tc := range []struct {
		id                    string
		node, beside, minimum int // MiB; beside: what each shard needs outside its container
	}{
		{"go-01", 6 * gib, 256, 2 * gib},
		{"features-sqlite-01", 6 * gib, 256, 2 * gib},
		{"features-postgres-01", 8 * gib, gib, 2 * gib},
	} {
		for _, ncpu := range []int{1, 2, 4, 6, 8, 12, 64} {
			out, status := runShard(t, dir, cpuStubs(t, ncpu), nil, "--dry-run", tc.id)
			m := limits.FindStringSubmatch(out)
			if status != 0 || m == nil {
				t.Fatalf("dry run of %s: exit %d, no limits in %q", tc.id, status, out)
			}
			cpus, _ := strconv.Atoi(m[1])
			memory, _ := strconv.Atoi(m[2])
			if m[3] == "g" {
				memory *= gib
			}
			if cpus < 1 || (ncpu > 1 && 2*cpus > ncpu) || cpus > 4 {
				t.Errorf("%s on %d CPUs: %d CPUs a shard, so two do not fit", tc.id, ncpu, cpus)
			}
			if 2*(memory+tc.beside) > tc.node || memory < tc.minimum {
				t.Errorf("%s: %d MiB a shard: want at least %d and two, with %d beside each, within %d",
					tc.id, memory, tc.minimum, tc.beside, tc.node)
			}
		}
	}
}

func TestShardUsageErrors(t *testing.T) {
	dir := shardFixture(t)
	for _, args := range [][]string{
		{"nope"}, {"--dry-run", "nope"}, {"--results", "nope"}, {"--inside", "nope"},
		{"go-02"}, // only a test title of the plan names it
		{"go-0"}, {"go-.*"}, {""}, {}, {"--dry-run"}, {"go-01", "go-01"}, {"--list"},
		{"e2e-01"}, // a kind the script does not run
	} {
		if out, status := runShard(t, dir, "", nil, args...); status != 2 || out != "" {
			t.Errorf("ci/shard.sh %q: exit %d, printed %q; want a usage error, exit 2", args, status, out)
		}
	}
	if out, status := runShard(t, dir, "", []string{"BOARD_CI_OUT=/tmp/x"}, "--dry-run", "go-01"); status != 2 {
		t.Errorf("an outdir outside the checkout: exit %d, printed %q; want 2", status, out)
	}
}

// shardStubGo stands in for go: it writes what the arguments and the environment
// ask a test run to write, and prints the variables it was handed.
const shardStubGo = `#!/bin/sh
env | grep -E '^(BOARD_|VH_|GOCOVERDIR=)' | sort
prev=
if [ "$2" = ./ci/junit2allure ]; then
    for a; do [ "$prev" != -o ] || { mkdir -p "$a"; : > "$a/x-result.json"; }; prev=$a; done
    exit 0
fi
for a; do
    [ "$prev" != --junitfile ] || echo '<testsuites/>' > "$a"
    case $a in -test.gocoverdir=*) [ -n "${STUB_NO_COVER:-}" ] || echo c > "${a#*=}/covcounters.1" ;; esac
    prev=$a
done
if [ -n "${GOCOVERDIR:-}" ] && [ -z "${STUB_NO_COVER:-}" ]; then echo c > "$GOCOVERDIR/covcounters.2"; fi
if [ -n "${BOARD_GODOG_JUNIT:-}" ]; then
    echo x > "$BOARD_GODOG_JUNIT"
    echo x > "${BOARD_GODOG_JUNIT%.xml}-serial.xml"
fi
exit "${STUB_STATUS:-0}"
`

func TestShardRunWritesItsOwnNamesAndItsStatus(t *testing.T) {
	stubs := cpuStubs(t, 8)
	writeShardFile(t, filepath.Join(stubs, "go"), shardStubGo, 0o755)
	// A caller's own selection and data directory reach no test.
	leaked := []string{"BOARD_GODOG_PATHS=leaked.feature", "BOARD_HOME=/leaked", "VH_URL=http://leaked"}
	for _, id := range []string{"go-01", "features-sqlite-01", "features-postgres-01"} {
		dir := shardFixture(t)
		out := filepath.Join(dir, "ci-results")
		writeShardFile(t, filepath.Join(out, "covdata-"+id, "covcounters.old"), "old", 0o644)
		console, status := runShard(t, dir, stubs, leaked, "--inside", id)
		if status != 0 {
			t.Fatalf("%s: exit %d for a green run", id, status)
		}
		if !strings.Contains(console, "shard "+id+" is green") {
			t.Errorf("%s: the console does not show the run:\n%s", id, console)
		}
		if strings.Contains(console, "leaked") {
			t.Errorf("%s: the caller's variables reached the tests:\n%s", id, console)
		}
		if log, err := os.ReadFile(filepath.Join(out, id+".log")); err != nil || string(log) != console {
			t.Errorf("%s: %s.log is not what the console showed (%v):\n%s", id, id, err, log)
		}
		if _, err := os.Stat(filepath.Join(out, "covdata-"+id, "covcounters.old")); err == nil {
			t.Errorf("%s: an earlier run's coverage data was kept", id)
		}
		names := shardResults(t, dir, id)
		entries, err := os.ReadDir(out)
		if err != nil {
			t.Fatal(err)
		}
		var written []string
		for _, e := range entries {
			written = append(written, e.Name())
			if !slices.Contains(names, e.Name()) {
				t.Errorf("%s wrote %s, which --results %s does not name: %v", id, e.Name(), id, names)
			}
		}
		for _, want := range []string{"junit-" + id + ".xml", "covdata-" + id, "allure-results-" + id, id + ".log"} {
			if !slices.Contains(written, want) {
				t.Errorf("%s wrote no %s: %v", id, want, written)
			}
		}
		if _, status := runShard(t, dir, stubs, []string{"STUB_STATUS=1"}, "--inside", id); status != 1 {
			t.Errorf("%s: exit %d when the tests fail, want 1", id, status)
		}
		if _, status := runShard(t, dir, stubs, []string{"STUB_NO_COVER=1"}, "--inside", id); status != 1 {
			t.Errorf("%s: exit %d when the run wrote no coverage data, want 1", id, status)
		}
	}
}

func shardResults(t *testing.T, dir, id string) []string {
	t.Helper()
	out, status := runShard(t, dir, "", nil, "--results", id)
	names := strings.Fields(out)
	if status != 0 || len(names) == 0 {
		t.Fatalf("--results %s: exit %d, printed %q", id, status, out)
	}
	return names
}

// Over the committed plan: no two shards share a result file name, and the
// script reads each go and features shard's members as the plan lists them.
func TestShardCommittedPlan(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	owner := map[string]string{}
	for _, s := range committedPlan(t).Shards {
		for _, name := range shardResults(t, root, s.ID) {
			if other, taken := owner[name]; taken {
				t.Errorf("shards %s and %s both write %s", other, s.ID, name)
			}
			owner[name] = s.ID
		}
		if s.Kind == "e2e" {
			continue
		}
		out, status := runShard(t, root, "", nil, "--dry-run", s.ID)
		members := "--packages '" + strings.Join(s.Members, " ") + "'"
		if len(s.Members) == 1 {
			members = "--packages " + s.Members[0]
		}
		if s.Kind != "go" {
			members = "BOARD_GODOG_PATHS=" + strings.Join(s.Members, ",") + " "
		}
		if status != 0 || !strings.Contains(out, members) {
			t.Errorf("dry run of %s: exit %d, want %q in\n%s", s.ID, status, members, out)
		}
	}
}

// The script pins the gotestsum version ci/suite.sh pins.
func TestShardPinsTheSuiteGotestsum(t *testing.T) {
	re := regexp.MustCompile(`GOTESTSUM_VERSION:-(v[0-9.]+)\}`)
	suite := re.FindStringSubmatch(readRepoFile(t, "ci", "suite.sh"))
	shard := re.FindStringSubmatch(readRepoFile(t, "ci", "shard.sh"))
	if suite == nil || shard == nil || suite[1] != shard[1] {
		t.Errorf("gotestsum: ci/suite.sh pins %v, ci/shard.sh %v", suite, shard)
	}
}
