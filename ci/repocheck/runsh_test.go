// runsh_test.go runs ci/run.sh against a stub `docker` placed first on PATH and
// checks the argv of the `docker run` it would have issued: the sibling runs as
// the caller's uid:gid, binds the HOST workspace path, mounts the named cache
// volumes, and forwards the caller's BOARD_* variables and nothing else.
package repocheck

import (
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
)

const dockerStub = `#!/bin/sh
# Records the argv of "docker run", one argument per line, NUL-free.
case "$1" in
run)
    for a in "$@"; do printf '%s\n' "$a"; done > "$STUB_RUN_LOG"
    ;;
esac
exit 0
`

// runShRun executes ci/run.sh with a stub docker first on PATH and the given
// extra environment, and returns the recorded `docker run` argv.
func runShRun(t *testing.T, env []string, command ...string) []string {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(dockerStub), 0o755); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	log := filepath.Join(dir, "run.log")
	cmd := exec.Command("sh", filepath.Join(root, "ci", "run.sh"))
	cmd.Args = append(cmd.Args, command...)
	cmd.Dir = root
	path := dir + string(os.PathListSeparator) + os.Getenv("PATH")
	for _, kv := range env {
		// STUB_PATH_FIRST=<dir> puts a test's own stubs ahead of the rest.
		if first, ok := strings.CutPrefix(kv, "STUB_PATH_FIRST="); ok {
			path = first + string(os.PathListSeparator) + path
		}
	}
	cmd.Env = append([]string{"PATH=" + path, "STUB_RUN_LOG=" + log}, env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ci/run.sh failed: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("stub docker never saw a `docker run`: %v", err)
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
}

func indexOf(argv []string, want string) int {
	for i, a := range argv {
		if a == want {
			return i
		}
	}
	return -1
}

var assignmentRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// noSocket points ci/run.sh at a docker socket that does not exist, so a test
// of the rest of the argv does not depend on the host having one.
const noSocket = "BOARD_CI_DOCKER_SOCK=/nonexistent/docker.sock"

// sandboxCaches is what ci/run.sh sets for the module, npm and golangci-lint caches: a directory in the
// sibling's own filesystem, not under /go-cache and on no volume.
const sandboxCaches = "GOMODCACHE=/tmp/gomod npm_config_cache=/tmp/npm-cache GOLANGCI_LINT_CACHE=/tmp/golangci"

