// The CI toolchain image (R1): ci/image-tag.sh names it by a hash of its inputs,
// and ci/jenkins-image.sh pulls that tag from the site's registry, or builds the
// image on the node when there is no registry or the pull fails. The scripts are
// run through sh, the image one against a stub `docker` first on PATH; every
// registry address here is made up.
package repocheck

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// imageTag runs ci/image-tag.sh on a build context directory ("" for the
// script's own default, ci/).
func imageTag(t *testing.T, context string) (string, error) {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	args := []string{filepath.Join(root, "ci", "image-tag.sh")}
	if context != "" {
		args = append(args, context)
	}
	cmd := exec.Command("sh", args...)
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if len(out) != 0 {
			t.Errorf("a failed image-tag.sh printed %q: a caller could take it for a tag", out)
		}
		return "", fmt.Errorf("%w: %s", err, &stderr)
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

var tagRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

func mustTag(t *testing.T, context string) string {
	t.Helper()
	tag, err := imageTag(t, context)
	if err != nil {
		t.Fatalf("image-tag.sh %s: %v", context, err)
	}
	if !tagRE.MatchString(tag) {
		t.Fatalf("image-tag.sh %s printed %q, want one 32-digit hash", context, tag)
	}
	return tag
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestImageTagFollowsTheDockerfileAndWhatItCopies: the tag changes when the
// Dockerfile or a file it takes from its context changes, and only then.
func TestImageTagFollowsTheDockerfileAndWhatItCopies(t *testing.T) {
	dockerfile := `FROM base AS tools
# COPY commented.sh /nowhere
COPY --from=tools /out/tool /usr/local/bin/
COPY --chmod=755 entry.sh /usr/local/bin/entry
copy first.txt \
    /second.txt /etc/ci/
ADD conf /etc/conf
`
	base := map[string]string{
		"Dockerfile": dockerfile, "entry.sh": "a", "first.txt": "b", "second.txt": "c",
		"conf/one": "d", "conf/deep/.two": "e",
		"other.sh": "not copied", "commented.sh": "not copied", "tool": "not from the context",
	}
	tagWith := func(change map[string]string) string {
		dir := t.TempDir()
		writeFiles(t, dir, base)
		writeFiles(t, dir, change)
		return mustTag(t, dir)
	}
	want := tagWith(nil)
	if got := tagWith(nil); got != want {
		t.Errorf("the same inputs in another directory gave %s, then %s", want, got)
	}
	for name, change := range map[string]map[string]string{
		"the Dockerfile":                {"Dockerfile": dockerfile + "RUN true\n"},
		"a copied file":                 {"entry.sh": "changed"},
		"a source on a continued line":  {"first.txt": "changed"},
		"a source with a leading slash": {"second.txt": "changed"},
		"a file of a copied directory":  {"conf/deep/.two": "changed"},
		"a new file in that directory":  {"conf/three": "new"},
		"an ignore file":                {".dockerignore": "conf/three\n"},
	} {
		if got := tagWith(change); got == want {
			t.Errorf("changing %s did not change the tag", name)
		}
	}
	for name, change := range map[string]map[string]string{
		"a file the Dockerfile does not copy": {"other.sh": "changed"},
		"a file named in a comment":           {"commented.sh": "changed"},
		"a name a COPY --from takes":          {"tool": "changed"},
		"a new file beside them":              {"new.sh": "new"},
	} {
		if got := tagWith(change); got != want {
			t.Errorf("changing %s changed the tag", name)
		}
	}

	dir := t.TempDir()
	writeFiles(t, dir, base)
	if err := os.Chmod(filepath.Join(dir, "entry.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if mustTag(t, dir) == want {
		t.Error("making a copied file executable did not change the tag")
	}
}

// TestImageTagOfTheRealContext: the default context is ci/, whose Dockerfile
// decides the tag and whose other files do not.
func TestImageTagOfTheRealContext(t *testing.T) {
	dockerfile := readRepoFile(t, "ci", "Dockerfile")
	want := mustTag(t, "")
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	if got := mustTag(t, filepath.Join(root, "ci")); got != want {
		t.Errorf("image-tag.sh ci = %s, with no argument %s", got, want)
	}
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"Dockerfile": dockerfile, "lint.sh": "one"})
	if got := mustTag(t, dir); got != want {
		t.Errorf("the Dockerfile alone beside another file = %s, ci/ = %s", got, want)
	}
	writeFiles(t, dir, map[string]string{"lint.sh": "two"})
	if got := mustTag(t, dir); got != want {
		t.Error("another file under ci/ changed the tag")
	}
	writeFiles(t, dir, map[string]string{"Dockerfile": dockerfile + "\nRUN true\n"})
	if got := mustTag(t, dir); got == want {
		t.Error("a changed ci/Dockerfile kept the tag")
	}
}

// TestImageTagRefusesASourceItCannotHash: an input is never left out silently.
func TestImageTagRefusesASourceItCannotHash(t *testing.T) {
	for _, line := range []string{
		"COPY *.sh /bin/", "COPY file? /bin/", "COPY $SRC /bin/", `COPY ["a b", "/bin/"]`,
		"COPY <<EOF /bin/x", "ADD https://example.invalid/x /x", "COPY missing /x", "COPY alone",
	} {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{"Dockerfile": "FROM base\n" + line + "\n", "a.sh": "a"})
		if tag, err := imageTag(t, dir); err == nil {
			t.Errorf("%q: image-tag.sh printed %s, want an error", line, tag)
		}
	}
}

