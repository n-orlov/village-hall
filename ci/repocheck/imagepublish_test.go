// Publishing the CI toolchain image (R1): ci/image-publish.sh, run on a node of
// each architecture, builds and pushes that node's image when the one tag does not
// serve it yet and keeps that tag a list of both. It runs through sh against a stub
// `docker` that is a registry in files: what one run pushes, the next one reads.
package repocheck

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// publishDockerStub: a file of $STUB_REGISTRY is one ref, holding the
// architectures it serves, one a line; an architecture's image has the digest
// sha256:<arch>. `manifest inspect` of a missing ref fails as the docker CLI does.
const publishDockerStub = `#!/bin/sh
printf '%s\n' "$*" >>"$STUB_DIR/calls"
entry() { printf '%s/%s' "$STUB_REGISTRY" "$(printf %s "$1" | tr '/:' '__')"; }
case "$1 ${2-}" in
"login "*)
    cat >"$STUB_DIR/stdin"
    printf '%s\n' "${DOCKER_CONFIG-}" >"$STUB_DIR/login-config"
    exit "${STUB_LOGIN_RC:-0}"
    ;;
"build "*) printf '%s\n' "${DOCKER_CONFIG-}" >"$STUB_DIR/build-config" ;;
"push "*)
    printf '%s\n' "${DOCKER_CONFIG-}" >"$STUB_DIR/push-config"
    [ -z "${STUB_PUSH_RC:-}" ] || exit "$STUB_PUSH_RC"
    echo "${2##*-}" >"$(entry "$2")"
    ;;
"manifest inspect")
    f=$(entry "$3")
    [ -f "$f" ] || { echo "no such manifest: $3" >&2; exit 1; }
    echo '{ "manifests": ['
    while read -r a; do
        printf '   {\n      "digest": "sha256:%s",\n' "$a"
        printf '      "platform": {\n         "architecture": "%s",\n         "os": "linux"\n      }\n   },\n' "$a"
    done <"$f"
    echo '] }'
    ;;
"manifest create")
    shift 2
    list=$(entry "$1")
    shift
    : >"$STUB_DIR/created"
    for ref; do
        case $ref in
        *@sha256:*) echo "${ref##*@sha256:}" ;;
        *) cat "$(entry "$ref")" ;;
        esac >>"$STUB_DIR/created" || exit 1
    done
    printf '%s\n' "$list" >"$STUB_DIR/created-as"
    ;;
"manifest push")
    cp "$STUB_DIR/created" "$(cat "$STUB_DIR/created-as")"
    # The other architecture's node pushes its image while this list is written.
    if [ -n "${STUB_OTHER_ARRIVES:-}" ]; then
        echo "${STUB_OTHER_ARRIVES##*-}" >"$(entry "$STUB_OTHER_ARRIVES")"
    fi
    ;;
esac
exit 0
`

type registryStub struct {
	t   *testing.T
	dir string
	ref string // <registry>/board-ci:<tag>
}

func newRegistryStub(t *testing.T) registryStub {
	t.Helper()
	return registryStub{t: t, dir: t.TempDir(), ref: testRegistry + "/board-ci:" + mustTag(t, "")}
}

func (r registryStub) path(ref string) string {
	return filepath.Join(r.dir, strings.NewReplacer("/", "_", ":", "_").Replace(ref))
}

func (r registryStub) put(ref string, arches ...string) {
	writeFiles(r.t, "", map[string]string{r.path(ref): strings.Join(arches, "\n") + "\n"})
}

// served is the image the one tag serves for arch, as a list entry names it.
func (r registryStub) served(arch string) string {
	return r.ref[:strings.LastIndex(r.ref, ":")] + "@sha256:" + arch
}

// arches is what the registry serves under ref, sorted; nil when it lacks ref.
func (r registryStub) arches(ref string) []string {
	raw, err := os.ReadFile(r.path(ref))
	if err != nil {
		return nil
	}
	arches := strings.Fields(string(raw))
	slices.Sort(arches)
	return arches
}

// publish runs ci/image-publish.sh from the repository root on a node whose
// `uname -m` is machine, and returns its exit status with what it did.
func (r registryStub) publish(machine string, env ...string) (imageRun, int) {
	t := r.t
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	dir := t.TempDir()
	for name, body := range map[string]string{"docker": publishDockerStub, "uname": "#!/bin/sh\necho " + machine + "\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatalf("write the %s stub: %v", name, err)
		}
	}
	cmd := exec.Command("sh", "ci/image-publish.sh")
	cmd.Dir = root
	cmd.Env = append([]string{
		"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"STUB_DIR=" + dir,
		"STUB_REGISTRY=" + r.dir,
		"BOARD_CI_REGISTRY=" + testRegistry,
	}, env...)
	out, err := cmd.CombinedOutput()
	status := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		status = exit.ExitCode()
	} else if err != nil {
		t.Fatalf("ci/image-publish.sh: %v", err)
	}
	run := imageRun{dir: dir, out: string(out)}
	if raw, err := os.ReadFile(filepath.Join(dir, "calls")); err == nil {
		run.calls = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	}
	return run, status
}