// TestRunShKeepsOnlyTheGoBuildCacheOnTheVolume: the sibling's module cache and npm cache
// resolve to the container's own filesystem (not under /go-cache, not on a named volume),
// with and without the docker socket (the socket branch adds its own variables and must
// keep these), and the Dockerfile's defaults agree: only GOCACHE (and govulncheck's data) is
// on /go-cache, and golangci-lint's cache is container-local.
func TestRunShKeepsOnlyTheGoBuildCacheOnTheVolume(t *testing.T) {
	t.Run("no socket", func(t *testing.T) {
		checkSandboxCaches(t, runShRun(t, []string{"RALPHD_HOST_WORKSPACE=/host/ws", noSocket}, "true"))
	})
	t.Run("docker socket", func(t *testing.T) {
		argv := runShRun(t, []string{"RALPHD_HOST_WORKSPACE=/host/ws", "RALPHD_RUN_ID=run-42", "BOARD_CI_DOCKER_SOCK=" + listenOnSocket(t)}, "true")
		if indexOf(argv, "--add-host") < 0 {
			t.Fatalf("the socket branch did not run: %q", argv)
		}
		checkSandboxCaches(t, argv)
	})

	dockerfile := readRepoFile(t, "ci", "Dockerfile")
	for _, want := range []string{"GOCACHE=/go-cache/build", "GOLANGCI_LINT_CACHE=/tmp/golangci", "GOMODCACHE=/tmp/gomod", "npm_config_cache=/tmp/npm-cache", `VOLUME ["/go-cache"]`} {
		if !strings.Contains(dockerfile, want) {
			t.Errorf("ci/Dockerfile lacks %s", want)
		}
	}
	if strings.Contains(dockerfile, `"/npm-cache"`) || strings.Contains(dockerfile, "=/npm-cache") {
		t.Error("ci/Dockerfile still names a /npm-cache volume")
	}
	if strings.Contains(dockerfile, "GOLANGCI_LINT_CACHE=/go-cache") || strings.Contains(dockerfile, "/go-cache/golangci") {
		t.Error("ci/Dockerfile keeps golangci-lint's cache on /go-cache")
	}
	cacheFiles := repoCacheFiles(t)
	for _, f := range []string{"ci/golangci.sh", "ci/run.sh", "ci/quality.sh", "ci/Dockerfile", "ci/qualitycheck/govulncheck.go", "Jenkinsfile"} {
		if _, ok := cacheFiles[f]; !ok {
			t.Errorf("the persistent cache scan does not read %s", f)
		}
	}
	for _, problem := range persistentCacheProblems(cacheFiles) {
		t.Error(problem)
	}
	// The lint gate's one invocation, run with a stub golangci-lint in the environment
	// ci/run.sh gives the sibling, resolves its cache off the volume, also when the
	// govulncheck XDG_CACHE_HOME on the volume is in that environment.
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	for _, p := range lintCacheProblems(t, filepath.Join(root, "ci", "golangci.sh")) {
		t.Error(p)
	}
	// Neither Trivy-calling script keeps its cache on the volume; govulncheck's stays there.
	for _, f := range []string{"quality.sh", "release-build.sh"} {
		body := readRepoFile(t, "ci", f)
		if strings.Contains(body, "/go-cache/trivy") || strings.Contains(body, "trivy_cache=/go-cache") {
			t.Errorf("ci/%s keeps a Trivy cache on /go-cache", f)
		}
	}
	if !strings.Contains(readRepoFile(t, "ci", "quality.sh"), "govuln_cache=/go-cache/xdg-cache") {
		t.Error("ci/quality.sh does not keep govulncheck's cache on /go-cache")
	}
}

// checkSandboxCaches asserts that a recorded `docker run` argv sets GOMODCACHE,
// npm_config_cache and GOLANGCI_LINT_CACHE for the command, each outside /go-cache and every mounted volume, and
// mounts no volume but the Go cache's.
func checkSandboxCaches(t *testing.T, argv []string) {
	t.Helper()
	img := indexOf(argv, "board-ci:local")
	if img < 0 {
		t.Fatalf("image missing from argv %q", argv)
	}
	set := map[string]string{}
	for _, a := range argv[img+1:] {
		if k, v, ok := strings.Cut(a, "="); ok && assignmentRE.MatchString(a) {
			set[k] = v
		}
	}
	var volumeDsts []string
	for i, a := range argv {
		if a == "--mount" && i+1 < len(argv) && strings.HasPrefix(argv[i+1], "type=volume,") {
			for _, f := range strings.Split(argv[i+1], ",") {
				if dst, ok := strings.CutPrefix(f, "dst="); ok {
					volumeDsts = append(volumeDsts, dst)
				}
			}
		}
	}
	for _, name := range []string{"GOMODCACHE", "npm_config_cache", "GOLANGCI_LINT_CACHE"} {
		dir := set[name]
		if dir == "" {
			t.Errorf("ci/run.sh sets no %s for the sibling: %q", name, argv[img+1:])
			continue
		}
		if dir == "/go-cache" || strings.HasPrefix(dir, "/go-cache/") {
			t.Errorf("%s=%s is under /go-cache, on the volume", name, dir)
		}
		for _, dst := range volumeDsts {
			if dir == dst || strings.HasPrefix(dir, dst+"/") {
				t.Errorf("%s=%s is on the volume mounted at %s", name, dir, dst)
			}
		}
	}
	if len(volumeDsts) != 1 || volumeDsts[0] != "/go-cache" {
		t.Errorf("the sibling mounts volumes at %q, want only /go-cache", volumeDsts)
	}
}

