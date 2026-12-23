// workers_test.go pins where the Playwright worker count lives (task 010, R6;
// R3 and R4): in the pipeline each e2e shard's count is the plan's
// (ci/shards.json, written by ci/shardplan), at most 3, and the Jenkinsfile
// sets none of its own; a local run of ci/suite.sh takes BOARD_E2E_WORKERS and
// hands it to Playwright as E2E_WORKERS; e2e/playwright.config.ts reads it and
// never spells out a number.
package suitecheck

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const maxE2EWorkers = 3

var workersSetting = regexp.MustCompile(`(?m)^\s*workers\s*:\s*([^,\n]*)`)

// planWorkersProblem returns "" when every e2e shard of the plan has a worker
// count from 1 to the limit and no other shard has one.
func planWorkersProblem(plan string) string {
	var p struct {
		Shards []struct {
			ID      string `json:"id"`
			Kind    string `json:"kind"`
			Workers int    `json:"workers"`
		} `json:"shards"`
	}
	if err := json.Unmarshal([]byte(plan), &p); err != nil {
		return "ci/shards.json does not read: " + err.Error()
	}
	specs := 0
	for _, s := range p.Shards {
		if s.Kind != "e2e" {
			if s.Workers != 0 {
				return "shard " + s.ID + " runs no Playwright and names a worker count"
			}
			continue
		}
		specs++
		if s.Workers < 1 || s.Workers > maxE2EWorkers {
			return "shard " + s.ID + " has " + strconv.Itoa(s.Workers) + " Playwright workers: the count is 1 to " + strconv.Itoa(maxE2EWorkers)
		}
	}
	if specs == 0 {
		return "ci/shards.json has no e2e shard"
	}
	return ""
}

// e2eWorkersProblem returns "" when the worker count comes from the plan in the
// pipeline, from BOARD_E2E_WORKERS in ci/suite.sh and is only read elsewhere,
// otherwise what is wrong. The texts are those of the Jenkinsfile, ci/suite.sh,
// e2e/playwright.config.ts and ci/shards.json.
func e2eWorkersProblem(jenkinsfile, suite, config, plan string) string {
	var jfCode []string
	for _, l := range strings.Split(jenkinsfile, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "//") {
			jfCode = append(jfCode, l)
		}
	}
	if strings.Contains(strings.Join(jfCode, "\n"), "E2E_WORKERS") {
		return "the Jenkinsfile sets a Playwright worker count of its own beside the plan's"
	}
	if problem := planWorkersProblem(plan); problem != "" {
		return problem
	}
	var header []string
	for _, l := range strings.Split(suite, "\n") {
		if l != "" && !strings.HasPrefix(l, "#") {
			break
		}
		header = append(header, l)
	}
	if !strings.Contains(strings.Join(header, "\n"), "BOARD_E2E_WORKERS") {
		return "the ci/suite.sh header does not document BOARD_E2E_WORKERS"
	}
	if !strings.Contains(suite, `E2E_WORKERS="$e2e_workers"`) || !strings.Contains(suite, "BOARD_E2E_WORKERS:-") {
		return "ci/suite.sh does not pass BOARD_E2E_WORKERS to Playwright as E2E_WORKERS"
	}
	if strings.Contains(suite, "--workers") || strings.Contains(jenkinsfile, "--workers") {
		return "a --workers flag sets a second worker count"
	}
	cfgCode := stripTSComments(config)
	settings := workersSetting.FindAllStringSubmatch(cfgCode, -1)
	if len(settings) != 1 {
		return "e2e/playwright.config.ts must have exactly one workers setting (found " + strconv.Itoa(len(settings)) + ")"
	}
	if v := strings.TrimSpace(settings[0][1]); v != "e2eWorkers" {
		return "e2e/playwright.config.ts hard-codes its own worker count (workers: " + v + "): it must read E2E_WORKERS"
	}
	if !strings.Contains(cfgCode, "process.env.E2E_WORKERS") {
		return "e2e/playwright.config.ts does not read E2E_WORKERS"
	}
	if !strings.Contains(cfgCode, "e2eWorkers > "+strconv.Itoa(maxE2EWorkers)) {
		return "e2e/playwright.config.ts does not refuse a count over " + strconv.Itoa(maxE2EWorkers)
	}
	return ""
}

func readWorkersInputs(t *testing.T) (jenkinsfile, suite, config, plan string) {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	read := func(rel string) string {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(raw)
	}
	return read("Jenkinsfile"), read("ci/suite.sh"), read("e2e/playwright.config.ts"), read("ci/shards.json")
}

