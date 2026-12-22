// depsenv_test.go sources ci/deps-env.sh (the once-per-call health probe of the LAN
// dependency cache) through sh against a loopback server and reads back the five
// variables it may change plus the one line it prints. No address in this file is
// anything but loopback: the real cache's address only ever comes from the environment.
package repocheck

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// depsVars are the five values the script may change, in the order the probe prints them.
var depsVars = []string{
	"GOPROXY", "npm_config_registry", "COREPACK_NPM_REGISTRY",
	"DEPS_TRIVY_DB_REPOSITORY", "DEPS_TRIVY_JAVA_DB_REPOSITORY",
}

const depsUnset = "<unset>"

// depsEnvRun is one sourcing of ci/deps-env.sh.
type depsEnvRun struct {
	values  map[string]string // each of depsVars afterwards, depsUnset when unset
	printed string            // everything the script wrote to stderr
	stdout  string            // everything the script wrote to stdout
	elapsed time.Duration
}

// sourceDepsEnv runs `. ci/deps-env.sh` in a fresh sh whose environment is exactly
// env (plus PATH), then prints the five variables to stdout.
func sourceDepsEnv(t *testing.T, env []string) depsEnvRun {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	var report strings.Builder
	report.WriteString(`set -eu; . "$1"; printf '=====\n';`)
	for _, name := range depsVars {
		report.WriteString(` printf '` + name + `=%s\n' "${` + name + `-` + depsUnset + `}";`)
	}
	cmd := exec.Command("sh", "-c", report.String(), "sh", filepath.Join(root, "ci", "deps-env.sh"))
	cmd.Dir = t.TempDir()
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	if err := cmd.Run(); err != nil {
		t.Fatalf("sourcing ci/deps-env.sh failed: %v\nstdout: %s\nstderr: %s", err, &stdout, &stderr)
	}
	run := depsEnvRun{values: map[string]string{}, printed: stderr.String(), stdout: stdout.String(), elapsed: time.Since(start)}
	_, report2, _ := strings.Cut(run.stdout, "=====\n")
	for _, line := range strings.Split(strings.TrimSuffix(report2, "\n"), "\n") {
		name, value, _ := strings.Cut(line, "=")
		run.values[name] = value
	}
	return run
}

// cacheEnv is the environment the Jenkins site provides, aimed at healthURL.
func cacheEnv(healthURL string) []string {
	env := []string{
		"GOPROXY=http://cache.invalid/go|https://upstream.invalid/go,direct",
		"npm_config_registry=http://cache.invalid/npm",
		"COREPACK_NPM_REGISTRY=http://cache.invalid/npm",
		"DEPS_TRIVY_DB_REPOSITORY=cache.invalid/trivy-db",
		"DEPS_TRIVY_JAVA_DB_REPOSITORY=cache.invalid/trivy-java-db",
	}
	if healthURL != "" {
		env = append(env, "DEPS_HEALTH_URL="+healthURL)
	}
	return env
}

// healthServer answers every request with status and counts the requests.
type healthServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests int
}

func newHealthServer(t *testing.T, status int) *healthServer {
	t.Helper()
	s := &healthServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		s.requests++
		s.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *healthServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

// assertDepsRun checks every one of the five values and the printed line exactly.
func assertDepsRun(t *testing.T, run depsEnvRun, want map[string]string, line string) {
	t.Helper()
	for _, name := range depsVars {
		if run.values[name] != want[name] {
			t.Errorf("%s = %q, want %q", name, run.values[name], want[name])
		}
	}
	wantPrinted := ""
	if line != "" {
		wantPrinted = line + "\n"
	}
	if run.printed != wantPrinted {
		t.Errorf("printed %q, want %q", run.printed, wantPrinted)
	}
}

// keptAll is the five values of cacheEnv, as the script leaves them when it keeps the cache.
var keptAll = map[string]string{
	"GOPROXY":                       "http://cache.invalid/go|https://upstream.invalid/go,direct",
	"npm_config_registry":           "http://cache.invalid/npm",
	"COREPACK_NPM_REGISTRY":         "http://cache.invalid/npm",
	"DEPS_TRIVY_DB_REPOSITORY":      "cache.invalid/trivy-db",
	"DEPS_TRIVY_JAVA_DB_REPOSITORY": "cache.invalid/trivy-java-db",
}

// upstreamOnly is the five values after the fallback: the cache's four variables are
// unset and GOPROXY keeps only the part after its first '|'.
var upstreamOnly = map[string]string{
	"GOPROXY":                       "https://upstream.invalid/go,direct",
	"npm_config_registry":           depsUnset,
	"COREPACK_NPM_REGISTRY":         depsUnset,
	"DEPS_TRIVY_DB_REPOSITORY":      depsUnset,
	"DEPS_TRIVY_JAVA_DB_REPOSITORY": depsUnset,
}

func TestDepsEnvHealthyCacheKeepsEveryVariable(t *testing.T) {
	s := newHealthServer(t, http.StatusOK)
	run := sourceDepsEnv(t, cacheEnv(s.URL+"/health"))
	assertDepsRun(t, run, keptAll, "deps: cache healthy")
	if got := s.count(); got != 1 {
		t.Errorf("health probes = %d, want exactly 1", got)
	}
}

func TestDepsEnvUnhealthyAnswerFallsBackToUpstream(t *testing.T) {
	s := newHealthServer(t, http.StatusServiceUnavailable)
	run := sourceDepsEnv(t, cacheEnv(s.URL+"/health"))
	assertDepsRun(t, run, upstreamOnly, "deps: cache unhealthy (503), upstream")
	if got := s.count(); got != 1 {
		t.Errorf("health probes = %d, want exactly 1", got)
	}
}

func TestDepsEnvAServerThatNeverAnswersFallsBackWithinSixSeconds(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var mu sync.Mutex
	var held []net.Conn
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c) // accepted, read from never, answered never
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			_ = c.Close()
		}
	})
	run := sourceDepsEnv(t, cacheEnv("http://"+l.Addr().String()+"/health"))
	assertDepsRun(t, run, upstreamOnly, `deps: cache unhealthy (no answer), upstream`)
	if run.elapsed >= 6*time.Second {
		t.Errorf("fallback took %v, want under 6s", run.elapsed)
	}
}