func TestRunShSiblingArgv(t *testing.T) {
	argv := runShRun(t, []string{
		"RALPHD_HOST_WORKSPACE=/host/path/board",
		"BOARD_PROBE=x",
		noSocket,
		"NOT_BOARD=leak",
		"AWS_SECRET_ACCESS_KEY=leak",
		"PWD=/not/this",
	}, "printenv", "BOARD_PROBE")

	// --user is the test process's own uid:gid.
	wantUser := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	i := indexOf(argv, "--user")
	if i < 0 || i+1 >= len(argv) || argv[i+1] != wantUser {
		t.Errorf("--user: want %q in argv, got %q", wantUser, argv)
	}

	// The bind mount's source is the HOST workspace.
	var bind, volumes []string
	for j, a := range argv {
		if a == "--mount" && j+1 < len(argv) {
			switch {
			case strings.HasPrefix(argv[j+1], "type=bind,"):
				bind = append(bind, argv[j+1])
			case strings.HasPrefix(argv[j+1], "type=volume,"):
				volumes = append(volumes, argv[j+1])
			}
		}
	}
	if len(bind) != 1 || !strings.Contains(","+bind[0]+",", ",src=/host/path/board,") || !strings.Contains(bind[0], "dst=/w") {
		t.Errorf("bind mount: want src=$RALPHD_HOST_WORKSPACE dst=/w, got %q", bind)
	}

	// A named cache volume (not an anonymous or host path) carries the Go cache.
	goCache := false
	for _, v := range volumes {
		if strings.Contains(","+v+",", ",src=board-go-cache,") && strings.Contains(v, "dst=/go-cache") {
			goCache = true
		}
	}
	if !goCache {
		t.Errorf("want a named volume board-go-cache at /go-cache, got %q", volumes)
	}
	// /go-cache is the only volume: no npm cache volume, nothing at /npm-cache.
	if len(volumes) != 1 {
		t.Errorf("want exactly one named volume (the Go build cache), got %q", volumes)
	}
	for _, a := range argv {
		if strings.Contains(a, "npm-cache") && strings.HasPrefix(a, "type=") || strings.Contains(a, "dst=/npm-cache") {
			t.Errorf("ci/run.sh still mounts an npm cache volume: %q", a)
		}
	}

	// The command after the image: env carries BOARD_PROBE=x and only BOARD_ names.
	img := indexOf(argv, "board-ci:local")
	if img < 0 {
		t.Fatalf("image board-ci:local missing from argv %q", argv)
	}
	tail := argv[img+1:]
	if indexOf(tail, "BOARD_PROBE=x") < 0 {
		t.Errorf("BOARD_PROBE=x not forwarded: %q", tail)
	}
	for _, a := range tail {
		if assignmentRE.MatchString(a) && !strings.HasPrefix(a, "BOARD_") && a != "GOMODCACHE=/tmp/gomod" && a != "npm_config_cache=/tmp/npm-cache" && a != "GOLANGCI_LINT_CACHE=/tmp/golangci" {
			t.Errorf("non-BOARD_ variable forwarded: %q", a)
		}
	}
	for _, a := range argv {
		if a == "-e" || a == "--env" || a == "--env-file" || strings.HasPrefix(a, "--env=") || strings.Contains(a, "leak") {
			t.Errorf("caller variable reaches docker run argv: %q", a)
		}
	}
	if len(tail) < 2 || tail[len(tail)-2] != "printenv" || tail[len(tail)-1] != "BOARD_PROBE" {
		t.Errorf("the caller's command must come last, got %q", tail)
	}
}

func TestRunShWithoutBoardVariablesAddsNoEnv(t *testing.T) {
	argv := runShRun(t, []string{"RALPHD_HOST_WORKSPACE=/host/ws", noSocket}, "true")
	img := indexOf(argv, "board-ci:local")
	if img < 0 || strings.Join(argv[img+1:], " ") != "env "+sandboxCaches+" "+noSocket+" true" {
		t.Errorf("want only the cache locations, the caller's BOARD_ variable and the command after the image, got %q", argv)
	}
	for _, a := range argv {
		if strings.Contains(a, "docker.sock") && !strings.HasPrefix(a, "BOARD_CI_DOCKER_SOCK=") || a == "--group-add" || a == "--add-host" {
			t.Errorf("no docker socket exists, yet argv wires one up: %q", argv)
		}
	}
}

