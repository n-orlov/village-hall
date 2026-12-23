// workersdocs_test.go pins that the prose describing the Playwright worker
// count (docs/ci.md, SPEC.md, the Jenkinsfile and ci/suite.sh headers) agrees
// with the plan, the one place the pipeline's count is set (ci/shards.json): 1
// to a shard, 2 to the shard of worker-isolation.spec.ts. A sentence that still
// names a count the Jenkinsfile no longer sets is a spec that contradicts the
// live code (R7, R10).
package suitecheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	// workersInJenkinsfile matches a claim that the Jenkinsfile sets the count.
	workersInJenkinsfile = regexp.MustCompile("(?i)E2E_WORKERS`?\\s+(?:in|below|of)\\s+(?:the\\s+)?`?Jenkinsfile|E2E_WORKERS\\s+below")
	// workersStated matches the statement of the plan's counts.
	workersStated = regexp.MustCompile("1,?\\s+but\\s+2\\s+for\\s+(?:the\\s+shard\\s+of\\s+)?`?worker-isolation\\.spec\\.ts")
)

// workersDocsProblem returns "" when no text says the Jenkinsfile sets the
// Playwright worker count, otherwise which one does. texts maps a name to a
// text.
func workersDocsProblem(texts map[string]string) string {
	for name, text := range texts {
		flat := strings.Join(strings.Fields(text), " ")
		flat = strings.ReplaceAll(flat, "// ", "")
		flat = strings.ReplaceAll(flat, "# ", "")
		if m := workersInJenkinsfile.FindString(flat); m != "" {
			return name + " says the Jenkinsfile sets the Playwright worker count: " + m
		}
	}
	return ""
}

func TestWorkerCountProseAgreesWithThePlan(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	texts := map[string]string{}
	for _, rel := range []string{"docs/ci.md", "SPEC.md", "Jenkinsfile", "ci/suite.sh", "ci/shards.json"} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		texts[rel] = string(raw)
	}
	// The counts the prose states are the plan's.
	var plan struct {
		Shards []struct {
			Members []string `json:"members"`
			Workers int      `json:"workers"`
		} `json:"shards"`
	}
	if err := json.Unmarshal([]byte(texts["ci/shards.json"]), &plan); err != nil {
		t.Fatal(err)
	}
	for _, s := range plan.Shards {
		want := 1
		if slices.Contains(s.Members, "e2e/worker-isolation.spec.ts") {
			want = 2
		}
		if s.Workers != 0 && s.Workers != want {
			t.Errorf("the plan gives %v %d workers, the prose says %d", s.Members, s.Workers, want)
		}
	}
	delete(texts, "ci/shards.json")
	if p := workersDocsProblem(texts); p != "" {
		t.Error(p)
	}
	// The statements are really found (the check is not vacuous).
	for _, rel := range []string{"docs/ci.md", "SPEC.md", "Jenkinsfile"} {
		flat := strings.Join(strings.Fields(texts[rel]), " ")
		if !workersStated.MatchString(strings.ReplaceAll(flat, "// ", "")) {
			t.Errorf("%s does not state the plan's Playwright worker counts", rel)
		}
	}
}

func TestWorkerCountProseProblemFlagsDoctoredText(t *testing.T) {
	cases := map[string]struct {
		text string
		bad  bool
	}{
		"the old single source":        {"The count is set in one place, `E2E_WORKERS` in the `Jenkinsfile` (2; at most 3", true},
		"the old comment":              {"// Playwright workers (R6): E2E_WORKERS below, 2, at most 3 (ci/suitecheck", true},
		"the old suite header":         {"# E2E_WORKERS in the Jenkinsfile (2, at most 3 on int21h-ws), which exports it;", true},
		"the plan's counts":            {"its worker count is the plan's: 1, but 2 for `worker-isolation.spec.ts`", false},
		"a run with none":              {"a run with none (a local one) uses one worker", false},
		"the variable suite.sh passes": {"ci/suite.sh hands it to Playwright as `E2E_WORKERS`", false},
	}
	for name, c := range cases {
		got := workersDocsProblem(map[string]string{"doc": c.text})
		if c.bad && got == "" {
			t.Errorf("%s: not flagged", name)
		}
		if !c.bad && got != "" {
			t.Errorf("%s: flagged: %s", name, got)
		}
	}
}
