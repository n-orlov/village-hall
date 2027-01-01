package repocheck

// R9: a pool node runs shards of two builds at once. These tests run the real
// ci/shard.sh, ci/run.sh, ci/two-builds-check.sh and ci/cleanup-containers.sh in
// scratch checkouts against a stub docker whose containers are files, so a
// removal by the wrong selection takes another build's file as it would take its
// container.

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// idOf is what ci/attempt-id.sh prints for one try of one unit.
func idOf(t *testing.T, job, build, unit, try string) string {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	out, err := shIn(root, []string{"PATH=" + os.Getenv("PATH")}, "ci/attempt-id.sh", job, build, unit, try)
	if err != nil {
		t.Fatalf("ci/attempt-id.sh: %v\n%s", err, out)
	}
	return strings.TrimSpace(out)
}

// recordingDockerStub writes each `docker run` to $NODE/runs, one argument to a
// line, and runs the command of the container in the directory mounted at /w.
const recordingDockerStub = `#!/bin/sh
[ "$1" = run ] || exit 0
n=$(ls "$NODE/runs" | wc -l)
printf '%s\n' "$@" > "$NODE/runs/$n"
src=
while [ $# -gt 0 ]; do
	case $1 in
	type=bind,src=*,dst=/w) src=${1#type=bind,src=}; src=${src%,dst=/w} ;;
	board-ci:*) shift; break ;;
	esac
	shift
done
cd "$src" && exec "$@"
`