// listenOnSocket creates a real unix socket, which is what ci/run.sh tests for.
func listenOnSocket(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "docker.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return path
}

// argAfter returns the value following the first occurrence of flag.
func argAfter(argv []string, flag, prefix string) string {
	for i, a := range argv {
		if a == flag && i+1 < len(argv) && strings.HasPrefix(argv[i+1], prefix) {
			return argv[i+1]
		}
	}
	return ""
}

// TestRunShMountsTheDockerSocketForTheSiblingMatrix: the Postgres leg starts its
// container through the docker socket, as a labelled sibling of the sibling, and
// reaches it on the docker host.
func TestRunShMountsTheDockerSocketForTheSiblingMatrix(t *testing.T) {
	sock := listenOnSocket(t)
	info, err := os.Stat(sock)
	if err != nil {
		t.Fatal(err)
	}
	argv := runShRun(t, []string{
		"RALPHD_HOST_WORKSPACE=/host/ws",
		"RALPHD_RUN_ID=run-42",
		"BOARD_CI_DOCKER_SOCK=" + sock,
	}, "true")

	if got := argAfter(argv, "--mount", "type=bind,src="+sock+","); got != "type=bind,src="+sock+",dst=/var/run/docker.sock" {
		t.Errorf("the socket is not bind-mounted at /var/run/docker.sock: %q", argv)
	}
	if gid := fmt.Sprint(info.Sys().(*syscall.Stat_t).Gid); argAfter(argv, "--group-add", gid) != gid {
		t.Errorf("the sibling does not join the socket's group %s: %q", gid, argv)
	}
	if argAfter(argv, "--add-host", "host.docker.internal:") != "host.docker.internal:host-gateway" {
		t.Errorf("host.docker.internal does not resolve to the docker host: %q", argv)
	}
	if argAfter(argv, "--label", "ralphd.role=") != "ralphd.role=sibling" || argAfter(argv, "--label", "ralphd.run=") != "ralphd.run=run-42" {
		t.Errorf("the sibling is not labelled with the run: %q", argv)
	}
	img := indexOf(argv, "board-ci:local")
	tail := argv[img+1:]
	for _, want := range []string{"BOARD_CI_DOCKER_HOST=host.docker.internal", "BOARD_CI_RUN_ID=run-42", "BOARD_CI_DOCKER_SOCK=" + sock} {
		if indexOf(tail, want) < 0 {
			t.Errorf("%s does not reach the command: %q", want, tail)
		}
	}
	if tail[len(tail)-1] != "true" {
		t.Errorf("the caller's command must come last: %q", tail)
	}
}

// statStub stands in for `stat`: it reports group 4242 for a file, or for a link
// it was told to follow, and group 1111 for a symbolic link itself. A test cannot
// give a link and its target different real groups without a second group of its
// own.
const statStub = `#!/bin/sh
follow=
for a in "$@"; do
    case "$a" in -L*) follow=1 ;; esac
    path=$a
done
if [ -h "$path" ] && [ -z "$follow" ]; then echo 1111; else echo 4242; fi
`

// TestRunShJoinsTheGroupOfTheSocketASymlinkPointsTo: /var/run/docker.sock may be
// a symbolic link (a docker proxy's socket), whose own group cannot open the
// socket; the sibling joins the group of the link's target.
func TestRunShJoinsTheGroupOfTheSocketASymlinkPointsTo(t *testing.T) {
	sock := listenOnSocket(t)
	link := filepath.Join(t.TempDir(), "docker.sock")
	if err := os.Symlink(sock, link); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "stat"), []byte(statStub), 0o755); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	for name, path := range map[string]string{"symlink": link, "plain socket": sock} {
		t.Run(name, func(t *testing.T) {
			argv := runShRun(t, []string{
				"RALPHD_HOST_WORKSPACE=/host/ws",
				"BOARD_CI_DOCKER_SOCK=" + path,
				"STUB_PATH_FIRST=" + bin,
			}, "true")
			if got := argAfter(argv, "--group-add", ""); got != "4242" {
				t.Errorf("--group-add = %q, want 4242, the group of the socket: %q", got, argv)
			}
		})
	}
}

