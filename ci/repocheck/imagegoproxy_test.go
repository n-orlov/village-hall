// imagegoproxy_test.go: the Image unit calls ci/image-build.sh directly, not through
// ci/run.sh or ci/jenkins-image.sh, so the script itself must hand the Dockerfile's Go
// stage the Go proxy that ci/deps-env.sh chose: the Jenkins site's LAN cache when it
// is healthy, upstream when it is not or none is configured. It does so as the BuildKit
// secret `goproxy`, read from the environment by name: a build arg would be kept in the
// build's metadata and in the history of the Go stage's image. Each test runs the real
// script against a stub docker that logs its arguments and the GOPROXY it was started
// with, and none of those lines may carry a cache address. What a real build keeps is
// ci/image-goproxy-check.sh's to show (ci/repocheck/goproxyscan_test.go pins its wiring).
package repocheck

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// imageGoproxyRun is one run of ci/image-build.sh: for each `docker buildx build`
// the line it was given and the GOPROXY in its environment (depsUnset when unset),
// plus everything the script printed and everything the stub logged.
type imageGoproxyRun struct {
	builds   []string
	proxies  []string
	printed  string
	allLines string
}

func runImageBuildForGoproxy(t *testing.T, env []string) imageGoproxyRun {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "ci"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"image-build.sh", "deps-env.sh", "image-name.sh"} {
		if out, err := exec.Command("cp", filepath.Join(root, "ci", f), filepath.Join(repo, "ci")).CombinedOutput(); err != nil {
			t.Fatalf("copy %s: %v\n%s", f, err, out)
		}
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "docker.log")
	stub := "#!/bin/sh\necho \"docker $* GOPROXY_SEEN=${GOPROXY-" + depsUnset + "}\" >> \"$STUB_LOG\"\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", filepath.Join(repo, "ci", "image-build.sh"), filepath.Join(repo, "out", "board-image.tar"))
	cmd.Dir = repo
	cmd.Env = append([]string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "STUB_LOG=" + log, "HOME=" + repo}, env...)
	// The stub builds nothing, so the script ends on its empty-tar check: only the
	// calls before that matter.
	out, _ := cmd.CombinedOutput()
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("stub docker saw nothing: %v\n%s", err, out)
	}
	run := imageGoproxyRun{printed: string(out), allLines: string(raw)}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "docker buildx build ") {
			continue
		}
		body, seen, _ := strings.Cut(line, " GOPROXY_SEEN=")
		run.builds = append(run.builds, body)
		run.proxies = append(run.proxies, seen)
	}
	return run
}

// assertImageGoproxy checks the builds (the two-platform OCI build, the amd64
// load and the arm64 tar): with a Go proxy chosen each passes it as the secret read from the environment
// by name, never as a build arg and never with a value, and starts with it in its
// environment; with none chosen (want is depsUnset) neither passes any secret.
func assertImageGoproxy(t *testing.T, run imageGoproxyRun, want string) {
	t.Helper()
	if len(run.builds) != 3 {
		t.Fatalf("%d buildx builds, want 3\n%s", len(run.builds), run.allLines)
	}
	for i, build := range run.builds {
		secrets := 0
		for _, f := range strings.Fields(build) {
			if f == "id=goproxy,env=GOPROXY" {
				secrets++
			}
			if strings.Contains(f, "GOPROXY=") && f != "id=goproxy,env=GOPROXY" {
				t.Errorf("build %d passes GOPROXY with a value: %s", i+1, f)
			}
		}
		if strings.Contains(build, "--build-arg GOPROXY") {
			t.Errorf("build %d passes GOPROXY as a build arg, which BuildKit keeps in its metadata: %s", i+1, build)
		}
		wantSecrets := 1
		if want == depsUnset {
			wantSecrets = 0
		}
		if secrets != wantSecrets || strings.Count(build, "--secret") != wantSecrets {
			t.Errorf("build %d passes %d goproxy secrets (%d --secret flags), want %d: %s", i+1, secrets, strings.Count(build, "--secret"), wantSecrets, build)
		}
		if run.proxies[i] != want {
			t.Errorf("build %d started with GOPROXY %q, want %q", i+1, run.proxies[i], want)
		}
	}
	// A cache address may live in the environment only: not in any docker argument, and
	// not in what the script printed (the probe line names none).
	for _, text := range []string{run.allLines, run.printed} {
		text = strings.ReplaceAll(text, "GOPROXY_SEEN="+want, "")
		if strings.Contains(text, "cache.invalid") || strings.Contains(text, "127.0.0.1") {
			t.Errorf("a cache or health address appears outside the environment: %s", text)
		}
	}
}

