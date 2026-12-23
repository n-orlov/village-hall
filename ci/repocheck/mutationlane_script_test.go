package repocheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ci/mutation.sh's own two lanes, which keep Stryker a unit of its own: "go"
// is every Go package without Stryker and "stryker" is Stryker without a
// gremlins run. These tests run the script in a scratch repository against stub
// go, gremlins and npm commands that record what ran.

const stubLaneGo = `#!/bin/sh
echo "go $*" >> "$STUB_LOG"
case "$*" in
*" -list "*) echo internal/stub ;;
esac
exit 0
`

const stubLaneNpm = `#!/bin/sh
echo "npm $*" >> "$STUB_LOG"
if [ "$*" = "run mutation" ]; then
    mkdir -p reports/mutation
    echo '{}' > reports/mutation/mutation.json
fi
exit 0
`

// runMutationLane runs the script over lane (in diff mode against ref when
// set) and returns what the stubs ran and the unit's verdict file.
func runMutationLane(t *testing.T, lane, ref string) (string, string) {
	t.Helper()
	script := readRepoFile(t, "ci", "mutation.sh")
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, "ci", "mutation.sh"), script)
	writeFile(t, filepath.Join(repo, "web", "stryker.config.mjs"), "export default {}\n")
	writeFile(t, filepath.Join(repo, "web", "src", "lib", "a.ts"), "1\n")
	git(t, repo, "init", "-q")
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-qm", "base")
	bin := t.TempDir()
	for name, body := range map[string]string{
		"go": stubLaneGo, "npm": stubLaneNpm,
		"gremlins": "#!/bin/sh\necho gremlins >> \"$STUB_LOG\"\n",
	} {
		path := filepath.Join(bin, name)
		writeFile(t, path, body)
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(bin, "log")
	out := t.TempDir()
	cmd := exec.Command("sh", "ci/mutation.sh", out, "ci/quality.json", lane)
	cmd.Dir = repo
	cmd.Env = []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "HOME=" + t.TempDir(),
		"STUB_LOG=" + log, "BOARD_MUTATION_DIFF=" + ref}
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ci/mutation.sh over %s: %v\n%s", lane, err, b)
	}
	ran, _ := os.ReadFile(log)
	verdict, err := os.ReadFile(filepath.Join(out, "unit-verdict.txt"))
	if err != nil {
		t.Fatalf("no unit-verdict.txt: %v\n%s", err, ran)
	}
	return string(ran), string(verdict)
}

func TestMutationScriptLanesGoAndStryker(t *testing.T) {
	for name, c := range map[string]struct {
		lane, ref      string
		gremlins, runs bool // gremlins and the gate ran; Stryker ran
		verdict        string
	}{
		"every package and Stryker": {"all", "", true, true, "mutation-go: passed\nstryker: passed\n"},
		"go: no Stryker":            {"go", "", true, false, "mutation-go: passed\nstryker: not run\n"},
		"a lane runs no Stryker":    {"base", "", true, false, "mutation-go: passed\nstryker: not run\n"},
		"stryker: no gremlins":      {"stryker", "", false, true, "mutation-go: not run\nstryker: passed\n"},
		"incremental, both at once": {"stryker,base", "", true, true, "mutation-go: passed\nstryker: passed\n"},
		"stryker, lib unchanged":    {"stryker", "HEAD", false, false, "mutation-go: not run\nstryker: unchanged\n"},
		"every lane, lib unchanged": {"all", "HEAD", true, false, "mutation-go: passed\nstryker: not run\n"},
		"go in diff mode":           {"go", "HEAD", true, false, "mutation-go: passed\nstryker: not run\n"},
	} {
		t.Run(name, func(t *testing.T) {
			ran, verdict := runMutationLane(t, c.lane, c.ref)
			if got := strings.Contains(ran, "gremlins\n"); got != c.gremlins {
				t.Errorf("gremlins ran = %v, want %v:\n%s", got, c.gremlins, ran)
			}
			if got := strings.Contains(ran, "go run ./ci/mutationgate -config ci/quality.json -dir "); got != c.gremlins {
				t.Errorf("the gate ran = %v, want %v:\n%s", got, c.gremlins, ran)
			}
			if got := strings.Contains(ran, "npm run mutation"); got != c.runs {
				t.Errorf("Stryker ran = %v, want %v:\n%s", got, c.runs, ran)
			}
			if strings.Contains(ran, "-lane go") || strings.Contains(ran, "-lane stryker") {
				t.Errorf("ci/mutationgate was handed a lane it does not know:\n%s", ran)
			}
			if verdict != c.verdict {
				t.Errorf("verdict %q, want %q", verdict, c.verdict)
			}
		})
	}
}