// TestRunShMemoryCap: BOARD_CI_MEMORY puts a hard limit on the sibling's
// cgroup with swap included (--memory-swap equal to --memory, so a runaway is
// OOM-killed in its container instead of swapping), and without it the
// sibling has no limit.
func TestRunShMemoryCap(t *testing.T) {
	argv := runShRun(t, []string{"RALPHD_HOST_WORKSPACE=/host/ws", noSocket, "BOARD_CI_MEMORY=12g"}, "true")
	img := indexOf(argv, "board-ci:local")
	if img < 0 {
		t.Fatalf("image board-ci:local missing from argv %q", argv)
	}
	for _, want := range []string{"--memory=12g", "--memory-swap=12g"} {
		if i := indexOf(argv, want); i < 0 || i > img {
			t.Errorf("want %s before the image, got %q", want, argv)
		}
	}
	argv = runShRun(t, []string{"RALPHD_HOST_WORKSPACE=/host/ws", noSocket}, "true")
	for _, a := range argv {
		if strings.HasPrefix(a, "--memory") {
			t.Errorf("no BOARD_CI_MEMORY, yet argv caps memory: %q", argv)
		}
	}
}

// allowedPersistent is the whole set of paths under the shared /go-cache volume that any CI
// file may name: the volume itself, the Go build cache, and govulncheck's data (its
// XDG_CACHE_HOME and the govulncheck directory in it, which the nightly removes). Every
// other path there, including one nested inside an allowed directory
// (/go-cache/xdg-cache/golangci, /go-cache/build/lint), is a cache that must not persist.
var allowedPersistent = []string{"/go-cache", "/go-cache/build", "/go-cache/xdg-cache", "/go-cache/xdg-cache/govulncheck"}

// allowedCacheAssignments is every NAME=/go-cache... assignment a CI file may carry, by
// name: GOCACHE (the image's ENV), quality.sh's govulncheck XDG_CACHE_HOME and ci/run.sh's
// mount target for the volume itself.
var allowedCacheAssignments = map[string]string{
	"GOCACHE":      "/go-cache/build",
	"govuln_cache": "/go-cache/xdg-cache",
	"dst":          "/go-cache",
}

// goCachePathRE matches a whole /go-cache path, every segment of it.
var goCachePathRE = regexp.MustCompile(`/go-cache(?:/[A-Za-z0-9._-]+)*`)

