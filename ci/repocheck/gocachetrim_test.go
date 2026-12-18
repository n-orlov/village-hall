// gocachetrim_test.go runs ci/gocache-trim.sh, the nightly Quality unit's bound on the
// Go build cache, against a stub `du` (the size) and a stub `go` (records `clean -cache`),
// so every case needs no real gigabytes: the decision is the thing under test.
package repocheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// trimRun executes the script with the cache measuring sizeMB and the given cap
// (capMB "" leaves BOARD_CI_GOCACHE_MAX_MB unset). It returns the output and whether
// `go clean -cache` was run.
func trimRun(t *testing.T, sizeMB, capMB string) (out string, cleaned bool) {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	dir := t.TempDir()
	cache := filepath.Join(dir, "build")
	if err := os.Mkdir(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	// The stub go "cleans" by dropping the size file the stub du reads.
	sizeFile := filepath.Join(dir, "size")
	if err := os.WriteFile(sizeFile, []byte(sizeMB+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stubs := map[string]string{
		"du": "#!/bin/sh\nprintf '%s\\t%s\\n' \"$(cat '" + sizeFile + "')\" \"$2\"\n",
		"go": "#!/bin/sh\necho \"$*\" >> '" + filepath.Join(dir, "go.log") + "'\n[ \"$*\" = 'clean -cache' ] && echo 100 > '" + sizeFile + "'\nexit 0\n",
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", filepath.Join(root, "ci", "gocache-trim.sh"))
	cmd.Env = []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "GOCACHE=" + cache}
	if capMB != "" {
		cmd.Env = append(cmd.Env, "BOARD_CI_GOCACHE_MAX_MB="+capMB)
	}
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ci/gocache-trim.sh: %v\n%s", err, raw)
	}
	log, _ := os.ReadFile(filepath.Join(dir, "go.log"))
	return string(raw), strings.TrimSpace(string(log)) == "clean -cache"
}

func TestGoCacheTrimUnderTheCapDoesNotClean(t *testing.T) {
	out, cleaned := trimRun(t, "500", "1000")
	if cleaned {
		t.Errorf("500 MB under a 1000 MB cap ran go clean -cache:\n%s", out)
	}
	if !strings.Contains(out, "is 500 MB before (cap 1000 MB)") {
		t.Errorf("the size before and the cap are not printed:\n%s", out)
	}
	// A cache exactly at the cap is not over it.
	if _, cleaned := trimRun(t, "1000", "1000"); cleaned {
		t.Error("a cache exactly at the cap was cleaned")
	}
}

func TestGoCacheTrimOverTheCapCleansAndPrintsBeforeAndAfter(t *testing.T) {
	out, cleaned := trimRun(t, "1500", "1000")
	if !cleaned {
		t.Fatalf("1500 MB over a 1000 MB cap did not run go clean -cache:\n%s", out)
	}
	if !strings.Contains(out, "is 1500 MB before (cap 1000 MB)") || !strings.Contains(out, "is 100 MB after") {
		t.Errorf("want the size before and the size after printed:\n%s", out)
	}
}

func TestGoCacheTrimUnsetCapIs8192(t *testing.T) {
	out, cleaned := trimRun(t, "8192", "")
	if cleaned || !strings.Contains(out, "(cap 8192 MB)") {
		t.Errorf("unset cap: 8192 MB must be under the default 8192 MB cap (cleaned=%v):\n%s", cleaned, out)
	}
	out, cleaned = trimRun(t, "8193", "")
	if !cleaned || !strings.Contains(out, "(cap 8192 MB)") {
		t.Errorf("unset cap: 8193 MB must run go clean -cache (cleaned=%v):\n%s", cleaned, out)
	}
}

func TestGoCacheTrimRejectsANonNumericCap(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", filepath.Join(root, "ci", "gocache-trim.sh"))
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "BOARD_CI_GOCACHE_MAX_MB=lots"}
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Errorf("a non-numeric cap was accepted:\n%s", out)
	}
}

// TestGoCacheTrimOnlyTheNightlyBranchCallsIt: nothing but the Jenkinsfile's nightly Quality
// branch runs the trim, and no other ci/ script trims the volume.
func TestGoCacheTrimOnlyTheNightlyBranchCallsIt(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"Jenkinsfile.release"} {
		if strings.Contains(readRepoFile(t, f), "gocache-trim") {
			t.Errorf("%s runs the trim", f)
		}
	}
	entries, err := os.ReadDir(filepath.Join(root, "ci"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".sh") || name == "gocache-trim.sh" {
			continue
		}
		body := readRepoFile(t, "ci", name)
		if strings.Contains(body, "gocache-trim") || strings.Contains(body, "go clean -cache") || strings.Contains(body, "rm -rf /go-cache") {
			t.Errorf("ci/%s trims the /go-cache volume; only the nightly Quality branch may", name)
		}
	}
}
