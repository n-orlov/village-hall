package repocheck

// R9: a pool node's Docker daemon is shared by the builds that run on it, so no
// build may read an image by a name another build can move. These tests run the
// real image scripts in two scratch checkouts against one stub docker whose tags
// are files: a name holds whatever was tagged with it last, as on a node.

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// nodeDockerStub is the node's daemon: $NODE/tags/<name> holds the content of
// the image a name points at. STUB_ME names the caller. After the call whose
// arguments hold STUB_HOOK_AFTER it runs $STUB_HOOK, once: the other build's
// turn.
const nodeDockerStub = `#!/bin/sh
slot() { printf '%s/tags/%s' "$NODE" "$(printf '%s' "$1" | tr '/' '_')"; }
all=" $* "
tag="" oci="" prev=""
for a; do
	case $prev in
	-t | --tag) tag=$a ;;
	--output) oci=$a ;;
	esac
	prev=$a
done
case $1 in
build) cat ci/Dockerfile >"$(slot "$tag")" ;;
tag) cp "$(slot "$2")" "$(slot "$3")" || exit 1 ;;
pull) for ref; do :; done; cat ci/Dockerfile >"$(slot "$ref")" ;;
image) [ -f "$(slot "$3")" ] || exit 1 ;;
create) echo holder ;;
cp) : >"$3" ;;
buildx)
	if [ "$2" = build ]; then
		case $oci in
		type=oci,dest=*) oci=${oci#type=oci,dest=}; echo "$STUB_ME" >"${oci%%,*}" ;;
		type=docker,dest=*)
			oci=${oci#type=docker,dest=}
			{ echo "${oci##*,name=}"; echo "$STUB_ME"; } >"${oci%%,*}"
			;;
		esac
		[ -z "$tag" ] || echo "$STUB_ME" >"$(slot "$tag")"
	fi
	;;
save)
	[ -f "$(slot "$4")" ] || exit 1
	{ echo "$4"; cat "$(slot "$4")"; } >"$3"
	;;
load) sed 1d "$3" >"$(slot "$(sed -n 1p "$3")")" ;;
rmi)
	for ref; do :; done
	echo "$ref" >>"$NODE/removed-by-$STUB_ME"
	rm -f "$(slot "$ref")"
	;;
run)
	case $all in
	*" --entrypoint stat "*) echo "$(id -u):$(id -g)" ;;
	*" --entrypoint "*) ;;
	*)
		for a; do
			case $a in
			board:* | board-ci:*)
				[ -f "$(slot "$a")" ] || { echo "no image $a" >&2; exit 125; }
				cat "$(slot "$a")" >>"$NODE/ran-by-$STUB_ME"
				[ -z "${STUB_RUN_FAILS:-}" ] || exit 1
				break
				;;
			esac
		done
		;;
	esac
	;;
port) echo 127.0.0.1:1 ;;
esac
case $all in
*" ${STUB_HOOK_AFTER:-no hook} "*)
	if [ -f "${STUB_HOOK:-}" ]; then
		mv "$STUB_HOOK" "$STUB_HOOK.ran"
		sh "$STUB_HOOK.ran" || exit 1
	fi
	;;
esac
exit 0
`

// pool is one node: a stub docker and the tags it holds.
type pool struct {
	t         *testing.T
	node, bin string
}