func (r registryStub) mustPublish(machine string, env ...string) imageRun {
	r.t.Helper()
	run, status := r.publish(machine, env...)
	if status != 0 {
		r.t.Fatalf("ci/image-publish.sh on %s exited %d:\n%s", machine, status, run.out)
	}
	return run
}

// writes are the calls that build or change the registry.
func writes(run imageRun) []string {
	var writes []string
	for _, call := range run.calls {
		if !strings.HasPrefix(call, "login ") && !strings.HasPrefix(call, "manifest inspect ") {
			writes = append(writes, call)
		}
	}
	return writes
}

func assertWrites(t *testing.T, run imageRun, want ...string) {
	t.Helper()
	if got := writes(run); !slices.Equal(got, want) {
		t.Errorf("docker builds and writes:\n  %s\nwant:\n  %s\noutput:\n%s",
			strings.Join(got, "\n  "), strings.Join(want, "\n  "), run.out)
	}
}

// publishBuild is ci/jenkins-image.sh's local build, tagged for the registry.
func publishBuild(ref string) string {
	return strings.Replace(localImageBuild, "-t board-ci:local", "-t "+ref, 1)
}

var bothArches = []string{"amd64", "arm64"}

// TestImagePublishServesBothArchitecturesUnderOneTag: an amd64 node, then an
// arm64 one, each build their own image, and the hash tag ends up serving both.
func TestImagePublishServesBothArchitecturesUnderOneTag(t *testing.T) {
	r := newRegistryStub(t)
	amd, arm := r.ref+"-amd64", r.ref+"-arm64"
	assertWrites(t, r.mustPublish("x86_64"), publishBuild(amd), "push "+amd,
		"manifest create "+r.ref+" "+amd, "manifest push --purge "+r.ref)
	if got := r.arches(r.ref); !slices.Equal(got, []string{"amd64"}) {
		t.Errorf("after the amd64 node the tag serves %v", got)
	}
	assertWrites(t, r.mustPublish("aarch64"), publishBuild(arm), "push "+arm,
		"manifest create "+r.ref+" "+arm+" "+r.served("amd64"), "manifest push --purge "+r.ref)
	if got := r.arches(r.ref); !slices.Equal(got, bothArches) {
		t.Errorf("after both nodes the tag serves %v", got)
	}
}

// TestImagePublishDoesNothingWhenBothArchitecturesArePublished: no build, no
// push, on either node. The one tag alone decides: the names the images were
// pushed under may be gone from the registry.
func TestImagePublishDoesNothingWhenBothArchitecturesArePublished(t *testing.T) {
	for name, names := range map[string][]string{
		"the one tag alone": nil, "one pushed name left": {"arm64"}, "both pushed names left": bothArches,
	} {
		t.Run(name, func(t *testing.T) {
			r := newRegistryStub(t)
			r.put(r.ref, bothArches...)
			for _, arch := range names {
				r.put(r.ref+"-"+arch, arch)
			}
			for _, machine := range []string{"x86_64", "aarch64"} {
				run := r.mustPublish(machine)
				assertWrites(t, run)
				if len(run.calls) == 0 {
					t.Errorf("%s: the registry was never asked", machine)
				}
			}
		})
	}
}

// TestImagePublishBuildsOnlyTheMissingArchitecture: with one published, its own
// node builds nothing, the other one builds, and the tag keeps the first.
func TestImagePublishBuildsOnlyTheMissingArchitecture(t *testing.T) {
	for _, c := range []struct{ present, presentMachine, missing, missingMachine string }{
		{"amd64", "x86_64", "arm64", "aarch64"},
		{"arm64", "aarch64", "amd64", "x86_64"},
	} {
		for _, pushedName := range []string{"there", "gone"} {
			t.Run(c.present+" only, its pushed name "+pushedName, func(t *testing.T) {
				r := newRegistryStub(t)
				missing := r.ref + "-" + c.missing
				if pushedName == "there" {
					r.put(r.ref+"-"+c.present, c.present)
				}
				r.put(r.ref, c.present)
				assertWrites(t, r.mustPublish(c.presentMachine))
				assertWrites(t, r.mustPublish(c.missingMachine), publishBuild(missing), "push "+missing,
					"manifest create "+r.ref+" "+missing+" "+r.served(c.present), "manifest push --purge "+r.ref)
				if got := r.arches(r.ref); !slices.Equal(got, bothArches) {
					t.Errorf("the tag serves %v", got)
				}
			})
		}
	}
}