// TestE2EWorkerCountHasOneSourceAndAtMostThree pins the real files.
func TestE2EWorkerCountHasOneSourceAndAtMostThree(t *testing.T) {
	jf, suite, cfg, plan := readWorkersInputs(t)
	if problem := e2eWorkersProblem(jf, suite, cfg, plan); problem != "" {
		t.Error(problem)
	}
}

// TestE2EWorkerCountProblemFlagsDoctoredFiles shows the pin fails on a count of
// 4 and on a config that spells out its own number.
func TestE2EWorkerCountProblemFlagsDoctoredFiles(t *testing.T) {
	jf, suite, cfg, plan := readWorkersInputs(t)
	swap := func(text, old, repl string) string {
		if !strings.Contains(text, old) {
			t.Fatalf("doctoring needs %q in the text", old)
		}
		return strings.Replace(text, old, repl, 1)
	}
	cases := map[string]struct{ jf, suite, cfg, plan string }{
		"a shard of 4 workers":          {jf, suite, cfg, swap(plan, `"workers": 1`, `"workers": 4`)},
		"a shard of no count":           {jf, suite, cfg, swap(plan, `"workers": 1`, `"workers": 0`)},
		"a count in the Jenkinsfile":    {jf + "\nenv.BOARD_E2E_WORKERS = '2'\n", suite, cfg, plan},
		"an undocumented header":        {jf, strings.ReplaceAll(suite, "# BOARD_E2E_WORKERS (task 010", "# E2E workers (task 010"), cfg, plan},
		"a --workers flag":              {jf, swap(suite, "npx playwright test)", "npx playwright test --workers=2)"), cfg, plan},
		"a hard-coded config of 2":      {jf, suite, swap(cfg, "workers: e2eWorkers,", "workers: 2,"), plan},
		"a hard-coded config of 4":      {jf, suite, swap(cfg, "workers: e2eWorkers,", "workers: 4,"), plan},
		"a conditional config":          {jf, suite, swap(cfg, "workers: e2eWorkers,", "workers: process.env.CI ? 3 : e2eWorkers,"), plan},
		"a second workers":              {jf, suite, swap(cfg, "workers: e2eWorkers,", "workers: e2eWorkers,\n  workers: 1,"), plan},
		"a config that ignores the env": {jf, suite, strings.ReplaceAll(cfg, "process.env.E2E_WORKERS", "process.env.OTHER"), plan},
	}
	for name, c := range cases {
		if problem := e2eWorkersProblem(c.jf, c.suite, c.cfg, c.plan); problem == "" {
			t.Errorf("%s: the pin accepts it", name)
		}
	}
}

// TestSuiteHandsTheWorkerCountToPlaywrightAndRefusesMoreThanThree runs the
// real ci/suite.sh against stub tools: BOARD_E2E_WORKERS=2 reaches npx as
// E2E_WORKERS=2, nothing is handed over when it is unset, and 4 is refused.
func TestSuiteHandsTheWorkerCountToPlaywrightAndRefusesMoreThanThree(t *testing.T) {
	for _, tc := range []struct{ set, want string }{{"", ""}, {"1", "1"}, {"2", "2"}, {"3", "3"}} {
		var extra []string
		if tc.set != "" {
			extra = []string{"BOARD_E2E_WORKERS=" + tc.set}
		}
		run := runSuiteMode(t, "only", extra...)
		if run.err != nil {
			t.Fatalf("BOARD_E2E_WORKERS=%q: ci/suite.sh failed: %v", tc.set, run.err)
		}
		log := run.stubLog()
		if !strings.Contains(log, "E2E_WORKERS=["+tc.want+"]") {
			t.Errorf("BOARD_E2E_WORKERS=%q: npx saw the wrong count, log:\n%s", tc.set, log)
		}
	}
	for _, bad := range []string{"4", "0", "two", "-1"} {
		run := runSuiteMode(t, "only", "BOARD_E2E_WORKERS="+bad)
		if run.err == nil {
			t.Errorf("BOARD_E2E_WORKERS=%s: ci/suite.sh accepted it", bad)
			continue
		}
		var ee *exec.ExitError
		if !errors.As(run.err, &ee) || ee.ExitCode() != 2 || !strings.Contains(string(run.out), "BOARD_E2E_WORKERS must be a whole number from 1 to 3") {
			t.Errorf("BOARD_E2E_WORKERS=%s: want exit 2 and the refusal, got %v:\n%s", bad, run.err, run.out)
		}
		if strings.Contains(run.stubLog(), "playwright test") {
			t.Errorf("BOARD_E2E_WORKERS=%s: Playwright ran anyway", bad)
		}
	}
}
