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
// go and features kind, and of e2e the worker-isolation shard, a shard of whole
// files and both sorts of part of a split file.
func shardFixture(t *testing.T) string {
	t.Helper()
	plan := shardPlan{Build: "main #1", Shards: []planShard{
		{ID: "go-01", Kind: "go", Class: "light", Members: []string{"./ci/a", "./internal/b"}},
		{ID: "features-sqlite-01", Kind: "features-sqlite", Class: "light", Members: []string{"features/a.feature", "features/b.feature"}},
		{ID: "features-postgres-01", Kind: "features-postgres", Class: "docker", Members: []string{"features/c.feature"}},
		{ID: "e2e-01", Kind: "e2e", Class: "docker", Workers: 2, Members: []string{"e2e/worker-isolation.spec.ts"}},
		{ID: "e2e-02", Kind: "e2e", Class: "docker", Workers: 1, Members: []string{"e2e/wide.spec.ts", "e2e/timeline.spec.ts"}},
		{ID: "e2e-03", Kind: "e2e", Class: "docker", Workers: 1, Members: []string{"e2e/a.spec.ts"}, Tests: []string{`a "go-01" › "id": "go-02",`, `"workers": 3,`}},
		{ID: "e2e-04", Kind: "e2e", Class: "docker", Workers: 1, Members: []string{"e2e/a.spec.ts"}, Rest: true},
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

// addShards puts shards at the end of a fixture's plan.
func addShards(t *testing.T, dir string, shards ...planShard) {
	t.Helper()
	path := filepath.Join(dir, "ci", "shards.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var plan shardPlan
	if err := json.Unmarshal(data, &plan); err != nil {
		t.Fatal(err)
	}
	plan.Shards = append(plan.Shards, shards...)
	if data, err = json.MarshalIndent(plan, "", "  "); err != nil {
		t.Fatal(err)
	}
	writeShardFile(t, path, string(data), 0o644)
}

func writeShardFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// Through an os.Root: gosec's taint rule (G703) reports an os.WriteFile of
	// this path in some runs and not in others, so no //nolint of it holds.
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	if err := dir.WriteFile(filepath.Base(path), []byte(body), mode); err != nil {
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

// A part of a split Go package runs the tests it lists by their whole names, and
// the rest part all but the ones the package's other parts list, so that each
// test, one added later too, runs in one part. Neither runs TestFeatures.
func TestShardDryRunGoPart(t *testing.T) {
	dir := shardFixture(t)
	part := func(id string, tests ...string) planShard {
		return planShard{ID: id, Kind: "go", Class: "docker", Members: []string{"./ci/c"}, Tests: tests, Rest: tests == nil}
	}
	addShards(t, dir,
		part("go-02", "TestOne", "TestTwo"), part("go-03"), part("go-04", "TestThree"),
		planShard{ID: "go-05", Kind: "go", Class: "docker", Members: []string{"./ci/other"}, Tests: []string{"TestOther"}},
		planShard{ID: "go-06", Kind: "go", Class: "docker", Members: []string{"./ci/alone"}, Rest: true},
	)
	for id, want := range map[string]string{
		"go-02": "-run '^(TestOne|TestTwo)$' -skip '^TestFeatures$'",
		"go-03": "-skip '^(TestFeatures|TestOne|TestTwo|TestThree)$'",
		"go-04": "-run '^(TestThree)$' -skip '^TestFeatures$'",
	} {
		out, status := runShard(t, dir, cpuStubs(t, 8), nil, "--dry-run", id)
		want = "BOARD_CI_CPUS=4 BOARD_CI_MEMORY=3g ci/run.sh ci/shard.sh --inside " + id + "\n" +
			"go run gotest.tools/gotestsum@v1.13.0 --format testname --junitfile ci-results/junit-" + id + ".xml --packages ./ci/c" +
			" -- -p=2 -count=1 " + want + " -timeout=25m -covermode=set -cover -coverpkg=./... -args -test.gocoverdir=ci-results/covdata-" + id + "\n"
		if status != 0 || out != want {
			t.Errorf("dry run of %s: exit %d, printed\n%s\nwant\n%s", id, status, out, want)
		}
	}
	// A second opinion runs its own selection, whatever part it is of.
	writeShardFile(t, filepath.Join(dir, "sel"), "m/c\t^TestOne$\n", 0o644)
	if out, status := runShard(t, dir, cpuStubs(t, 8), nil, "--dry-run", "--only", "sel", "go-02"); status != 0 ||
		!strings.Contains(out, " -skip '^TestFeatures$' ") || strings.Contains(out, "TestTwo") {
		t.Errorf("dry run of go-02 --only: exit %d, printed\n%s", status, out)
	}
	if out, status := runShard(t, dir, cpuStubs(t, 8), nil, "--dry-run", "go-06"); status != 2 || out != "" {
		t.Errorf("a rest part with no other part: exit %d, printed %q; want 2", status, out)
	}
}

// The two patterns, as `go test` reads them, run each test of a package once.
func TestGoPartPatternsRunEachTestOnce(t *testing.T) {
	dir := shardFixture(t)
	addShards(t, dir,
		planShard{ID: "go-02", Kind: "go", Class: "light", Members: []string{"./p"}, Tests: []string{"TestA", "TestC"}},
		planShard{ID: "go-03", Kind: "go", Class: "light", Members: []string{"./p"}, Rest: true},
	)
	writeShardFile(t, filepath.Join(dir, "go.mod"), "module m\n\ngo 1.26\n", 0o644)
	writeShardFile(t, filepath.Join(dir, "p", "p_test.go"), `package p

import "testing"

func TestA(t *testing.T)        { t.Run("TestB", func(*testing.T) {}) }
func TestAdded(*testing.T)      {}
func TestB(t *testing.T)        { t.Run("TestA", func(*testing.T) {}) }
func TestC(*testing.T)          {}
func TestFeatures(*testing.T)   {}
func TestFeaturesOne(*testing.T) {}
`, 0o644)
	flags := regexp.MustCompile(`-count=1 ((?:-run '[^']*' )?-skip '[^']*') `)
	ran := map[string][]string{}
	for _, id := range []string{"go-02", "go-03"} {
		out, _ := runShard(t, dir, "", nil, "--dry-run", id)
		m := flags.FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("%s: no -skip in %s", id, out)
		}
		cmd := exec.Command("sh", "-c", "go test -v "+m[1]+" ./p")
		cmd.Dir = dir
		got, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", id, err, got)
		}
		for _, line := range regexp.MustCompile(`(?m)^--- PASS: (\S+)`).FindAllStringSubmatch(string(got), -1) {
			ran[id] = append(ran[id], line[1])
		}
	}
	if want := []string{"TestA", "TestC"}; !slices.Equal(ran["go-02"], want) {
		t.Errorf("the part that lists tests ran %v, want %v", ran["go-02"], want)
	}
	if want := []string{"TestAdded", "TestB", "TestFeaturesOne"}; !slices.Equal(ran["go-03"], want) {
		t.Errorf("the rest part ran %v, want %v", ran["go-03"], want)
	}
}

// The e2e shards run their files, or their part of one, with --no-deps and the
// plan's worker count, which no architecture changes: 1 on arm64, 2 for the
// worker-isolation shard. No command sets a retry count.
func TestShardDryRunE2E(t *testing.T) {
	dir := shardFixture(t)
	playwright := func(id, workers, files, part string) string {
		return "env -C e2e E2E_WORKERS=" + workers + " E2E_OUT=../ci-results/playwright-" + id +
			" E2E_PARTIAL_JUNIT=../ci-results/junit-" + id + "-partial.xml GOCOVERDIR=../ci-results/covdata-" + id +
			" E2E_COVERMODE=set" + part + " npx playwright test --no-deps " + files
	}
	part := func(id string) string {
		list := "ci-results/playwright-" + id + "/part.json"
		return "go run ./ci/shardplan -select " + id + " -list " + list + "\n" +
			playwright(id, "1", `'/a\.spec\.ts$'`, " E2E_PART=../"+list)
	}
	for _, arch := range []string{"aarch64", "x86_64"} {
		stubs := cpuStubs(t, 8)
		writeShardFile(t, filepath.Join(stubs, "uname"), "#!/bin/sh\necho "+arch+"\n", 0o755)
		for _, tc := range []struct{ id, want string }{
			{"e2e-01", playwright("e2e-01", "2", `'/worker-isolation\.spec\.ts$'`, "")},
			{"e2e-02", playwright("e2e-02", "1", `'/wide\.spec\.ts$' '/timeline\.spec\.ts$'`, "")},
			{"e2e-03", part("e2e-03")},
			{"e2e-04", part("e2e-04")},
		} {
			out, status := runShard(t, dir, stubs, nil, "--dry-run", tc.id)
			want := "BOARD_CI_CPUS=4 BOARD_CI_MEMORY=3g ci/run.sh ci/shard.sh --inside " + tc.id + "\n" + tc.want + "\n"
			if status != 0 || out != want {
				t.Errorf("dry run of %s on %s: exit %d, printed\n%s\nwant\n%s", tc.id, arch, status, out, want)
			}
		}
	}
}

// The e2e coverage counters take the mode of the build's other counters, which
// `go tool covdata` needs to merge them: atomic under -race.
func TestShardDryRunE2ECoverModeFollowsRace(t *testing.T) {
	dir := shardFixture(t)
	for _, id := range []string{"e2e-01", "e2e-02", "e2e-03", "e2e-04"} {
		out, status := runShard(t, dir, cpuStubs(t, 8), []string{"BOARD_CI_GO_EXTRA_FLAGS=-race"}, "--dry-run", id)
		if status != 0 || !strings.Contains(out, " E2E_COVERMODE=atomic ") {
			t.Errorf("dry run of %s with -race: exit %d, want E2E_COVERMODE=atomic in\n%s", id, status, out)
		}
	}
}

func TestShardDryRunVitest(t *testing.T) {
	out, status := runShard(t, shardFixture(t), cpuStubs(t, 8), nil, "--dry-run", "vitest")
	want := "BOARD_CI_CPUS=4 BOARD_CI_MEMORY=2500m ci/run.sh ci/shard.sh --inside vitest\n" +
		"env -C web WEB_JUNIT_FILE=../ci-results/junit-vitest.xml WEB_COVERAGE_DIR=../ci-results/web-coverage npm run test\n"
	if status != 0 || out != want {
		t.Errorf("dry run of vitest: exit %d, printed\n%s\nwant\n%s", status, out, want)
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
		{"vitest", 6 * gib, 256, 2 * gib},
		{"e2e-02", 8 * gib, gib, 2 * gib},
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
		{"vitest-01"}, {"e2e-05"},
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
		shardVerdict(t, out, id, "green")
		if _, status := runShard(t, dir, stubs, []string{"STUB_STATUS=1"}, "--inside", id); status != 1 {
			t.Errorf("%s: exit %d when the tests fail, want 1", id, status)
		}
		shardVerdict(t, out, id, "failed")
		if _, status := runShard(t, dir, stubs, []string{"STUB_NO_COVER=1"}, "--inside", id); status != 1 {
			t.Errorf("%s: exit %d when the run wrote no coverage data, want 1", id, status)
		}
	}
}

// A light shard's tests find no browser, whatever starts one; a docker shard's
// find the image's.
func TestShardLightHasNoBrowser(t *testing.T) {
	stubs := cpuStubs(t, 8)
	for _, name := range []string{"go", "npm", "npx"} {
		writeShardFile(t, filepath.Join(stubs, name), "#!/bin/sh\necho \"browsers=$PLAYWRIGHT_BROWSERS_PATH\"\n", 0o755)
	}
	const image, none = "/ms-playwright", "/no-browser-in-a-light-shard"
	for id, want := range map[string]string{
		"go-01": none, "features-sqlite-01": none, "vitest": none,
		"features-postgres-01": image, "e2e-02": image,
	} {
		dir := shardFixture(t)
		for _, sub := range []string{"e2e", "web"} {
			if err := os.Mkdir(filepath.Join(dir, sub), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		console, _ := runShard(t, dir, stubs, []string{"PLAYWRIGHT_BROWSERS_PATH=" + image}, "--inside", id)
		if !strings.Contains(console, "browsers="+want+"\n") {
			t.Errorf("%s: the tests want browsers=%s:\n%s", id, want, console)
		}
	}
}

// shardStubNpx stands in for Playwright: it writes the JUnit and Allure files
// under E2E_OUT and a partial JUnit file, and prints its arguments.
const shardStubNpx = `#!/bin/sh
echo "npx $* in $(basename "$PWD") with $E2E_WORKERS workers"
echo x > "$E2E_PARTIAL_JUNIT"
[ -n "${STUB_NO_COVER:-}" ] || echo c > "$GOCOVERDIR/covcounters.1"
[ -n "${STUB_CUT:-}" ] && exit 124
mkdir -p "$E2E_OUT/allure-results"
echo x > "$E2E_OUT/allure-results/a-result.json"
echo x > "$E2E_OUT/junit.xml"
exit "${STUB_STATUS:-0}"
`

// shardStubNpm stands in for npm: "run test" writes what Vitest writes.
const shardStubNpm = `#!/bin/sh
echo "npm $* in $(basename "$PWD")"
if [ "$1 $2" = "run test" ]; then
    echo x > "$WEB_JUNIT_FILE"
    mkdir -p "$WEB_COVERAGE_DIR"
    [ -n "${STUB_NO_COVER:-}" ] || echo x > "$WEB_COVERAGE_DIR/coverage-summary.json"
    exit "${STUB_STATUS:-0}"
fi
`

// shardStubPlanner stands in for go run ./ci/shardplan -select.
const shardStubPlanner = `#!/bin/sh
for a; do list=$a; done
[ -n "${STUB_NO_PART:-}" ] || echo title > "$list"
`

func TestShardRunE2EAndVitest(t *testing.T) {
	stubs := cpuStubs(t, 8)
	for name, body := range map[string]string{"npm": shardStubNpm, "npx": shardStubNpx, "go": shardStubPlanner} {
		writeShardFile(t, filepath.Join(stubs, name), body, 0o755)
	}
	for _, id := range []string{"e2e-02", "e2e-03", "e2e-04", "vitest"} {
		dir := shardFixture(t)
		for _, sub := range []string{"e2e", "web"} {
			if err := os.Mkdir(filepath.Join(dir, sub), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		out := filepath.Join(dir, "ci-results")
		if id != "vitest" {
			writeShardFile(t, filepath.Join(out, "covdata-"+id, "covcounters.old"), "old", 0o644)
		}
		console, status := runShard(t, dir, stubs, nil, "--inside", id)
		if status != 0 || !strings.Contains(console, "shard "+id+" is green") {
			t.Fatalf("%s: exit %d for a green run:\n%s", id, status, console)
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
		want := []string{"junit-vitest.xml", "web-coverage", "vitest.log"}
		if id != "vitest" {
			want = []string{"junit-" + id + ".xml", "covdata-" + id, "allure-results-" + id, "playwright-" + id, id + ".log"}
			if _, err := os.Stat(filepath.Join(out, "covdata-"+id, "covcounters.old")); err == nil {
				t.Errorf("%s: an earlier run's coverage data was kept", id)
			}
			if slices.Contains(written, "junit-"+id+"-partial.xml") {
				t.Errorf("%s kept the partial JUnit file of a run that ended", id)
			}
		}
		for _, name := range want {
			if !slices.Contains(written, name) {
				t.Errorf("%s wrote no %s: %v", id, name, written)
			}
		}
		shardVerdict(t, out, id, "green")
		if _, status := runShard(t, dir, stubs, []string{"STUB_STATUS=1"}, "--inside", id); status != 1 {
			t.Errorf("%s: exit %d when the tests fail, want 1", id, status)
		}
		shardVerdict(t, out, id, "failed")
		if id == "vitest" {
			if _, status := runShard(t, dir, stubs, []string{"STUB_NO_COVER=1"}, "--inside", id); status != 1 {
				t.Errorf("vitest: exit %d when the run wrote no coverage, want 1", status)
			}
			continue
		}
		if console, status := runShard(t, dir, stubs, []string{"STUB_NO_COVER=1"}, "--inside", id); status != 1 ||
			!strings.Contains(console, "wrote no coverage data") {
			t.Errorf("%s: exit %d when the run wrote no coverage data, want 1:\n%s", id, status, console)
		}
		// A part never runs as the whole file for want of its titles.
		if part := id != "e2e-02"; part {
			console, status := runShard(t, dir, stubs, []string{"STUB_NO_PART=1"}, "--inside", id)
			if status != 1 || !strings.Contains(console, "wrote no titles") || strings.Contains(console, "npx") {
				t.Errorf("%s: exit %d when the planner wrote no titles, want 1 and no run:\n%s", id, status, console)
			}
		}
		// A run cut before Playwright wrote its file keeps the partial one, and
		// no earlier run's complete one.
		if _, status := runShard(t, dir, stubs, []string{"STUB_CUT=1"}, "--inside", id); status != 1 {
			t.Errorf("%s: exit %d for a cut run, want 1", id, status)
		}
		if _, err := os.Stat(filepath.Join(out, "junit-"+id+"-partial.xml")); err != nil {
			t.Errorf("%s: a cut run has no partial JUnit file: %v", id, err)
		}
		if _, err := os.Stat(filepath.Join(out, "junit-"+id+".xml")); err == nil {
			t.Errorf("%s: a cut run kept an earlier run's JUnit file", id)
		}
	}
}

// shardVerdict checks the word ci/shard-merge.sh counts a shard by.
func shardVerdict(t *testing.T, out, id, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(out, "status-"+id+".txt"))
	if err != nil || string(got) != want+"\n" {
		t.Errorf("%s: status file %q (%v), want %s", id, got, err, want)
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

// Over the committed plan: no two shards, the Vitest lane among them, share a
// result file name; the script reads each go and features shard's members as
// the plan lists them; and each e2e shard's file arguments select exactly its
// spec files among the checkout's, with the plan's part and worker count.
func TestShardCommittedPlan(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	specs, err := filepath.Glob(filepath.Join(root, "e2e", "*.spec.ts"))
	if err != nil || len(specs) == 0 {
		t.Fatalf("spec files: %v (%v)", specs, err)
	}
	fileArg := regexp.MustCompile(`'(/[^' ]*)'`)
	owner := map[string]string{}
	for _, s := range append(committedPlan(t).Shards, planShard{ID: "vitest", Kind: "vitest"}) {
		for _, name := range shardResults(t, root, s.ID) {
			if other, taken := owner[name]; taken {
				t.Errorf("shards %s and %s both write %s", other, s.ID, name)
			}
			owner[name] = s.ID
		}
		if s.Kind == "vitest" {
			continue
		}
		out, status := runShard(t, root, "", nil, "--dry-run", s.ID)
		if s.Kind == "e2e" {
			var selected, members []string
			for _, m := range fileArg.FindAllStringSubmatch(out, -1) {
				// As Playwright reads a file argument: on the path, ignoring case.
				re := regexp.MustCompile("(?i)" + m[1])
				for _, spec := range specs {
					if re.MatchString(filepath.ToSlash(spec)) {
						selected = append(selected, "e2e/"+filepath.Base(spec))
					}
				}
			}
			members = slices.Clone(s.Members)
			slices.Sort(members)
			slices.Sort(selected)
			if status != 0 || !slices.Equal(selected, members) {
				t.Errorf("dry run of %s: exit %d, selects %v, want %v:\n%s", s.ID, status, selected, members, out)
			}
			isolation := slices.Contains(s.Members, "e2e/worker-isolation.spec.ts")
			if workers := map[bool]string{false: "1", true: "2"}[isolation]; !strings.Contains(out, " E2E_WORKERS="+workers+" ") {
				t.Errorf("dry run of %s: want %s workers in\n%s", s.ID, workers, out)
			}
			if part := len(s.Tests) > 0 || s.Rest; part != strings.Contains(out, "-select "+s.ID+" ") ||
				part != strings.Contains(out, " E2E_PART=../ci-results/playwright-"+s.ID+"/part.json ") {
				t.Errorf("dry run of %s: want the plan's part (tests %d, rest %v) in\n%s", s.ID, len(s.Tests), s.Rest, out)
			}
			continue
		}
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