const imageDockerStub = `#!/bin/sh
printf '%s\n' "$*" >>"$STUB_DIR/calls"
case $1 in
login)
    cat >"$STUB_DIR/stdin"
    printf '%s\n' "${DOCKER_CONFIG-}" >"$STUB_DIR/login-config"
    exit "${STUB_LOGIN_RC:-0}"
    ;;
pull)
    printf '%s\n' "${DOCKER_CONFIG-}" >"$STUB_DIR/pull-config"
    cat "$DOCKER_CONFIG/config.json" >"$STUB_DIR/pull-config.json"
    printf '%s\n' "${DOCKER_AUTH_CONFIG-unset}" >"$STUB_DIR/pull-auth-env"
    if [ -n "${STUB_PULL_ERROR:-}" ]; then
        echo "$STUB_PULL_ERROR" >&2
        exit 1
    fi
    ;;
tag) printf '%s\n' "${DOCKER_CONFIG-}" >"$STUB_DIR/tag-config" ;;
build) printf '%s\n' "${DOCKER_CONFIG-}" >"$STUB_DIR/build-config" ;;
run) printf '%s\n' "$(id -u):$(id -g)" ;;
esac
exit 0
`

type imageRun struct {
	calls []string // each docker call's argv, joined by spaces
	dir   string
	out   string
}

func (r imageRun) file(name string) string {
	raw, _ := os.ReadFile(filepath.Join(r.dir, name))
	return strings.TrimSuffix(string(raw), "\n")
}

// jenkinsImage runs ci/jenkins-image.sh from the repository root, as a unit does,
// on a node whose `uname -m` is machine.
func jenkinsImage(t *testing.T, machine string, env []string, stubs map[string]string) imageRun {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	dir := t.TempDir()
	all := map[string]string{"docker": imageDockerStub, "uname": "#!/bin/sh\necho " + machine + "\n"}
	for name, body := range stubs {
		all[name] = body
	}
	for name, body := range all {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatalf("write the %s stub: %v", name, err)
		}
	}
	cmd := exec.Command("sh", "ci/jenkins-image.sh")
	cmd.Dir = root
	cmd.Env = append([]string{
		"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"STUB_DIR=" + dir,
		"BOARD_CI_CACHE_VOLUME=cache",
	}, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ci/jenkins-image.sh exited with %v:\n%s", err, out)
	}
	run := imageRun{dir: dir, out: string(out)}
	raw, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatalf("the stub docker was never called:\n%s", out)
	}
	run.calls = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	return run
}

const (
	localImageBuild = "build --build-arg GOPROXY --build-arg npm_config_registry " +
		"--build-arg npm_config_fetch_timeout --build-arg npm_config_fetch_retries " +
		"-t board-ci:local -f ci/Dockerfile ci"
	testRegistry = "registry.invalid:5000/ci"
)

// afterImage is what follows the image, built or pulled: the cache volume.
var afterImage = []string{
	"volume inspect cache",
	"run --rm --user 0 --entrypoint stat --mount type=volume,src=cache,dst=/go-cache board-ci:local -c %u:%g /go-cache",
}

func assertCalls(t *testing.T, run imageRun, want ...string) {
	t.Helper()
	want = append(want, afterImage...)
	if !slices.Equal(run.calls, want) {
		t.Errorf("docker calls:\n  %s\nwant:\n  %s\noutput:\n%s",
			strings.Join(run.calls, "\n  "), strings.Join(want, "\n  "), run.out)
	}
}

func TestJenkinsImagePullsItsArchitecturesTagAndBuildsNothing(t *testing.T) {
	tag := mustTag(t, "")
	for machine, arch := range map[string]string{"x86_64": "amd64", "aarch64": "arm64"} {
		run := jenkinsImage(t, machine, []string{"BOARD_CI_REGISTRY=" + testRegistry + "/"}, nil)
		ref := testRegistry + "/board-ci:" + tag
		assertCalls(t, run, "pull --platform linux/"+arch+" "+ref, "tag "+ref+" board-ci:local")
	}
}