// goCacheAssignRE matches NAME=/go-cache... (quoted or not, with or without -e/--env/ENV).
var goCacheAssignRE = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)=["']?(/go-cache(?:/[A-Za-z0-9._-]+)*)`)

// goCacheFlagRE matches a --cache-dir style flag pointed at the volume.
var goCacheFlagRE = regexp.MustCompile(`--[a-z-]*cache[a-z-]*[= ]["']?/go-cache`)

// repoCacheFiles is every file that can decide where a CI cache lives: every non-test
// file under ci/ (scripts, the image's Dockerfile, the Go gates; testdata and _test.go
// files excluded), the Jenkinsfile and the root Dockerfile.
func repoCacheFiles(t *testing.T) map[string]string {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	files := map[string]string{
		"Jenkinsfile": readRepoFile(t, "Jenkinsfile"),
		"Dockerfile":  readRepoFile(t, "Dockerfile"),
	}
	repo, err := os.OpenRoot(root)
	if err != nil {
		t.Fatalf("open %s: %v", root, err)
	}
	defer repo.Close()
	tree := repo.FS()
	err = fs.WalkDir(tree, "ci", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "node_modules" {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		raw, err := fs.ReadFile(tree, path)
		if err != nil {
			return err
		}
		files[path] = string(raw)
		return nil
	})
	if err != nil {
		t.Fatalf("walk ci/: %v", err)
	}
	return files
}

// persistentCacheProblems lists every place in files (name -> body) that puts a cache on
// the shared volume other than the allowed set: a /go-cache path outside allowedPersistent
// (compared whole, so a directory nested in an allowed one is caught), a NAME=/go-cache...
// assignment other than allowedCacheAssignments, or a --cache-dir style flag on the volume.
func persistentCacheProblems(files map[string]string) []string {
	var problems []string
	for name, body := range files {
		for _, m := range goCachePathRE.FindAllString(body, -1) {
			if indexOf(allowedPersistent, m) < 0 {
				problems = append(problems, fmt.Sprintf("%s names %s on the shared volume; only %q may persist", name, m, allowedPersistent))
			}
		}
		for _, m := range goCacheAssignRE.FindAllStringSubmatch(body, -1) {
			if allowedCacheAssignments[m[1]] != m[2] {
				problems = append(problems, fmt.Sprintf("%s sets %s=%s on the shared volume; only %v may", name, m[1], m[2], allowedCacheAssignments))
			}
		}
		for _, m := range goCacheFlagRE.FindAllString(body, -1) {
			problems = append(problems, fmt.Sprintf("%s points a cache flag at the shared volume: %q", name, m))
		}
	}
	return problems
}

// lintStub stands in for golangci-lint: it records the cache directory the real one would
// use (GOLANGCI_LINT_CACHE, else os.UserCacheDir()/golangci-lint, which is
// $XDG_CACHE_HOME/golangci-lint, else $HOME/.cache/golangci-lint).
const lintStub = `#!/bin/sh
if [ -n "${GOLANGCI_LINT_CACHE:-}" ]; then d=$GOLANGCI_LINT_CACHE
elif [ -n "${XDG_CACHE_HOME:-}" ]; then d=$XDG_CACHE_HOME/golangci-lint
else d=$HOME/.cache/golangci-lint
fi
printf '%s\n' "$d" > "$STUB_LINT_CACHE_LOG"
`

// siblingCacheEnv is the cache environment ci/run.sh hands the sibling (its NAME=value
// arguments after the image, from a run against the stub docker).
func siblingCacheEnv(t *testing.T) []string {
	t.Helper()
	argv := runShRun(t, []string{"RALPHD_HOST_WORKSPACE=/host/ws", noSocket}, "true")
	img := indexOf(argv, "board-ci:local")
	if img < 0 {
		t.Fatalf("image missing from argv %q", argv)
	}
	var env []string
	for _, a := range argv[img+1:] {
		if assignmentRE.MatchString(a) && !strings.HasPrefix(a, "BOARD_") {
			env = append(env, a)
		}
	}
	return env
}

// dockerfileEnv is the environment the ENV instructions of dockerfile's final stage give
// a container (both the NAME=value and the legacy "NAME value" form, continuation lines
// joined, $NAME and ${NAME} expanded against earlier ENV values as docker does), in order.
func dockerfileEnv(dockerfile string) []string {
	joined := strings.ReplaceAll(dockerfile, "\\\n", " ")
	var env []string
	vals := map[string]string{}
	set := func(k, v string) {
		v = os.Expand(strings.Trim(v, `"'`), func(n string) string { return vals[n] })
		vals[k] = v
		env = append(env, k+"="+v)
	}
	for _, line := range strings.Split(joined, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch strings.ToUpper(fields[0]) {
		case "FROM":
			env, vals = nil, map[string]string{}
		case "ENV":
			if len(fields) < 2 {
				continue
			}
			if !strings.Contains(fields[1], "=") {
				set(fields[1], strings.Join(fields[2:], " "))
				continue
			}
			for _, f := range fields[1:] {
				if k, v, ok := strings.Cut(f, "="); ok {
					set(k, v)
				}
			}
		}
	}
	return env
}

// imageEnv is the environment the CI image (ci/Dockerfile's final stage) gives every
// sibling before ci/run.sh's own assignments: GOCACHE=/go-cache/build among it. PATH is
// left out, so the stub stays first.
func imageEnv(t *testing.T) []string {
	t.Helper()
	var env []string
	for _, kv := range dockerfileEnv(readRepoFile(t, "ci", "Dockerfile")) {
		if !strings.HasPrefix(kv, "PATH=") {
			env = append(env, kv)
		}
	}
	return env
}

// lintCacheProblems runs script (a copy of ci/golangci.sh, from a scratch repository root
// so its cd lands there) with the stub first on PATH, in the environment a sibling really
// gets (the image's ENV, GOCACHE=/go-cache/build included, overridden by ci/run.sh's
// NAME=value arguments), with and without govulncheck's XDG_CACHE_HOME on the volume
// inherited, and reports each run whose lint cache resolves under /go-cache.
func lintCacheProblems(t *testing.T, script string) []string {
	t.Helper()
	body, err := os.ReadFile(script)
	if err != nil {
		t.Fatalf("read %s: %v", script, err)
	}
	repo := t.TempDir()
	scratch, err := os.OpenRoot(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer scratch.Close()
	if err := scratch.Mkdir("ci", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := scratch.WriteFile("ci/golangci.sh", body, 0o755); err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(repo, "ci", "golangci.sh")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "golangci-lint"), []byte(lintStub), 0o755); err != nil {
		t.Fatal(err)
	}
	sibling := append(imageEnv(t), siblingCacheEnv(t)...)
	var problems []string
	for _, extra := range [][]string{nil, {"XDG_CACHE_HOME=/go-cache/xdg-cache"}} {
		log := filepath.Join(t.TempDir(), "cache.log")
		cmd := exec.Command("sh", copyPath)
		cmd.Dir = repo
		cmd.Env = append(append([]string{
			"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
			"HOME=/tmp",
			"STUB_LINT_CACHE_LOG=" + log,
		}, sibling...), extra...)
		if out, err := cmd.CombinedOutput(); err != nil {
			problems = append(problems, fmt.Sprintf("ci/golangci.sh with %q failed: %v\n%s", extra, err, out))
			continue
		}
		raw, err := os.ReadFile(log)
		if err != nil {
			problems = append(problems, fmt.Sprintf("ci/golangci.sh with %q never ran golangci-lint: %v", extra, err))
			continue
		}
		dir := filepath.Clean(strings.TrimSpace(string(raw)))
		if dir == "/go-cache" || strings.HasPrefix(dir, "/go-cache/") {
			problems = append(problems, fmt.Sprintf("golangci-lint's cache resolves to %s, on the shared volume (env %q)", dir, extra))
		}
	}
	return problems
}

// TestPersistentCacheSetRejectsOtherCachesOnTheVolume: both checks fail for golangci-lint's
// cache on the volume however a script puts it there (the finding's
// /go-cache/xdg-cache/golangci, a directory inside the build cache, the XDG fallback with
// GOLANGCI_LINT_CACHE dropped, a path built from a variable), the path check fails for a
// Trivy and a module cache, a cache flag or a nested path in any file, and both pass the
// committed tree's own content.
func TestPersistentCacheSetRejectsOtherCachesOnTheVolume(t *testing.T) {
	const runLint = "exec golangci-lint run ./...\n"
	committed := readRepoFile(t, "ci", "golangci.sh")
	if !strings.Contains(committed, runLint) {
		t.Fatalf("ci/golangci.sh no longer ends with %q; update the mutations", runLint)
	}
	lintMutations := map[string]struct {
		line    string
		literal bool // the text check sees it as well
	}{
		"finding: nested in govulncheck's dir": {"GOLANGCI_LINT_CACHE=/go-cache/xdg-cache/golangci exec golangci-lint run ./...\n", true},
		"nested in the build cache":            {"export GOLANGCI_LINT_CACHE=/go-cache/build/golangci\n" + runLint, true},
		"XDG fallback on the volume":           {"unset GOLANGCI_LINT_CACHE\nexport XDG_CACHE_HOME=/go-cache/xdg-cache\n" + runLint, true},
		"built from a variable":                {"v=/go-cache\nGOLANGCI_LINT_CACHE=\"$v/lint\" exec golangci-lint run ./...\n", false},
		// Built from the image's GOCACHE=/go-cache/build, which only the image's ENV sets.
		"finding: under the image's GOCACHE": {"GOLANGCI_LINT_CACHE=\"$GOCACHE/lint-index\" exec golangci-lint run ./...\n", false},
		"beside the image's GOCACHE":         {"GOLANGCI_LINT_CACHE=\"$(dirname \"$GOCACHE\")/lint\" exec golangci-lint run ./...\n", false},
		"XDG fallback from GOCACHE":          {"unset GOLANGCI_LINT_CACHE\nexport XDG_CACHE_HOME=\"${GOCACHE%/build}\"\n" + runLint, false},
		"HOME fallback from GOCACHE":         {"unset GOLANGCI_LINT_CACHE XDG_CACHE_HOME\nexport HOME=\"$GOCACHE\"\n" + runLint, false},
	}
	for name, m := range lintMutations {
		t.Run(name, func(t *testing.T) {
			mutated := strings.Replace(committed, runLint, m.line, 1)
			script := filepath.Join(t.TempDir(), "golangci.sh")
			if err := os.WriteFile(script, []byte(mutated), 0o755); err != nil {
				t.Fatal(err)
			}
			if len(lintCacheProblems(t, script)) == 0 {
				t.Errorf("the run check passed golangci.sh with %q", m.line)
			}
			if m.literal && len(persistentCacheProblems(map[string]string{"ci/golangci.sh": mutated})) == 0 {
				t.Errorf("the text check passed golangci.sh with %q", m.line)
			}
		})
	}
	for _, bad := range []string{
		"ENV GOLANGCI_LINT_CACHE=/go-cache/golangci",
		"ENV TRIVY_CACHE_DIR=/go-cache/trivy",
		"ENV GOMODCACHE=/go-cache/mod",
		"ENV XDG_CACHE_HOME=/go-cache/xdg-cache",
		`sh "ci/run.sh trivy fs --cache-dir /go-cache/xdg-cache ."`,
		`extra_env="GOMODCACHE=/tmp/gomod GOLANGCI_LINT_CACHE=/go-cache/build"`,
	} {
		if len(persistentCacheProblems(map[string]string{"x": bad + "\n"})) == 0 {
			t.Errorf("%q passed the persistent cache set check", bad)
		}
	}
	good := "ENV GOCACHE=/go-cache/build\ngovuln_cache=/go-cache/xdg-cache\nrm -rf /go-cache/xdg-cache/govulncheck\n"
	for _, p := range persistentCacheProblems(map[string]string{"x": good}) {
		t.Errorf("the allowed set failed the check: %s", p)
	}
}

// TestDockerfileEnvIsTheImageEnvironment: the lint run's base environment is the CI
// image's own: the committed ci/Dockerfile yields GOCACHE on the volume and the
// container-local lint cache and HOME, and the parser keeps only the final stage, joins
// continuation lines, reads the legacy form and expands earlier values.
func TestDockerfileEnvIsTheImageEnvironment(t *testing.T) {
	got := imageEnv(t)
	for _, want := range []string{"GOCACHE=/go-cache/build", "GOLANGCI_LINT_CACHE=/tmp/golangci", "GOMODCACHE=/tmp/gomod", "HOME=/tmp"} {
		if indexOf(got, want) < 0 {
			t.Errorf("the CI image environment %q lacks %s", got, want)
		}
	}
	const df = "FROM a AS tools\nENV GOCACHE=/elsewhere\nFROM b\nENV GOCACHE=/go-cache/build \\\n    LINT=\"$GOCACHE/lint\"\nENV HOME /tmp\nENV X=${HOME}/x\n"
	want := []string{"GOCACHE=/go-cache/build", "LINT=/go-cache/build/lint", "HOME=/tmp", "X=/tmp/x"}
	if got := dockerfileEnv(df); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("dockerfileEnv = %q, want %q", got, want)
	}
}
