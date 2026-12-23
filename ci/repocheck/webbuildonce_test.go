package repocheck

// The web UI is built once per CI build (SPEC 15.3, R9 l): the Jenkinsfile's Web UI
// unit runs ci/web-build.sh and stashes internal/webui/dist as web-dist; Suite, E2E
// and Quality unstash it, and nothing else in the Jenkinsfile builds web/. These
// tests pin the Jenkinsfile's wiring (a doctored Jenkinsfile in which Suite, E2E or
// Quality lacks the stash dependency is caught) and run the real ci/web-build.sh
// against a stub npm. The Image build lane's image embeds the same build rather than
// building the UI in the Dockerfile: webbuildimage_test.go pins that path, and
// TestWebUIIsBuiltOnceAndStashedForSuiteE2EAndQuality below runs it too.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// webBuildOnceProblems: one Web UI unit that runs ci/web-build.sh and stashes
// web-dist, shards and an Image build lane that wait for it and unstash it, a
// Release dry run lane that unstashes it, Quality that unstashes it, and no npm build anywhere else in the Jenkinsfile's code.
func webBuildOnceProblems(jf string) []string {
	var problems []string
	core, _ := jenkinsStage(jf, "Core")
	code := strings.Join(jenkinsfileLines(jf), "\n")
	if n := strings.Count(code, "ci/web-build.sh"); n != 1 {
		problems = append(problems, fmt.Sprintf("the Jenkinsfile runs ci/web-build.sh %d times, want once", n))
	}
	for _, build := range []string{"npm run build", "vite build"} {
		if strings.Contains(code, build) {
			problems = append(problems, "the Jenkinsfile builds the web UI itself ("+build+") instead of through the Web UI unit")
		}
	}
	web, ok := webUnitDecl(jf)
	switch {
	case !ok:
		problems = append(problems, "Core has no Web UI unit")
	default:
		if !strings.Contains(web, "ci/run.sh ci/web-build.sh") {
			problems = append(problems, "the Web UI unit does not run ci/web-build.sh")
		}
		if !strings.Contains(web, "stash name: 'web-dist', includes: 'internal/webui/dist/**'") {
			problems = append(problems, "the Web UI unit does not stash internal/webui/dist as web-dist")
		}
		if !strings.Contains(web, "signal: 'Web UI'") {
			problems = append(problems, "the Web UI unit raises no signal for the units that wait for it")
		}
	}
	image, _ := coreUnitDecl(lanesBody(jf), "Image build")
	// The dry run waits for Image build (imagelanes_test.go), which waited for
	// the web build, so the stash is there when it unstashes it.
	if dry, _ := coreUnitDecl(lanesBody(jf), "Release dry run"); !strings.Contains(dry, "needs: ['web-dist', 'image']") {
		problems = append(problems, "Release dry run does not unstash web-dist")
	}
	for name, decl := range map[string]string{
		"a shard":     functionBody(jf, "Map shardUnit(Map shard, List pinned) {"),
		"Image build": image,
	} {
		if !strings.Contains(decl, "after: 'Web UI'") {
			problems = append(problems, name+" does not wait for the Web UI unit")
		}
		if !strings.Contains(decl, "needs: ['web-dist']") {
			problems = append(problems, name+" does not unstash web-dist")
		}
	}
	if !strings.Contains(functionBody(jf, "Map secondUnit(Map u, String node) {"), "needs: ['web-dist', 'select-' + id]") {
		problems = append(problems, "a second opinion does not unstash web-dist")
	}
	quality := functionBodyFrom(core, "runUnit([name: 'Quality'")
	if !strings.Contains(quality, "'web-dist'") {
		problems = append(problems, "Quality does not unstash web-dist")
	}
	// internal/server's UI tests fail without the real build, so the extended
	// lane's units (the three Stability runs, every Mutation unit) get it too.
	if !strings.Contains(functionBody(jf, "Map stabilityUnit(int i, String settings) {"), "kind: 'stability', label: poolLabel(), needs: ['web-dist'],") {
		problems = append(problems, "the Stability units do not unstash web-dist")
	}
	if !strings.Contains(functionBody(jf, "Map mutationUnit(Map m, String lanes, String share, boolean diff) {"), "kind: 'mutation', label: stryker ? amd64Label() : poolLabel(),\n          needs: ['web-dist'],") {
		problems = append(problems, "the mutation units do not unstash web-dist")
	}
	branch := functionBody(jf, "def unitMarkingStage(Map u) {")
	if !strings.Contains(branch, "waitForSignal(u.after)\n") ||
		!strings.Contains(functionBody(jf, "def waitForSignal(String unit) {"), "waitUntil(initialRecurrencePeriod: 5000) { signals[unit] == true }") ||
		!strings.Contains(branch, "if (results[u.after] != 'pass') {") {
		problems = append(problems, "unitBranch does not hold a unit back until the unit it runs after passed")
	}
	return problems
}

