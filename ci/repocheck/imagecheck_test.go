package repocheck

// The Deployed check lane may run on a node that did not build the image, so
// ci/image-check.sh runs the image of the tar it was given, never whatever tag
// the node holds. These tests run the real script with stub docker, curl,
// ci/run.sh and Go proxy probe.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runImageCheck(t *testing.T, env ...string) (calls []string, err error) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	for rel, body := range map[string]string{
		"bin/docker": `#!/bin/sh
echo "docker $*" >> "$STUB_LOG"
case $1 in
load) [ -z "${STUB_LOAD_FAIL:-}" ] || exit 1 ;;
port) echo 127.0.0.1:1 ;;
esac
`,
		"bin/curl":                  "#!/bin/sh\nprintf 200\n",
		"ci/image-goproxy-check.sh": "#!/bin/sh\n",
		"ci/run.sh": `#!/bin/sh
while [ $# -gt 0 ]; do
	if [ "$1" = --junitfile ]; then echo '<testsuites/>' > "$2"; fi
	shift
done
`,
		"ci/image-check.sh": readRepoFile(t, "ci", "image-check.sh"),
		"ci/image-name.sh":  readRepoFile(t, "ci", "image-name.sh"),
		"ci-results/.keep":  "",
	} {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", filepath.Join(dir, "ci", "image-check.sh"), "ci-results")
	cmd.Env = append([]string{"PATH=" + filepath.Join(dir, "bin") + ":" + os.Getenv("PATH"), "HOME=" + dir, "STUB_LOG=" + log}, env...)
	out, err := cmd.CombinedOutput()
	t.Logf("ci/image-check.sh output:\n%s", out)
	raw, readErr := os.ReadFile(log)
	if readErr != nil {
		t.Fatalf("ci/image-check.sh called no docker: %v", readErr)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n"), err
}

func TestImageCheckRunsTheImageOfTheTarItWasGiven(t *testing.T) {
	calls, err := runImageCheck(t)
	if err != nil {
		t.Fatalf("ci/image-check.sh failed: %v", err)
	}
	if want := "docker load --input ci-results/board-image.tar"; calls[0] != want {
		t.Errorf("the first docker call is %q, want %q before anything runs board:ci", calls[0], want)
	}
	calls, err = runImageCheck(t, "STUB_LOAD_FAIL=1")
	if err == nil || len(calls) != 1 {
		t.Errorf("a tar that does not load: error %v after the calls %v, want a failure and no container", err, calls)
	}
}