// shardOfABuild runs one shard in a checkout of its own as the try of a unit
// whose containers are labelled id, and gives the arguments of each container it
// started.
func shardOfABuild(t *testing.T, runSh, shard, id string) (string, [][]string) {
	t.Helper()
	dir := shardFixture(t)
	writeShardFile(t, filepath.Join(dir, "ci", "run.sh"), runSh, 0o755)
	for _, name := range []string{"deps-env.sh", "image-name.sh"} {
		writeShardFile(t, filepath.Join(dir, "ci", name), readRepoFile(t, "ci", name), 0o755)
	}
	stubs := cpuStubs(t, 8)
	writeShardFile(t, filepath.Join(stubs, "go"), shardStubGo, 0o755)
	writeShardFile(t, filepath.Join(stubs, "docker"), recordingDockerStub, 0o755)
	node := t.TempDir()
	writeFiles(t, node, map[string]string{"runs/.keep": ""})
	out, status := runShard(t, dir, stubs, []string{
		"NODE=" + node, "RALPHD_RUN_ID=" + id, "BOARD_CI_CACHE_VOLUME=board-go-cache-jenkins",
		"BOARD_CI_OUT=ci-results", noSocket,
	}, shard)
	if status != 0 {
		t.Fatalf("shard %s of %s ended %d:\n%s", shard, id, status, out)
	}
	entries, err := os.ReadDir(filepath.Join(node, "runs"))
	if err != nil {
		t.Fatal(err)
	}
	var runs [][]string
	for _, e := range entries {
		if e.Name() == ".keep" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(node, "runs", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		runs = append(runs, strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n"))
	}
	return dir, runs
}

// fixedByARun are the options of `docker run` that would give two builds one
// name, one network or one port.
var fixedByARun = regexp.MustCompile(`^(--name|--network|--net|--publish|--publish-all|-p|-P|--ip|-v|--volume)(=.*)?$`)

// containerProblems holds the containers one shard started to what two builds on
// a node need.
func containerProblems(dir, id string, runs [][]string) []string {
	var problems []string
	if len(runs) == 0 {
		return []string{"the shard started no container"}
	}
	for _, argv := range runs {
		image := slices.IndexFunc(argv, func(a string) bool { return strings.HasPrefix(a, "board-ci:") })
		options := argv[:image]
		var labels, mounts []string
		for i, a := range options {
			switch {
			case fixedByARun.MatchString(a):
				problems = append(problems, "the container is started with "+a)
			case a == "--label":
				labels = append(labels, options[i+1])
			case a == "--mount":
				mounts = append(mounts, options[i+1])
			}
		}
		if want := []string{"ralphd.run=" + id, "ralphd.role=sibling"}; !slices.Equal(labels, want) {
			problems = append(problems, "the container's labels are "+strings.Join(labels, " ")+", want "+strings.Join(want, " "))
		}
		if want := []string{"type=bind,src=" + dir + ",dst=/w", "type=volume,src=board-go-cache-jenkins,dst=/go-cache"}; !slices.Equal(mounts, want) {
			problems = append(problems, "the container mounts "+strings.Join(mounts, " ")+", want "+strings.Join(want, " "))
		}
		// Testcontainers started by the tests take their label from this.
		if !slices.Contains(argv[image:], "BOARD_CI_RUN_ID="+id) {
			problems = append(problems, "the tests are not told the attempt id "+id)
		}
	}
	return problems
}

func TestShardsOfTwoBuildsKeepTheirContainersAndResultsApart(t *testing.T) {
	runSh := readRepoFile(t, "ci", "run.sh")
	for _, shard := range []string{"go-01", "features-postgres-01"} {
		ids := []string{
			idOf(t, "hall/ci/main", "7", shard, "2"),
			idOf(t, "hall/ci/main", "8", shard, "2"),
		}
		if want := "jenkins-hall-ci-main-7-" + shard + "-2"; ids[0] != want {
			t.Errorf("the id of job, build, unit and try is %s, want %s", ids[0], want)
		}
		for _, id := range ids {
			dir, runs := shardOfABuild(t, runSh, shard, id)
			for _, problem := range containerProblems(dir, id, runs) {
				t.Errorf("%s: %s", id, problem)
			}
			entries, err := os.ReadDir(filepath.Join(dir, "ci-results"))
			if err != nil || len(entries) == 0 {
				t.Fatalf("%s: no result in the build's checkout: %v", id, err)
			}
			for _, e := range entries {
				if !strings.Contains(e.Name(), shard) {
					t.Errorf("%s: the result %s does not carry the shard id", id, e.Name())
				}
			}
		}
	}

	id := idOf(t, "hall/ci/main", "7", "go-01", "1")
	labels := `${RALPHD_RUN_ID:+--label ralphd.run=$RALPHD_RUN_ID}`
	for name, doctored := range map[string]string{
		"a fixed container name": replaceOnce(t, runSh, labels, "--name board-ci "+labels),
		"the host's network":     replaceOnce(t, runSh, labels, "--network=host "+labels),
		"a fixed published port": replaceOnce(t, runSh, labels, "--publish 8080:8080 "+labels),
		"a second volume":        replaceOnce(t, runSh, labels, "--mount type=volume,src=gomod,dst=/gomod "+labels),
		"one label for all":      replaceOnce(t, runSh, labels, "--label ralphd.run=ci"),
		"tests not told the id":  replaceOnce(t, runSh, `extra_env="$extra_env BOARD_CI_RUN_ID=$RALPHD_RUN_ID"`, "true"),
	} {
		dir, runs := shardOfABuild(t, doctored, "go-01", id)
		if len(containerProblems(dir, id, runs)) == 0 {
			t.Errorf("%s was not caught", name)
		}
	}
}

var (
	fixedByAContainer = regexp.MustCompile(`\b(Name|Networks|PortBindings):|ExposedPorts:[^\n]*[0-9]:[0-9]`)
	startsContainers  = regexp.MustCompile(`testcontainers\.ContainerRequest\{`)
)

// requests are the ContainerRequest literals of a source file, braces matched.
func requests(source string) []string {
	var blocks []string
	for _, at := range startsContainers.FindAllStringIndex(source, -1) {
		depth := 0
		for i := at[1] - 1; i < len(source); i++ {
			if source[i] == '{' {
				depth++
			}
			if source[i] != '}' {
				continue
			}
			if depth--; depth == 0 {
				blocks = append(blocks, source[at[0]:i+1])
				break
			}
		}
	}
	return blocks
}

// The Testcontainers containers of the tests carry the attempt id, and name no
// container, network or host port.
func TestTheTestsContainersCarryTheAttemptIDAndFixNothing(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	repo, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = repo.Close() }()
	found := 0
	err = fs.WalkDir(repo.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "node_modules" || (path != "." && strings.HasPrefix(d.Name(), ".")) {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") || path == "ci/repocheck/twobuilds_test.go" {
			return nil
		}
		raw, err := fs.ReadFile(repo.FS(), path)
		if err != nil {
			return err
		}
		blocks := requests(string(raw))
		if len(blocks) == 0 {
			return nil
		}
		found++
		if !strings.Contains(string(raw), `os.Getenv("BOARD_CI_RUN_ID")`) {
			t.Errorf("%s starts a container without the attempt id", path)
		}
		for _, block := range blocks {
			if fixed := fixedByAContainer.FindString(block); fixed != "" {
				t.Errorf("%s starts a container with %s", path, fixed)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Error("no test starts a container: the scan reads the wrong files")
	}
	named := requests(`testcontainers.ContainerRequest{Image: "x", WaitingFor: wait{}, Name: "pg"}`)
	if len(named) != 1 || fixedByAContainer.FindString(named[0]) == "" {
		t.Error("a fixed container name was not caught")
	}
}

// sharedNodeStub is one node's daemon. A container is a file of
// $NODE/containers holding its labels; `rm -f` removes the file, and the client
// of a removed container ends 137. The shard STUB_FIRST runs until both builds
// hold their second container, the other until $NODE/seen says that the cleanup
// ran (the stub writes it when the node is listed after a removal), so the order
// does not hang on time. STUB_DETACHED_DELAY is the seconds a detached `run`
// takes, as on a slow node. With STUB_ENDS_BESIDE a removal returns only when
// every shard's own container has ended, as one that is done just then.
const sharedNodeStub = `#!/bin/sh
case $1 in
run)
	shift
	labels= src= detached= shard=
	while [ $# -gt 0 ]; do
		case $1 in
		-d) detached=yes ;;
		--label) labels="$labels $2"; shift ;;
		type=bind,src=*,dst=/w) src=${1#type=bind,src=}; src=${src%,dst=/w} ;;
		esac
		shard=$1
		shift
	done
	file=$(mktemp "$NODE/containers/cXXXXXX")
	printf '%s\n' $labels > "$file"
	if [ -n "$detached" ]; then
		sleep "${STUB_DETACHED_DELAY:-0}"
		: > "$NODE/detached/${file##*/}"
		echo "${file##*/}"
		exit 0
	fi
	echo "$shard $src $(printf '%s,' $labels) $([ -f "$src/internal/webui/dist/.ci-stashed-build" ] && echo web)" >> "$NODE/shards"
	waited=0
	while [ "$waited" -lt "${STUB_WAITS:-200}" ]; do
		[ -f "$file" ] || exit 137
		if [ "$shard" = "$STUB_FIRST" ]; then
			[ "$(ls "$NODE/detached" | wc -l)" -lt 2 ] || break
		else
			[ ! -f "$NODE/seen" ] || break
		fi
		waited=$((waited + 1))
		sleep 0.1
	done
	rm -f "$file"
	mkdir -p "$src/ci-results"
	if [ "$shard" = "${STUB_RED:-}" ]; then
		echo failed > "$src/ci-results/status-$shard.txt"
		exit 1
	fi
	echo green > "$src/ci-results/status-$shard.txt"
	;;
ps)
	for last; do :; done
	want=${last#label=}
	for file in "$NODE"/containers/*; do
		[ -f "$file" ] && grep -qxF "$want" "$file" && echo "${file##*/}"
	done
	if [ "$2" = -q ] && [ -f "$NODE/removed" ]; then
		: > "$NODE/seen"
	fi
	;;
rm)
	shift 2
	for id; do
		rm -f "$NODE/containers/$id"
		echo "$id" >> "$NODE/removed"
	done
	if [ -n "${STUB_ENDS_BESIDE:-}" ]; then
		: > "$NODE/seen"
		waited=0
		while [ "$waited" -lt 200 ]; do
			own=
			for file in "$NODE"/containers/c*; do
				[ ! -f "$file" ] || [ -f "$NODE/detached/${file##*/}" ] || own=yes
			done
			[ -n "$own" ] || break
			waited=$((waited + 1))
			sleep 0.1
		done
	fi
	;;
esac
exit 0
`

// twoBuilds runs ci/two-builds-check.sh over the committed plan, with the given
// files replaced, on a stub node that already holds a container of a third job.
func twoBuilds(t *testing.T, replaced map[string]string, env ...string) (node, dir, console string, err error) {
	t.Helper()
	files := map[string]string{"internal/webui/dist/.gitkeep": ""}
	for _, name := range []string{
		"two-builds-check.sh", "cleanup-containers.sh", "shard.sh", "run.sh", "image-name.sh", "deps-env.sh",
		"attempt-id.sh", "shards.json",
	} {
		files["ci/"+name] = readRepoFile(t, "ci", name)
	}
	for name, body := range replaced {
		files[name] = body
	}
	dir, node = t.TempDir(), t.TempDir()
	writeFiles(t, dir, files)
	for name := range files {
		if strings.HasSuffix(name, ".sh") {
			if err := os.Chmod(filepath.Join(dir, name), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeFiles(t, node, map[string]string{
		"containers/third": "ralphd.run=jenkins-third-1-lint-1\nralphd.role=sibling\n",
		"detached/.keep":   "", "bin/.keep": "",
	})
	writeShardFile(t, filepath.Join(node, "bin", "docker"), sharedNodeStub, 0o755)
	path := "PATH=" + filepath.Join(node, "bin") + string(os.PathListSeparator) + os.Getenv("PATH")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-q", "-m", "fixture"}} {
		git := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		git.Dir = dir
		git.Env = []string{path, "HOME=" + node}
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	// The pipeline's web build, which git does not track.
	writeFiles(t, dir, map[string]string{"internal/webui/dist/.ci-stashed-build": ""})
	console, err = shIn(dir, append([]string{
		path, "HOME=" + node, "NODE=" + node, noSocket, "STUB_FIRST=features-sqlite-03",
		"JOB_NAME=", "BUILD_NUMBER=",
	}, env...), "ci/two-builds-check.sh")
	return node, dir, console, err
}

func nodeContainers(t *testing.T, node string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(node, "containers"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestTheTwoBuildsCheckPassesWhenEachCleanupKeepsToItsBuild(t *testing.T) {
	// Either build may be the first to end.
	for _, first := range []string{"features-sqlite-03", "features-postgres-01"} {
		node, dir, console, err := twoBuilds(t, nil, "STUB_FIRST="+first)
		if err != nil || !strings.Contains(console, "ci/two-builds-check.sh: passed") {
			t.Fatalf("%s first: %v\n%s", first, err, console)
		}
		raw, err := os.ReadFile(filepath.Join(node, "shards"))
		if err != nil {
			t.Fatal(err)
		}
		var shards, checkouts, labels []string
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			field := strings.Fields(line)
			if len(field) != 4 || field[3] != "web" {
				t.Fatalf("a shard ran without the web build: %q", line)
			}
			shards, checkouts, labels = append(shards, field[0]), append(checkouts, field[1]), append(labels, field[2])
		}
		slices.Sort(shards)
		slices.Sort(checkouts)
		slices.Sort(labels)
		if want := []string{"features-postgres-01", "features-sqlite-03"}; !slices.Equal(shards, want) {
			t.Errorf("the check ran the shards %v, want %v", shards, want)
		}
		if want := []string{filepath.Join(dir, ".two-builds", "a"), filepath.Join(dir, ".two-builds", "b")}; !slices.Equal(checkouts, want) {
			t.Errorf("the shards ran in %v, want %v", checkouts, want)
		}
		if len(labels) != 2 || !strings.Contains(labels[0], "-0-1-features-sqlite-03-") || !strings.Contains(labels[1], "-0-2-features-postgres-01-") {
			t.Errorf("the shards ran under %v, want two build ids", labels)
		}
		if got := nodeContainers(t, node); !slices.Equal(got, []string{"third"}) {
			t.Errorf("after the check the node holds %v, want the third job's container alone", got)
		}
		if _, err := os.Stat(filepath.Join(dir, ".two-builds")); !os.IsNotExist(err) {
			t.Errorf("the check left its checkouts: %v", err)
		}
	}
}

// The other build's shard may end by itself while the cleanup runs: its container
// is gone then, and no cleanup removed it.
func TestAShardThatEndsDuringTheCleanupIsNoRemoval(t *testing.T) {
	_, _, console, err := twoBuilds(t, nil, "STUB_ENDS_BESIDE=yes")
	if err != nil || !strings.Contains(console, "ci/two-builds-check.sh: passed") {
		t.Errorf("%v, want a pass:\n%s", err, console)
	}
}

// twoBuildsFailure is a change to the files or the node of ci/two-builds-check.sh
// and what the check must then say.
type twoBuildsFailure struct {
	replaced map[string]string
	env      []string
	says     string
}

// cleanupThatRemovesNothing runs and removes no container. It says that it ran,
// so the other build's stub shard ends on that event and not after a time that a
// slow node outlasts.
func cleanupThatRemovesNothing(t *testing.T) twoBuildsFailure {
	t.Helper()
	return twoBuildsFailure{
		replaced: map[string]string{"ci/cleanup-containers.sh": replaceOnce(t,
			readRepoFile(t, "ci", "cleanup-containers.sh"), "docker rm -f $ids", `: > "$NODE/seen"`)},
		says: "left its containers",
	}
}

// On a slow node the containers beside the shards take long to start. The other
// build's shard still runs when the cleanup does.
func TestACleanupThatRemovesNothingIsCaughtOnASlowNode(t *testing.T) {
	c := cleanupThatRemovesNothing(t)
	_, _, console, err := twoBuilds(t, c.replaced, append(c.env, "STUB_DETACHED_DELAY=2")...)
	if err == nil || !strings.Contains(console, c.says) {
		t.Errorf("%v, want a failure that says %q:\n%s", err, c.says, console)
	}
}

func TestTheTwoBuildsCheckFailsWhenItShould(t *testing.T) {
	cleanup := readRepoFile(t, "ci", "cleanup-containers.sh")
	exact := `--filter "label=ralphd.run=$1"`
	for name, c := range map[string]twoBuildsFailure{
		"a cleanup that selects by role alone": {
			replaced: map[string]string{"ci/cleanup-containers.sh": replaceOnce(t, cleanup, exact, "--filter label=ralphd.role=sibling")},
			says:     "removed container",
		},
		"a cleanup that removes nothing": cleanupThatRemovesNothing(t),
		"a red shard":                    {env: []string{"STUB_RED=features-postgres-01"}, says: "not green: features-postgres-01"},
		"a red first shard":              {env: []string{"STUB_RED=features-sqlite-03"}, says: "not green: features-sqlite-03"},
		"a shard that never starts": {
			env:  []string{"STUB_WAITS=20", "BOARD_CI_IMAGE="},
			says: "ended before",
			replaced: map[string]string{"ci/run.sh": replaceOnce(t, readRepoFile(t, "ci", "run.sh"), "set -eu\n",
				"set -eu\ncase $PWD in */b) exit 1 ;; esac\n")},
		},
	} {
		node, _, console, err := twoBuilds(t, c.replaced, c.env...)
		if err == nil || !strings.Contains(console, c.says) {
			t.Errorf("%s: %v, want a failure that says %q:\n%s", name, err, c.says, console)
		}
		if name == "a cleanup that selects by role alone" || name == "a cleanup that removes nothing" {
			continue
		}
		if got := nodeContainers(t, node); !slices.Equal(got, []string{"third"}) {
			t.Errorf("%s: after the check the node holds %v", name, got)
		}
	}
}

// ci/cleanup-containers.sh removes by the exact attempt id and refuses none.
func TestTheCleanupRemovesTheContainersOfOneAttemptAlone(t *testing.T) {
	node := t.TempDir()
	writeFiles(t, node, map[string]string{
		"containers/mine":  "ralphd.run=jenkins-a-1-go-01-1\nralphd.role=sibling\n",
		"containers/other": "ralphd.run=jenkins-a-1-go-01-11\nralphd.role=sibling\n",
		"bin/.keep":        "",
	})
	writeShardFile(t, filepath.Join(node, "bin", "docker"), sharedNodeStub, 0o755)
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + filepath.Join(node, "bin") + string(os.PathListSeparator) + os.Getenv("PATH"), "NODE=" + node}
	for _, args := range [][]string{{}, {""}, {"a", "b"}} {
		if out, err := shIn(root, env, append([]string{"ci/cleanup-containers.sh"}, args...)...); err == nil {
			t.Errorf("%q was taken:\n%s", args, out)
		}
	}
	for range 2 {
		if out, err := shIn(root, env, "ci/cleanup-containers.sh", "jenkins-a-1-go-01-1"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got := nodeContainers(t, node); !slices.Equal(got, []string{"other"}) {
			t.Errorf("the node holds %v, want the other attempt's container", got)
		}
	}
}