// TestImagePublishRepairsTheList: the images are there and the one tag does not
// name them all, so only the list is written.
func TestImagePublishRepairsTheList(t *testing.T) {
	for name, list := range map[string][]string{
		"no list": nil, "a list of the other alone": {"arm64"}, "a list of this one alone": {"amd64"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRegistryStub(t)
			r.put(r.ref+"-amd64", "amd64")
			r.put(r.ref+"-arm64", "arm64")
			if list != nil {
				r.put(r.ref, list...)
			}
			// What the list has it keeps by digest; what it lacks comes from the pushed name.
			from := map[string]string{"amd64": r.ref + "-amd64", "arm64": r.ref + "-arm64"}
			for _, arch := range list {
				from[arch] = r.served(arch)
			}
			assertWrites(t, r.mustPublish("x86_64"),
				"manifest create "+r.ref+" "+from["amd64"]+" "+from["arm64"], "manifest push --purge "+r.ref)
			if got := r.arches(r.ref); !slices.Equal(got, bothArches) {
				t.Errorf("the tag serves %v", got)
			}
		})
	}
	t.Run("the other node pushes while the list is written", func(t *testing.T) {
		r := newRegistryStub(t)
		amd, arm := r.ref+"-amd64", r.ref+"-arm64"
		r.mustPublish("x86_64", "STUB_OTHER_ARRIVES="+arm)
		if got := r.arches(r.ref); !slices.Equal(got, bothArches) {
			t.Errorf("the tag serves %v, with %s and %s published", got, amd, arm)
		}
	})
}

func TestImagePublishLogsInWithThePasswordOnStdin(t *testing.T) {
	const password = "not-a-real-password"
	r := newRegistryStub(t)
	node := t.TempDir()
	run := r.mustPublish("x86_64",
		"BOARD_CI_REGISTRY_USER=pusher", "BOARD_CI_REGISTRY_CREDENTIALS_ID=an-id",
		"REGISTRY_PASSWORD="+password, "DOCKER_CONFIG="+node)
	if len(run.calls) == 0 || run.calls[0] != "login registry.invalid:5000 --username pusher --password-stdin" {
		t.Fatalf("the first docker call is not the login: %q", run.calls)
	}
	if got := run.file("stdin"); got != password {
		t.Errorf("docker login read %d bytes on stdin, want the password", len(got))
	}
	if strings.Contains(run.out, password) || strings.Contains(strings.Join(run.calls, "\n"), password) {
		t.Error("the password is in the output or on a docker command line")
	}
	config := run.file("login-config")
	if config == "" || config == node || run.file("push-config") != config {
		t.Errorf("the login's docker config %q is not a temporary one the push reads", config)
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Errorf("the docker config with the login is still there: %v", err)
	}
	if got := run.file("build-config"); got != node {
		t.Errorf("the build ran with the docker config %q, want the node's own", got)
	}
}

// TestImagePublishFailsLoudly: a refused login or push is a failed publish.
func TestImagePublishFailsLoudly(t *testing.T) {
	t.Run("a refused login builds nothing", func(t *testing.T) {
		r := newRegistryStub(t)
		run, status := r.publish("x86_64", "BOARD_CI_REGISTRY_USER=pusher",
			"BOARD_CI_REGISTRY_CREDENTIALS_ID=an-id", "REGISTRY_PASSWORD=wrong", "STUB_LOGIN_RC=1")
		if status == 0 {
			t.Errorf("exit 0 after a refused login:\n%s", run.out)
		}
		assertWrites(t, run)
	})
	t.Run("a refused push lists nothing", func(t *testing.T) {
		r := newRegistryStub(t)
		run, status := r.publish("x86_64", "STUB_PUSH_RC=1")
		if status == 0 {
			t.Errorf("exit 0 after a refused push:\n%s", run.out)
		}
		assertWrites(t, run, publishBuild(r.ref+"-amd64"), "push "+r.ref+"-amd64")
	})
}

func TestImagePublishWithoutARegistryDoesNothing(t *testing.T) {
	r := newRegistryStub(t)
	run := r.mustPublish("x86_64", "BOARD_CI_REGISTRY=")
	if len(run.calls) != 0 {
		t.Errorf("docker calls with no registry: %q", run.calls)
	}
}
