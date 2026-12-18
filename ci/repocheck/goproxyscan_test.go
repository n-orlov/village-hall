// goproxyscan_test.go: ci/image-goproxy-check.sh runs the real ci/image-build.sh against a
// fake Go proxy and hands everything a build could have kept the proxy address in to
// ci/goproxy-leak-scan.sh. The probe needs the docker CLI, so it runs in the Image unit
// (ci/image-check.sh); these tests show here that the scanner fails on a part of the proxy
// setting in each of those places, in each form it can take, and that the probe is wired
// to look in every place for each way the cache can look to a build.
package repocheck

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const scanProxy = "http://tok3n@10.9.8.7:3128/go|https://upstream.invalid,direct"

// scan runs the scanner over files (label -> content) for GOPROXY=proxy and returns its
// exit status and what it printed.
func scan(t *testing.T, proxy string, files map[string]string, extra ...string) (int, string) {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	dir := t.TempDir()
	args := []string{filepath.Join(root, "ci", "goproxy-leak-scan.sh")}
	for label, content := range files {
		path := filepath.Join(dir, label)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		args = append(args, label+"="+path)
	}
	args = append(args, extra...)
	cmd := exec.Command("sh", args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GOPROXY=" + proxy}
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0, string(out)
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("running the scanner: %v", err)
	}
	return ee.ExitCode(), string(out)
}

func TestGoproxyLeakScanFindsEachPartInEachPlace(t *testing.T) {
	places := []string{"build-output", "fail-record", "build-1-record", "image-1-history", "image-2-inspect"}
	parts := map[string]string{
		"the whole value":                   scanProxy,
		"the cache element":                 "http://tok3n@10.9.8.7:3128/go",
		"the upstream element":              "https://upstream.invalid",
		"the host with its port":            "10.9.8.7:3128",
		"the bare host":                     "10.9.8.7",
		"the userinfo":                      "tok3n",
		"a failing download's own message":  `go: example.test/m@v1.0.0: reading http://tok3n@10.9.8.7:3128/go/example.test/m/@v/v1.0.0.mod: 404 Not Found`,
		"a build arg's history entry":       `|1 GOPROXY=http://tok3n@10.9.8.7:3128/go|https://upstream.invalid,direct /bin/sh -c go mod download`,
		"a dial error naming only the host": `dial tcp 10.9.8.7:3128: connect: connection refused`,
	}
	clean := "go: downloading example.test/m v1.0.0\n|0 /bin/sh -c go build, direct and off are not addresses\n"
	for partName, part := range parts {
		for _, place := range places {
			files := map[string]string{}
			for _, p := range places {
				files[p] = clean
			}
			files[place] = clean + part + "\n"
			code, out := scan(t, scanProxy, files)
			if code != 1 {
				t.Errorf("%s in %s: exit %d, want 1\n%s", partName, place, code, out)
			}
			if !strings.Contains(out, place+": line 3") {
				t.Errorf("%s in %s: the report %q does not name the place and line", partName, place, out)
			}
			for _, secret := range []string{"10.9.8.7", "tok3n", "upstream.invalid"} {
				if strings.Contains(out, secret) {
					t.Errorf("%s in %s: the report repeats the address: %q", partName, place, out)
				}
			}
			for _, p := range places {
				if p != place && strings.Contains(out, p+":") {
					t.Errorf("%s in %s: the report blames %s: %q", partName, place, p, out)
				}
			}
		}
	}
}

func TestGoproxyLeakScanPassesCleanFilesAndRejectsBadUse(t *testing.T) {
	files := map[string]string{
		"build-output": "go: downloading example.test/m v1.0.0\ngo mod download: a line naming the module proxy is withheld\n",
		"empty":        "",
	}
	if code, out := scan(t, scanProxy, files); code != 0 || out != "" {
		t.Errorf("clean files: exit %d, printed %q, want 0 and nothing", code, out)
	}
	// "direct" and "off" are Go's own keywords, not addresses to look for.
	if code, out := scan(t, "http://10.9.8.7:3128|off", map[string]string{"x": "direct off\n"}); code != 0 {
		t.Errorf("keywords flagged: exit %d\n%s", code, out)
	}
	if code, _ := scan(t, scanProxy, map[string]string{}, "missing=/nonexistent/file"); code != 2 {
		t.Errorf("an unreadable file: exit %d, want 2", code)
	}
	if code, _ := scan(t, "", map[string]string{"x": "y\n"}); code != 2 {
		t.Errorf("no GOPROXY to look for: exit %d, want 2", code)
	}
}

// The probe covers the three ways the cache can look to a build, runs the failing and the
// succeeding builds of the real script (the final image and the Go stage), and gives the
// scanner each place the address could have been kept. Image-check runs it.
func TestImageGoproxyProbeIsWired(t *testing.T) {
	probe := readRepoFile(t, "ci", "image-goproxy-check.sh")
	for _, want := range []string{
		`run_case healthy healthy "$proxies" cache`,
		`run_case unhealthy unhealthy "$proxies" upstream`,
		`run_case unset "" "" none`,
		"sh ci/image-build.sh",
		"BOARD_IMAGE_TARGET=$target",
		`for target in "" build`,
		"docker buildx history inspect",
		"docker history --no-trunc",
		"docker image inspect",
		`"build-output=$out/fail.out"`,
		`"fail-record=$out/fail.record"`,
		`"build-$n-output=$out/ok$n.out"`,
		`"build-$n-record=$out/ok$n.record"`,
		`"image-$n-history=$out/ok$n.history"`,
		`"image-$n-inspect=$out/ok$n.inspect"`,
		"sh ci/goproxy-leak-scan.sh",
	} {
		if !strings.Contains(probe, want) {
			t.Errorf("ci/image-goproxy-check.sh lacks %q", want)
		}
	}
	if !strings.Contains(readRepoFile(t, "ci", "image-check.sh"), "\nci/image-goproxy-check.sh\n") {
		t.Error("ci/image-check.sh does not run ci/image-goproxy-check.sh")
	}
}