func TestImageBuildPassesTheHealthSelectedGoProxy(t *testing.T) {
	healthy := newHealthServer(t, http.StatusOK)
	down := newHealthServer(t, http.StatusServiceUnavailable)
	site := cacheEnv("")
	withHealth := func(url string) []string { return cacheEnv(url + "/health") }
	cases := []struct {
		name  string
		env   []string
		want  string
		line  string
		pings int // requests the health server must have seen (healthy only)
	}{
		{"a healthy cache keeps the cache first", withHealth(healthy.URL), keptAll["GOPROXY"], "deps: cache healthy", 1},
		{"an unhealthy cache goes upstream", withHealth(down.URL), upstreamOnly["GOPROXY"], "deps: cache unhealthy (503), upstream", 0},
		{"no health URL changes nothing", site, keptAll["GOPROXY"], "", 0},
		{"an unhealthy cache whose GOPROXY has no pipe leaves it unset",
			append(withHealth(down.URL), "GOPROXY=http://cache.invalid/go"), depsUnset, "deps: cache unhealthy (503), upstream", 0},
		{"a healthy cache and no GOPROXY leaves it unset",
			[]string{"DEPS_HEALTH_URL=" + healthy.URL + "/health"}, depsUnset, "deps: cache healthy", 1},
		{"a refused connection goes upstream",
			withHealth("http://127.0.0.1:1"), upstreamOnly["GOPROXY"], "deps: cache unhealthy (no answer), upstream", 0},
	}
	for _, c := range cases {
		before := healthy.count()
		run := runImageBuildForGoproxy(t, c.env)
		assertImageGoproxy(t, run, c.want)
		if c.line != "" && !strings.Contains(run.printed, c.line+"\n") {
			t.Errorf("%s: printed %q, want the line %q", c.name, run.printed, c.line)
		}
		if c.line == "" && strings.Contains(run.printed, "deps:") {
			t.Errorf("%s: probed anyway: %q", c.name, run.printed)
		}
		if c.pings > 0 && healthy.count()-before != c.pings {
			t.Errorf("%s: %d health requests, want %d", c.name, healthy.count()-before, c.pings)
		}
	}
}

// The Dockerfile's Go stage takes the proxy as a secret mount on the very RUN that
// downloads modules, declares no ARG for it (an ARG is kept in the image's history and
// the build's metadata), and the image the build keeps (the final stage) never mentions it.
func TestDockerfileGoStageTakesGoproxyAsASecretMount(t *testing.T) {
	stages := dockerfileStages(readRepoFile(t, "Dockerfile"))
	downloads := 0
	for _, st := range stages {
		for _, in := range st.instructions {
			line := strings.Join(in, " ")
			if strings.EqualFold(in[0], "ARG") && strings.Contains(line, "GOPROXY") {
				t.Errorf("a Dockerfile stage declares %q: a build arg is kept in the image history and the build metadata", line)
			}
			if strings.EqualFold(in[0], "RUN") && strings.Contains(line, "go mod download") {
				downloads++
				if !strings.Contains(line, "--mount=type=secret,id=goproxy,env=GOPROXY") {
					t.Errorf("the go mod download step does not mount the goproxy secret as GOPROXY: %s", line)
				}
			}
		}
	}
	if downloads != 1 {
		t.Errorf("%d RUN steps download modules, want 1", downloads)
	}
	final := stages[len(stages)-1]
	for _, in := range final.instructions {
		if strings.Contains(strings.Join(in, " "), "GOPROXY") {
			t.Errorf("the final image stage mentions GOPROXY: %v", in)
		}
	}
}
