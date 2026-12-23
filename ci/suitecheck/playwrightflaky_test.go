package suitecheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// playwrightRetryJUnit is what Playwright's junit reporter writes with
// includeRetries and retries: 1 (e2e/playwright.config.ts): a test that passed
// first time, one that passed on its retry (a passing case holding a
// <flakyFailure> per failed attempt), one whose retry errored before passing
// (<flakyError>), and one that failed both attempts (<failure> plus a
// <rerunFailure> for the retry).
const playwrightRetryJUnit = `<?xml version="1.0" encoding="UTF-8"?>
<testsuites tests="4" failures="1">
<testsuite name="a.spec.ts" tests="4" failures="1" time="9">
<testcase name="steady" classname="a.spec.ts" time="1"></testcase>
<testcase name="desktop › wobbly &amp; slow" classname="a.spec.ts" time="1"><flakyFailure message="Test timeout of 30000ms exceeded." type="FAILURE" time="30"><stackTrace>t/o</stackTrace></flakyFailure></testcase>
<testcase name="phone › shaky" classname="b.spec.ts" time="1"><flakyError message="worker crashed" type="Error" time="2"><stackTrace>x</stackTrace></flakyError></testcase>
<testcase name="broken" classname="a.spec.ts" time="1"><failure message="boom" type="FAILURE">boom</failure><rerunFailure message="boom" type="FAILURE" time="1"><stackTrace>boom</stackTrace></rerunFailure></testcase>
</testsuite>
</testsuites>
`

// TestSummaryCountsAPlaywrightTestThatPassedOnItsRetryAsFlaky: Playwright's one
// retry turns a test that passed on it into a pass the summary still reports
// flaky, by name, while a test that failed both attempts is one failure and
// not flaky. No flaky-*.txt list is written for them, so ci/flakygate.sh
// leaves the build green.
func TestSummaryCountsAPlaywrightTestThatPassedOnItsRetryAsFlaky(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	outdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outdir, "junit-playwright.xml"), []byte(playwrightRetryJUnit), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, want := summaryCounts(t, root, outdir), (counts{pass: 3, fail: 1, skip: 0, flaky: 2}); got != want {
		t.Fatalf("summary = %v, want %v", got, want)
	}
	out, err := exec.Command("sh", filepath.Join(root, "ci", "summary.sh"), outdir).CombinedOutput()
	if err != nil {
		t.Fatalf("ci/summary.sh: %v\n%s", err, out)
	}
	for _, want := range []string{"#### passed on a second node or on Playwright's retry\n\nOn Playwright's retry:\n\n", "- a.spec.ts :: desktop › wobbly & slow\n", "- b.spec.ts :: phone › shaky\n"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("summary does not list %q:\n%s", strings.TrimSpace(want), out)
		}
	}
	if strings.Contains(string(out), ":: broken") || strings.Contains(string(out), ":: steady") {
		t.Errorf("summary lists a test that was not flaky:\n%s", out)
	}
	gate := exec.Command("sh", filepath.Join(root, "ci", "flakygate.sh"), outdir)
	if out, err := gate.CombinedOutput(); err != nil {
		t.Errorf("ci/flakygate.sh failed on a Playwright retry that passed: %v\n%s", err, out)
	}
}