func TestDepsEnvARefusedConnectionFallsBackToUpstream(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close() // nothing listens on addr any more
	run := sourceDepsEnv(t, cacheEnv("http://"+addr+"/health"))
	assertDepsRun(t, run, upstreamOnly, `deps: cache unhealthy (no answer), upstream`)
}

func TestDepsEnvWithoutAHealthURLProbesNothingAndChangesNothing(t *testing.T) {
	s := newHealthServer(t, http.StatusOK)
	env := cacheEnv("")
	env = append(env, "DEPS_UNRELATED_URL="+s.URL+"/health") // a server exists; the script must not find it
	run := sourceDepsEnv(t, env)
	assertDepsRun(t, run, keptAll, "")
	if got := s.count(); got != 0 {
		t.Errorf("requests = %d, want 0", got)
	}
}

func TestDepsEnvGoproxyWithoutAPipeEndsUnset(t *testing.T) {
	s := newHealthServer(t, http.StatusServiceUnavailable)
	env := append(cacheEnv(s.URL+"/health"), "GOPROXY=http://cache.invalid/go")
	run := sourceDepsEnv(t, env)
	want := map[string]string{}
	for k, v := range upstreamOnly {
		want[k] = v
	}
	want["GOPROXY"] = depsUnset
	assertDepsRun(t, run, want, "deps: cache unhealthy (503), upstream")
}

// TestDepsEnvSourcedBeforeForwarding pins the order in the four scripts that forward
// the cache variables: the probe runs before the first line that forwards or passes
// any of them, so a dropped cache never reaches the sibling or the image build.
func TestDepsEnvSourcedBeforeForwarding(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	for _, c := range []struct{ script, forwards string }{
		{"run.sh", "forwarded=$(env"},
		{"jenkins-image.sh", "docker build"},
		{"image-publish.sh", "docker build"},
		{"image-build.sh", `secret_opts="--secret`},
	} {
		raw, err := os.ReadFile(filepath.Join(root, "ci", c.script))
		if err != nil {
			t.Fatalf("read ci/%s: %v", c.script, err)
		}
		text := string(raw)
		source := strings.Index(text, `. "$(dirname "$0")/deps-env.sh"`)
		forward := strings.Index(text, c.forwards)
		if source < 0 {
			t.Errorf("ci/%s does not source ci/deps-env.sh", c.script)
		}
		if forward < 0 {
			t.Fatalf("ci/%s has no %q line: the pin needs updating", c.script, c.forwards)
		}
		if source > forward {
			t.Errorf("ci/%s sources ci/deps-env.sh after it forwards (%q)", c.script, c.forwards)
		}
	}
}

// TestDepsEnvRunShForwardsWhatTheProbeLeft runs ci/run.sh itself against a stub docker:
// a healthy cache's variables reach the sibling, an unhealthy one's do not.
func TestDepsEnvRunShForwardsWhatTheProbeLeft(t *testing.T) {
	healthy := newHealthServer(t, http.StatusOK)
	down := newHealthServer(t, http.StatusServiceUnavailable)
	forwarded := func(argv []string) map[string]bool {
		got := map[string]bool{}
		for _, a := range argv {
			if assignmentRE.MatchString(a) {
				got[a] = true
			}
		}
		return got
	}
	kept := forwarded(runShRun(t, append(cacheEnv(healthy.URL+"/health"), noSocket), "true"))
	for _, want := range []string{
		"GOPROXY=" + keptAll["GOPROXY"],
		"npm_config_registry=" + keptAll["npm_config_registry"],
		"COREPACK_NPM_REGISTRY=" + keptAll["COREPACK_NPM_REGISTRY"],
	} {
		if !kept[want] {
			t.Errorf("healthy cache: %q not forwarded to the sibling", want)
		}
	}
	dropped := forwarded(runShRun(t, append(cacheEnv(down.URL+"/health"), noSocket), "true"))
	if !dropped["GOPROXY="+upstreamOnly["GOPROXY"]] {
		t.Errorf("unhealthy cache: GOPROXY not forwarded as its upstream part")
	}
	for a := range dropped {
		if strings.HasPrefix(a, "npm_config_registry=") || strings.HasPrefix(a, "COREPACK_NPM_REGISTRY=") {
			t.Errorf("unhealthy cache: %q forwarded to the sibling", a)
		}
	}
}