func TestJenkinsImageLogsInWithThePasswordOnStdin(t *testing.T) {
	const password = "not-a-real-password"
	run := jenkinsImage(t, "x86_64", []string{
		"BOARD_CI_REGISTRY=" + testRegistry,
		"BOARD_CI_REGISTRY_USER=puller",
		"BOARD_CI_REGISTRY_CREDENTIALS_ID=an-id",
		"REGISTRY_PASSWORD=" + password,
	}, nil)
	ref := testRegistry + "/board-ci:" + mustTag(t, "")
	assertCalls(t, run, "login registry.invalid:5000 --username puller --password-stdin",
		"pull --platform linux/amd64 "+ref, "tag "+ref+" board-ci:local")
	if got := run.file("stdin"); got != password {
		t.Errorf("docker login read %d bytes on stdin, want the password", len(got))
	}
	if strings.Contains(run.out, password) || strings.Contains(strings.Join(run.calls, "\n"), password) {
		t.Error("the password is in the output or on a docker command line")
	}
	config := run.file("login-config")
	if config == "" || run.file("pull-config") != config {
		t.Errorf("the login's docker config %q is not a temporary one the pull reads", config)
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Errorf("the docker config with the login is still there: %v", err)
	}
}

// TestJenkinsImageNeverUsesALoginOfTheNode: without both login settings the pull
// is anonymous, whatever login the node or its environment holds.
func TestJenkinsImageNeverUsesALoginOfTheNode(t *testing.T) {
	const nodeLogin = `{"auths":{"registry.invalid:5000":{"auth":"bm9kZTpub2Rl"}}}`
	ref := testRegistry + "/board-ci:" + mustTag(t, "")
	for name, settings := range map[string][]string{
		"neither setting":       nil,
		"no credential ID":      {"BOARD_CI_REGISTRY_USER=puller"},
		"no user":               {"BOARD_CI_REGISTRY_CREDENTIALS_ID=an-id"},
		"both settings, log in": {"BOARD_CI_REGISTRY_USER=puller", "BOARD_CI_REGISTRY_CREDENTIALS_ID=an-id"},
	} {
		t.Run(name, func(t *testing.T) {
			node := t.TempDir()
			writeFiles(t, node, map[string]string{"config.json": nodeLogin})
			run := jenkinsImage(t, "x86_64", append([]string{
				"BOARD_CI_REGISTRY=" + testRegistry,
				"REGISTRY_PASSWORD=from-the-environment",
				"DOCKER_CONFIG=" + node,
				"DOCKER_AUTH_CONFIG=" + nodeLogin,
			}, settings...), nil)
			want := []string{"pull --platform linux/amd64 " + ref, "tag " + ref + " board-ci:local"}
			if len(settings) == 2 {
				want = append([]string{"login registry.invalid:5000 --username puller --password-stdin"}, want...)
			}
			assertCalls(t, run, want...)
			config := run.file("pull-config")
			if config == "" || config == node {
				t.Errorf("the pull read the node's docker config %q", config)
			}
			if _, err := os.Stat(config); !os.IsNotExist(err) {
				t.Errorf("the pull's docker config is still there: %v", err)
			}
			// An entry without a login: a config with no entry makes the docker CLI
			// look for a keychain helper on the node.
			if got := run.file("pull-config.json"); got != `{"auths":{"none.invalid":{}}}` {
				t.Errorf("the pull's docker config holds %s", got)
			}
			if got := run.file("pull-auth-env"); got != "unset" {
				t.Errorf("the pull saw DOCKER_AUTH_CONFIG=%s", got)
			}
			if got := run.file("tag-config"); got != node {
				t.Errorf("docker tag ran in the config %q, want the node's own", got)
			}
			if raw, err := os.ReadFile(filepath.Join(node, "config.json")); err != nil || string(raw) != nodeLogin {
				t.Errorf("the node's own docker config changed: %s, %v", raw, err)
			}
		})
	}
}

