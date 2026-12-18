// imagegoproxy_test.go: the Image unit calls ci/image-build.sh directly, not through
// ci/run.sh or ci/jenkins-image.sh, so the script itself must hand the Dockerfile's Go
// stage the Go proxy that ci/deps-env.sh chose: the Jenkins site's LAN cache when it
// is healthy, upstream when it is not or none is configured. Each test runs the real
// script against a stub docker that logs its arguments and the GOPROXY it was started
// with, and none of those lines may carry a cache address.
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
	for _, f := range []string{"image-build.sh", "deps-env.sh"} {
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

// assertImageGoproxy checks both builds (the two-platform OCI build and the amd64
// load): each passes GOPROXY by name, never with a value, and starts with want.
func assertImageGoproxy(t *testing.T, run imageGoproxyRun, want string) {
	t.Helper()
	if len(run.builds) != 2 {
		t.Fatalf("%d buildx builds, want 2\n%s", len(run.builds), run.allLines)
	}
	for i, build := range run.builds {
		named := false
		for _, f := range strings.Fields(build) {
			if f == "GOPROXY" {
				named = true
			}
			if strings.HasPrefix(f, "GOPROXY=") {
				t.Errorf("build %d passes GOPROXY with a value: %s", i+1, f)
			}
		}
		if !named {
			t.Errorf("build %d does not pass --build-arg GOPROXY: %s", i+1, build)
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

// The Dockerfile's Go stage consumes the argument before it downloads modules, and the
// image the build keeps (the final stage) neither declares nor sets it, so the address
// is never persisted in the image.
func TestDockerfileGoStageTakesGoproxyBeforeDownloading(t *testing.T) {
	stages := dockerfileStages(readRepoFile(t, "Dockerfile"))
	var goStage *stage
	for i := range stages {
		for _, in := range stages[i].each("RUN") {
			if strings.Contains(strings.Join(in, " "), "go mod download") {
				goStage = &stages[i]
			}
		}
	}
	if goStage == nil {
		t.Fatal("no Dockerfile stage runs go mod download")
	}
	arg, download := -1, -1
	for i, in := range goStage.instructions {
		switch {
		case strings.EqualFold(in[0], "ARG") && len(in) == 2 && in[1] == "GOPROXY":
			arg = i
		case strings.EqualFold(in[0], "RUN") && strings.Contains(strings.Join(in, " "), "go mod download"):
			download = i
		}
	}
	if arg < 0 || arg > download {
		t.Errorf("the go mod download stage declares ARG GOPROXY at %d, the download is at %d", arg, download)
	}
	final := stages[len(stages)-1]
	for _, in := range final.instructions {
		if strings.Contains(strings.Join(in, " "), "GOPROXY") {
			t.Errorf("the final image stage mentions GOPROXY: %v", in)
		}
	}
}