// functionBodyFrom returns the first line of text at sig, to the end of that line.
func functionBodyFrom(text, sig string) string {
	i := strings.Index(text, sig)
	if i < 0 {
		return ""
	}
	line, _, _ := strings.Cut(text[i:], "\n")
	return line
}

func TestWebUIIsBuiltOnceAndStashedForShardsImageAndQuality(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	// The image path: with the Web UI unit's output present the Image build lane's
	// ci/image-build.sh gives both builds the output, and neither runs a UI build.
	for _, p := range imageWebBuildProblems(t, readRepoFile(t, "Dockerfile"), readRepoFile(t, "ci", "image-build.sh")) {
		t.Error(p)
	}
	expectProblems(t, jf, webBuildOnceProblems, map[string]string{
		"a shard that does not unstash the web build": replaceOnce(t, jf,
			"Map u = [name: id, kind: 'shard', label: label, after: 'Web UI', needs: ['web-dist'],", "Map u = [name: id, kind: 'shard', label: label, after: 'Web UI',"),
		"a shard that does not wait for the web build": replaceOnce(t, jf,
			"Map u = [name: id, kind: 'shard', label: label, after: 'Web UI', needs: ['web-dist'],", "Map u = [name: id, kind: 'shard', label: label, needs: ['web-dist'],"),
		"an Image build that does not unstash the web build": replaceOnce(t, jf,
			"name: 'Image build', minutes: 30, cpus: 1, after: 'Web UI', needs: ['web-dist'],", "name: 'Image build', minutes: 30, cpus: 1, after: 'Web UI',"),
		"an Image build that does not wait for the web build": replaceOnce(t, jf,
			"name: 'Image build', minutes: 30, cpus: 1, after: 'Web UI', needs: ['web-dist'],", "name: 'Image build', minutes: 30, cpus: 1, needs: ['web-dist'],"),
		"a dry run that does not unstash the web build": replaceOnce(t, jf,
			"needs: ['web-dist', 'image'],", "needs: ['image'],"),
		"a Quality that does not unstash the web build": replaceOnce(t, jf,
			"needs: stashedUnits['Web UI'] ? ['web-dist'] : [], prepare: { unstashResults(mapped) },", "needs: [], prepare: { unstashResults(mapped) },"),
		"a Stability that does not unstash the web build": replaceOnce(t, jf,
			"kind: 'stability', label: poolLabel(), needs: ['web-dist'],", "kind: 'stability', label: poolLabel(),"),
		"a mutation unit that does not unstash the web build": replaceOnce(t, jf,
			"needs: ['web-dist'],\n          body: { unitSh(script: (diff", "body: { unitSh(script: (diff"),
		"a Web UI unit that stashes nothing": replaceOnce(t, jf,
			"stash name: 'web-dist', includes: 'internal/webui/dist/**'", "stash name: 'web-dist', includes: 'nothing/**'"),
		"a second build in a shard": replaceOnce(t, jf,
			"unitSh(script: 'ci/shard.sh ' + u.name)",
			"unitSh(script: 'cd web && npm run build && ci/shard.sh ' + u.name)"),
		"a second opinion that does not unstash the web build": replaceOnce(t, jf,
			"needs: ['web-dist', 'select-' + id]", "needs: ['select-' + id]"),
		"a second ci/web-build.sh in Vitest": replaceOnce(t, jf,
			"'ci/shard.sh vitest'", "'ci/web-build.sh && ci/shard.sh vitest'"),
	})
}

const webBuildStubNpm = `#!/bin/sh
echo "npm $(basename "$PWD") $*" >> "$STUB_LOG"
case "$*" in
*"run build"*)
	[ -n "${STUB_BUILD_FAIL:-}" ] && exit 1
	[ -n "${STUB_BUILD_NOTHING:-}" ] && exit 0
	mkdir -p ../internal/webui/dist
	echo '<html></html>' > ../internal/webui/dist/index.html
	;;
esac
`