func newPool(t *testing.T) pool {
	t.Helper()
	p := pool{t: t, node: t.TempDir(), bin: t.TempDir()}
	writeFiles(t, p.node, map[string]string{"tags/.keep": ""})
	for name, body := range map[string]string{
		"docker": nodeDockerStub, "curl": "#!/bin/sh\nprintf 200\n",
		"uname": "#!/bin/sh\necho \"${STUB_MACHINE:-x86_64}\"\n",
	} {
		if err := os.WriteFile(filepath.Join(p.bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func (p pool) tag(name, content string) {
	p.t.Helper()
	writeFiles(p.t, p.node, map[string]string{"tags/" + name: content})
}

func (p pool) tags() []string {
	p.t.Helper()
	entries, err := os.ReadDir(filepath.Join(p.node, "tags"))
	if err != nil {
		p.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.Name() != ".keep" {
			names = append(names, e.Name())
		}
	}
	return names
}

// lines is a record file of the node, one entry a line.
func (p pool) lines(name string) []string {
	raw, err := os.ReadFile(filepath.Join(p.node, name))
	if err != nil {
		return nil
	}
	return strings.Fields(string(raw))
}

// checkout is one build's scratch checkout: the image scripts, with the given
// ones replaced, and a Dockerfile of its own.
func (p pool) checkout(dockerfile string, replaced map[string]string) string {
	p.t.Helper()
	dir := p.t.TempDir()
	files := map[string]string{"ci/Dockerfile": dockerfile}
	for _, name := range []string{
		"run.sh", "jenkins-image.sh", "image-name.sh", "image-tag.sh", "deps-env.sh", "registry-env.sh",
		"image-build.sh", "image-check.sh",
	} {
		files["ci/"+name] = readRepoFile(p.t, "ci", name)
	}
	for name, body := range replaced {
		files[name] = body
	}
	writeFiles(p.t, dir, files)
	for name := range files {
		if err := os.Chmod(filepath.Join(dir, name), 0o755); err != nil {
			p.t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(dir, "ci", "Dockerfile"), 0o644); err != nil {
		p.t.Fatal(err)
	}
	return dir
}

func (p pool) env(who string, extra ...string) []string {
	return append([]string{
		"PATH=" + p.bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + p.node, "NODE=" + p.node, "STUB_ME=" + who,
		"BOARD_CI_DOCKER_SOCK=/nonexistent/docker.sock",
	}, extra...)
}

func shIn(dir string, env []string, args ...string) (string, error) {
	cmd := exec.Command("sh", args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// hook writes the other build's turn: its commands, in its checkout and
// environment, run by the stub docker of the first build.
func (p pool) hook(dir string, env []string, commands ...string) string {
	p.t.Helper()
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	script := "cd " + quote(dir) + " || exit 1\n"
	for _, command := range commands {
		script += "env -i"
		for _, assignment := range env {
			script += " " + quote(assignment)
		}
		script += " sh " + command + " || exit 1\n"
	}
	path := filepath.Join(p.t.TempDir(), "hook.sh")
	writeFiles(p.t, filepath.Dir(path), map[string]string{"hook.sh": script})
	return path
}

// jenkinsBuild is what Jenkins sets for build 7 of a job: two jobs' builds can
// have one number.
func jenkinsBuild(job string) []string {
	return []string{"JOB_NAME=" + job, "BUILD_NUMBER=7", "BOARD_CI_CACHE_VOLUME=cache"}
}

// toolchainProblems runs the interleaving of R9: build A prepares the toolchain
// image, build B, with other image inputs, prepares its own on the same node,
// then A runs its command. A must run the image of A's inputs, under a name that
// holds their hash.
func toolchainProblems(t *testing.T, replaced map[string]string, registry ...string) []string {
	t.Helper()
	p := newPool(t)
	a := p.checkout("FROM inputs-of-a\n", replaced)
	b := p.checkout("FROM inputs-of-b\n", replaced)
	envA := p.env("a", append(jenkinsBuild("hall/ci/a"), registry...)...)
	envB := p.env("b", append(jenkinsBuild("hall/ci/b"), registry...)...)
	for _, step := range []struct {
		dir  string
		env  []string
		args []string
	}{
		{a, envA, []string{"ci/jenkins-image.sh"}},
		{b, envB, []string{"ci/jenkins-image.sh"}},
		{a, envA, []string{"ci/run.sh", "true"}},
		{b, envB, []string{"ci/run.sh", "true"}},
	} {
		if out, err := shIn(step.dir, step.env, step.args...); err != nil {
			return []string{strings.Join(step.args, " ") + " failed: " + err.Error() + "\n" + out}
		}
	}
	var problems []string
	for who, dir := range map[string]string{"a": a, "b": b} {
		if got := p.lines("ran-by-" + who); !slices.Equal(got, []string{"FROM", "inputs-of-" + who}) {
			problems = append(problems, "build "+who+" ran the image of "+strings.Join(got, " "))
		}
		want := "board-ci:" + mustTag(t, filepath.Join(dir, "ci"))
		if !slices.Contains(p.tags(), want) {
			problems = append(problems, "the node holds no "+want+" but "+strings.Join(p.tags(), " "))
		}
	}
	return problems
}

func TestAJenkinsBuildRunsTheToolchainImageOfItsOwnInputs(t *testing.T) {
	for _, registry := range [][]string{nil, {"BOARD_CI_REGISTRY=" + testRegistry}} {
		for _, problem := range toolchainProblems(t, nil, registry...) {
			t.Errorf("registry %v: %s", registry, problem)
		}
	}
	shared := replaceOnce(t, readRepoFile(t, "ci", "image-name.sh"), `echo "board-ci:$hash"`, "echo board-ci:local")
	if len(toolchainProblems(t, map[string]string{"ci/image-name.sh": shared})) == 0 {
		t.Error("the shared name board-ci:local was not caught")
	}
}

func TestOutsideJenkinsRunShUsesBoardCiLocal(t *testing.T) {
	// One of the two variables alone names no build.
	for _, env := range [][]string{nil, {"BUILD_NUMBER=7"}, {"JOB_NAME=hall/ci/a"}} {
		argv := runShRun(t, append([]string{noSocket}, env...), "true")
		if indexOf(argv, "board-ci:local") < 0 {
			t.Errorf("%v: ci/run.sh does not run board-ci:local: %q", env, argv)
		}
	}
	argv := runShRun(t, []string{noSocket, "JOB_NAME=hall/ci/a", "BUILD_NUMBER=7"}, "true")
	if want := "board-ci:" + mustTag(t, ""); indexOf(argv, want) < 0 {
		t.Errorf("in a Jenkins build ci/run.sh does not run %s: %q", want, argv)
	}
	argv = runShRun(t, []string{noSocket, "JOB_NAME=hall/ci/a", "BUILD_NUMBER=7", "BOARD_CI_IMAGE=board-ci:mine"}, "true")
	if indexOf(argv, "board-ci:mine") < 0 {
		t.Errorf("BOARD_CI_IMAGE does not override the name: %q", argv)
	}
}

func productName(t *testing.T, env ...string) string {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	out, err := shIn(root, append([]string{"PATH=" + os.Getenv("PATH")}, env...), "ci/image-name.sh", "product")
	if err != nil {
		t.Fatalf("ci/image-name.sh product: %v\n%s", err, out)
	}
	return strings.TrimSpace(out)
}

func TestTheProductImageTagCarriesTheBuildsID(t *testing.T) {
	long := "hall/ci/" + strings.Repeat("a-long-branch-name%2F", 12)
	seen := map[string]string{}
	for _, build := range [][2]string{
		{"hall/ci/main", "7"}, {"hall/ci/main", "8"}, {"hall/ci/a-b", "7"}, {"hall/ci/a_b", "7"},
		{"hall/ci/a%2Fb", "7"}, {"hall/ci-a/b", "7"}, {long + "one", "7"}, {long + "two", "7"},
	} {
		name := productName(t, "JOB_NAME="+build[0], "BUILD_NUMBER="+build[1])
		tag, found := strings.CutPrefix(name, "board:")
		if !found || len(tag) > 128 || strings.Trim(tag, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-") != "" {
			t.Errorf("%v: %q is no image name docker takes", build, name)
		}
		if !strings.HasSuffix(name, "-"+build[1]) {
			t.Errorf("%v: %q does not end in the build number", build, name)
		}
		if other, taken := seen[name]; taken {
			t.Errorf("%v and %s share the name %s", build, other, name)
		}
		seen[name] = build[0] + " " + build[1]
	}
	if got := productName(t); got != "board:ci" {
		t.Errorf("outside Jenkins the name is %q, want board:ci", got)
	}
}

// laneStubs are what ci/image-check.sh calls beside docker. The ci/run.sh stub
// records the image the deployed-configuration test would start.
var laneStubs = map[string]string{
	"ci/image-goproxy-check.sh": "#!/bin/sh\n",
	"ci/run.sh": `#!/bin/sh
if [ -n "${BOARD_IMAGE_REF:-}" ]; then
	cat "$NODE/tags/$BOARD_IMAGE_REF" >>"$NODE/ran-by-$STUB_ME" || exit 1
fi
while [ $# -gt 0 ]; do
	if [ "$1" = --junitfile ]; then echo '<testsuites/>' >"$2"; fi
	shift
done
`,
}

const (
	imageBuildLane    = "ci/image-build.sh ci-results/board-image.tar"
	deployedCheckLane = "ci/image-check.sh ci-results"
)

// laneScripts are the two lanes' scripts, with the given ones replaced, and the
// stubs of what they call.
func laneScripts(replaced map[string]string) map[string]string {
	files := map[string]string{}
	for name, body := range laneStubs {
		files[name] = body
	}
	for name, body := range replaced {
		files[name] = body
	}
	return files
}

// interleavedLaneProblems runs two builds' image lanes on one node: B's Image
// build between A's load and A's save, and B's Deployed check between A's load
// and A's runs. Each build must save and run its own image.
func interleavedLaneProblems(t *testing.T, replaced map[string]string, machine string) []string {
	t.Helper()
	p := newPool(t)
	a := p.checkout("FROM a\n", laneScripts(replaced))
	b := p.checkout("FROM b\n", laneScripts(replaced))
	envA := p.env("a", append(jenkinsBuild("hall/ci/a"), "STUB_MACHINE="+machine)...)
	envB := p.env("b", append(jenkinsBuild("hall/ci/b"), "STUB_MACHINE="+machine)...)
	var problems []string
	lane := func(args, after, turn string) {
		env := append(slices.Clone(envA), "STUB_HOOK_AFTER="+after, "STUB_HOOK="+p.hook(b, envB, turn))
		if out, err := shIn(a, env, strings.Fields(args)...); err != nil {
			problems = append(problems, args+" failed: "+err.Error()+"\n"+out)
		}
	}
	lane(imageBuildLane, "--load", imageBuildLane)
	lane(deployedCheckLane, "load", deployedCheckLane)
	for who, dir := range map[string]string{"a": a, "b": b} {
		for _, tar := range []string{"board-image.tar", "board-image-arm64.tar"} {
			raw, err := os.ReadFile(filepath.Join(dir, "ci-results", tar))
			if _, content, _ := strings.Cut(string(raw), "\n"); err != nil || content != who+"\n" {
				problems = append(problems, "build "+who+"'s "+tar+" holds the image of "+strings.TrimSpace(content))
			}
		}
		// vh version, the deployed-configuration test and the health probe.
		if got := p.lines("ran-by-" + who); !slices.Equal(got, []string{who, who, who}) {
			problems = append(problems, "build "+who+"'s Deployed check ran the images of "+strings.Join(got, " "))
		}
	}
	return problems
}

func TestTwoBuildsImageLanesOnOneNodeKeepToTheirOwnImage(t *testing.T) {
	for _, machine := range []string{"x86_64", "aarch64"} {
		for _, problem := range interleavedLaneProblems(t, nil, machine) {
			t.Errorf("on %s: %s", machine, problem)
		}
	}
	build := readRepoFile(t, "ci", "image-build.sh")
	check := readRepoFile(t, "ci", "image-check.sh")
	bareBuild := replaceOnce(t, build, `tag=$(sh "$repo_root/ci/image-name.sh" product)`, "tag=board:ci")
	bareCheck := replaceOnce(t, check, "tag=$(sh ci/image-name.sh product)", "tag=board:ci")
	for name, replaced := range map[string]map[string]string{
		"a bare tag in Image build":    {"ci/image-build.sh": bareBuild},
		"a bare tag in Deployed check": {"ci/image-check.sh": bareCheck},
		"a bare tag in both lanes":     {"ci/image-build.sh": bareBuild, "ci/image-check.sh": bareCheck},
	} {
		if len(interleavedLaneProblems(t, replaced, "x86_64")) == 0 {
			t.Errorf("%s was not caught", name)
		}
	}
}

// removalProblems runs each image lane of one build, passing and failing, on a
// node that holds other tags: afterwards the lane's own tag is gone, it removed
// no other and every other is still there.
func removalProblems(t *testing.T, replaced map[string]string) []string {
	t.Helper()
	var problems []string
	others := []string{"board-ci:local", "board:ci", "board:ci-another-build-7", "village-hall:v0.0.0-dryrun"}
	env := jenkinsBuild("hall/ci/a")
	own := productName(t, env...)
	for _, fails := range []string{"", "STUB_RUN_FAILS=1"} {
		p := newPool(t)
		dir := p.checkout("FROM a\n", laneScripts(replaced))
		for _, name := range others {
			p.tag(name, "another\n")
		}
		for _, args := range []string{imageBuildLane, deployedCheckLane} {
			failing := []string{}
			if args == deployedCheckLane && fails != "" {
				failing = []string{fails}
			}
			_ = os.Remove(filepath.Join(p.node, "removed-by-a"))
			out, err := shIn(dir, p.env("a", append(slices.Clone(env), failing...)...), strings.Fields(args)...)
			if (err != nil) != (len(failing) > 0) {
				problems = append(problems, args+" "+fails+" ended with "+errText(err)+"\n"+out)
			}
			if got := p.lines("removed-by-a"); !slices.Equal(got, []string{own}) {
				problems = append(problems, args+" "+fails+" removed "+strings.Join(got, " ")+", want "+own+" alone")
			}
			got := p.tags()
			slices.Sort(got)
			if want := slices.Sorted(slices.Values(others)); !slices.Equal(got, want) {
				problems = append(problems, "after "+args+" "+fails+" the node holds "+strings.Join(got, " "))
			}
		}
	}
	return problems
}

func errText(err error) string {
	if err == nil {
		return "no error"
	}
	return err.Error()
}

func TestAnImageLaneRemovesItsOwnProductTagAndNoOther(t *testing.T) {
	for _, problem := range removalProblems(t, nil) {
		t.Error(problem)
	}
	build := readRepoFile(t, "ci", "image-build.sh")
	check := readRepoFile(t, "ci", "image-check.sh")
	for name, replaced := range map[string]map[string]string{
		"Image build that keeps its tag": {"ci/image-build.sh": replaceOnce(t, build, `docker rmi --force "$own_tag"`, "true")},
		"Deployed check that keeps its tag": {"ci/image-check.sh": replaceOnce(t, check,
			`docker rmi --force "$tag"`, "true")},
		"a lane that removes another tag": {"ci/image-check.sh": replaceOnce(t, check,
			`docker rmi --force "$tag"`, `docker rmi --force board:ci; docker rmi --force "$tag"`)},
	} {
		if len(removalProblems(t, replaced)) == 0 {
			t.Errorf("%s was not caught", name)
		}
	}
}

// Outside a Jenkins build the image stays loaded: it is what was asked for.
func TestOutsideJenkinsTheImageLanesKeepBoardCi(t *testing.T) {
	p := newPool(t)
	dir := p.checkout("FROM a\n", laneScripts(nil))
	for _, args := range []string{imageBuildLane, deployedCheckLane} {
		if out, err := shIn(dir, p.env("a"), strings.Fields(args)...); err != nil {
			t.Fatalf("%s: %v\n%s", args, err, out)
		}
	}
	if got := p.tags(); !slices.Equal(got, []string{"board:ci"}) || p.lines("removed-by-a") != nil {
		t.Errorf("the node holds %v and lost %v, want board:ci kept", got, p.lines("removed-by-a"))
	}
}

// The other image commands of a build take no tag of the node's from anyone: the
// Go proxy probe, which runs inside Deployed check, names each image it builds
// itself (so ci/image-build.sh neither takes nor removes the lane's product tag),
// and the release dry run loads none, so it removes none.
func TestTheOtherImageCommandsNameOrRemoveNoSharedImage(t *testing.T) {
	probe := strings.ReplaceAll(readRepoFile(t, "ci", "image-goproxy-check.sh"), "\\\n", " ")
	runs := 0
	for _, line := range strings.Split(probe, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") || !strings.Contains(line, "sh ci/image-build.sh") {
			continue
		}
		runs++
		if !strings.Contains(line, "BOARD_IMAGE_TAG=$tag") {
			t.Errorf("the probe builds under the build's own tag: %q", strings.TrimSpace(line))
		}
	}
	if runs == 0 {
		t.Error("ci/image-goproxy-check.sh runs ci/image-build.sh nowhere")
	}
	r := runImageOnce(t, readRepoFile(t, "ci", "release-build.sh"), readRepoFile(t, "ci", "release-check.sh"), true, "release-check.sh", "ci-results")
	if r.err != nil {
		t.Fatalf("the dry run failed: %v\n%s", r.err, r.failure())
	}
	if got := r.calls("docker "); len(got) != 0 {
		t.Errorf("the dry run called the node's docker: %q", got)
	}
}