func TestJenkinsImageFallsBackToTheLocalBuild(t *testing.T) {
	tag := mustTag(t, "")
	pull := "pull --platform linux/amd64 " + testRegistry + "/board-ci:" + tag
	registry := "BOARD_CI_REGISTRY=" + testRegistry
	for name, message := range map[string]string{
		"no answer":   `Error response from daemon: Get "https://registry.invalid:5000/v2/": context deadline exceeded`,
		"missing tag": "Error response from daemon: manifest unknown",
	} {
		t.Run(name, func(t *testing.T) {
			run := jenkinsImage(t, "x86_64", []string{registry, "STUB_PULL_ERROR=" + message}, nil)
			assertCalls(t, run, pull, localImageBuild)
		})
	}
	t.Run("a pull that hangs is cut", func(t *testing.T) {
		// The stub stands for timeout(1) giving up on the pull: status 124.
		timeout := "#!/bin/sh\necho \"$1\" >>\"$STUB_DIR/bounds\"\nexit 124\n"
		run := jenkinsImage(t, "x86_64", []string{registry}, map[string]string{"timeout": timeout})
		assertCalls(t, run, localImageBuild)
		if got := run.file("bounds"); got != "600" {
			t.Errorf("the pull ran under timeout %q, want 600", got)
		}
	})
	t.Run("a refused login", func(t *testing.T) {
		run := jenkinsImage(t, "x86_64", []string{
			registry, "BOARD_CI_REGISTRY_USER=puller", "BOARD_CI_REGISTRY_CREDENTIALS_ID=an-id",
			"REGISTRY_PASSWORD=wrong", "STUB_LOGIN_RC=1",
		}, nil)
		assertCalls(t, run, "login registry.invalid:5000 --username puller --password-stdin", localImageBuild)
		if got := run.file("build-config"); got != "" {
			t.Errorf("the local build ran with the login's docker config %q", got)
		}
	})
	t.Run("an architecture with no published image", func(t *testing.T) {
		assertCalls(t, jenkinsImage(t, "riscv64", []string{registry}, nil), localImageBuild)
	})
}

// TestJenkinsImageWithoutARegistryBuildsAsBefore: no setting, no pull and no
// login, whatever else is set.
func TestJenkinsImageWithoutARegistryBuildsAsBefore(t *testing.T) {
	for _, env := range [][]string{
		nil,
		{"BOARD_CI_REGISTRY=", "BOARD_CI_REGISTRY_USER=puller", "REGISTRY_PASSWORD=unused"},
	} {
		run := jenkinsImage(t, "aarch64", env, nil)
		assertCalls(t, run, localImageBuild)
		if strings.Contains(run.out, "registry") {
			t.Errorf("a build with no registry speaks of one:\n%s", run.out)
		}
	}
}

// ciImageProblems: every unit gets its image through ciImage(), which runs the
// image script alone with the registry's password bound;
// withRegistryPassword() takes the credential's ID from the site's setting.
func ciImageProblems(jf string) []string {
	var problems []string
	bodies := map[string][]string{
		"def ciImage()": {"int rc = 0\n  withRegistryPassword { rc = sh(returnStatus: true, script: 'ci/jenkins-image.sh') }\n  return rc"},
		"def withRegistryPassword(Closure body)": {
			`script: 'printf %s "${BOARD_CI_REGISTRY:+${BOARD_CI_REGISTRY_CREDENTIALS_ID:-}}"'`,
			"withCredentials([string(credentialsId: id, variable: 'REGISTRY_PASSWORD')]) {\n      body()\n    }",
			"} else {\n    body()",
		},
	}
	for sig, wants := range bodies {
		body, ok := groovyFunction(jf, sig)
		if !ok {
			return []string{"there is no " + sig}
		}
		for _, want := range wants {
			if !strings.Contains(body, want) {
				problems = append(problems, sig+" lacks "+want)
			}
		}
	}
	if !strings.Contains(jf, "rc = ciImage()\n        if (rc != 0) {\n          a.status = \"${rc}\"") {
		problems = append(problems, "a unit does not get its image from ciImage()")
	}
	if strings.Count(jf, "script: 'ci/jenkins-image.sh'") != 1 {
		problems = append(problems, "ci/jenkins-image.sh runs outside ciImage()")
	}
	return problems
}

func TestJenkinsfileTakesTheRegistryFromTheSitesSettings(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, ciImageProblems, map[string]string{
		"a literal credential":    replaceOnce(t, jf, "credentialsId: id, variable: 'REGISTRY_PASSWORD'", "credentialsId: 'some-credential', variable: 'REGISTRY_PASSWORD'"),
		"a unit that goes around": replaceOnce(t, jf, "rc = ciImage()", "rc = sh(returnStatus: true, script: 'ci/jenkins-image.sh')"),
	})
	docs := readRepoFile(t, "docs", "ci.md")
	for _, setting := range []string{"BOARD_CI_REGISTRY", "BOARD_CI_REGISTRY_USER", "BOARD_CI_REGISTRY_CREDENTIALS_ID"} {
		if !strings.Contains(docs, "| `"+setting+"` |") {
			t.Errorf("docs/ci.md does not name the setting %s", setting)
		}
	}
}