func runWebBuild(t *testing.T, env ...string) (dir, calls string, err error) {
	t.Helper()
	dir = t.TempDir()
	for rel, body := range map[string]string{
		"bin/npm":                      webBuildStubNpm,
		"ci/web-build.sh":              readRepoFile(t, "ci", "web-build.sh"),
		"web/package.json":             "{}\n",
		"internal/webui/dist/.gitkeep": "",
	} {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasPrefix(rel, "bin/") || strings.HasPrefix(rel, "ci/") {
			mode = 0o755
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(dir, "calls.log")
	cmd := exec.Command("sh", filepath.Join(dir, "ci", "web-build.sh"))
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=" + filepath.Join(dir, "bin") + ":" + os.Getenv("PATH"), "HOME=" + dir, "STUB_LOG=" + log}, env...)
	out, err := cmd.CombinedOutput()
	t.Logf("ci/web-build.sh output:\n%s", out)
	raw, _ := os.ReadFile(log)
	return dir, string(raw), err
}

// ci/web-build.sh builds once and leaves the marker beside the build.
func TestWebBuildScriptBuildsOnceAndMarksTheBuild(t *testing.T) {
	dir, calls, err := runWebBuild(t)
	if err != nil {
		t.Fatalf("ci/web-build.sh failed: %v", err)
	}
	if n := strings.Count(calls, "npm web run build"); n != 1 {
		t.Errorf("npm run build ran %d times, want once: %q", n, calls)
	}
	if !strings.Contains(calls, "npm web ci") {
		t.Errorf("npm ci did not run before the build: %q", calls)
	}
	for _, f := range []string{"index.html", ".ci-stashed-build"} {
		if _, err := os.Stat(filepath.Join(dir, "internal", "webui", "dist", f)); err != nil {
			t.Errorf("dist/%s was not left: %v", f, err)
		}
	}
}

// A failed build, or one that wrote no index.html, leaves no marker, so nothing
// downstream takes it for a build to reuse.
func TestWebBuildScriptLeavesNoMarkerOnAFailedBuild(t *testing.T) {
	for name, env := range map[string]string{"a failing build": "STUB_BUILD_FAIL=1", "a build that wrote nothing": "STUB_BUILD_NOTHING=1"} {
		dir, _, err := runWebBuild(t, env)
		if err == nil {
			t.Errorf("%s: ci/web-build.sh exited 0", name)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "internal", "webui", "dist", ".ci-stashed-build")); statErr == nil {
			t.Errorf("%s: the marker was written", name)
		}
	}
}

// The Release dry run lane unstashes the web build: with
// the build's marker beside it ci/release-build.sh runs no npm build, and a real
// release (no marker) builds the UI once.
func TestReleaseBuildRunsNoWebBuildWhenTheStashedBuildIsPresent(t *testing.T) {
	build, check := readRepoFile(t, "ci", "release-build.sh"), readRepoFile(t, "ci", "release-check.sh")
	builds := func(r *imageOnceRun) int {
		n := 0
		for _, c := range r.calls("npm ") {
			if strings.Contains(c, "run build") {
				n++
			}
		}
		return n
	}
	with := runImageOnceWeb(t, true, build, check, true, "release-check.sh", "ci-results")
	if with.err != nil {
		t.Fatalf("the dry run failed: %v\n%s", with.err, with.failure())
	}
	if n := builds(with); n != 0 {
		t.Errorf("the dry run ran %d web build(s) with the stashed build present", n)
	}
	without := runImageOnceWeb(t, false, build, check, false, "release-build.sh", dryRunVersion, "out")
	if without.err != nil {
		t.Fatalf("the release build failed: %v\n%s", without.err, without.failure())
	}
	if n := builds(without); n != 1 {
		t.Errorf("a release with no stashed build ran %d web builds, want one", n)
	}
	always := replaceOnce(t, build, "if [ -f internal/webui/dist/.ci-stashed-build ]", "if false")
	if r := runImageOnceWeb(t, true, always, check, true, "release-check.sh", "ci-results"); builds(r) == 0 {
		t.Error("a release-build.sh that always builds the UI was not caught")
	}
}
