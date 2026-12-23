package suitecheck

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The published summaries name every infrastructure try with its reason (R5):
// ci/attempts-summary.sh reads the Jenkinsfile's timing table, ci/summary.sh
// puts its lines in the "infrastructure retries" section of
// ci-summary/summary.md and index.html, and ci/jenkins-report.sh its count line
// in ci-summary/attempts.txt (the build page's "Distributed" line). Time queued
// for a node is no try and no failure.

const timingHeader = "| unit | result | attempt | node | queue (min) | run (min) | outcome |\n" +
	"|------|--------|---------|------|-------------|-----------|---------|\n"

// threeInfraTries: E2E's first two tries and Suite's first failed on
// infrastructure; then both ran.
const threeInfraTries = timingHeader +
	"| E2E | pass | 1 | node-a | 30.2 | 0.1 | infra:docker-unavailable |\n" +
	"| E2E | pass | 2 | int21h-ws | 30.4 | 0.3 | infra:agent-lost |\n" +
	"| E2E | pass | 3 | int21h-ws | 0.5 | 21.0 | pass |\n" +
	"| Suite | pass | 1 | int21h-ws | 31.0 | 0.2 | infra:image-pull-failed |\n" +
	"| Suite | pass | 2 | int21h-ws | 0.1 | 12.0 | pass |\n"

// report is what one ci/jenkins-report.sh run published.
type report struct {
	markdown, html, line string
}

// doctoring is one edit of ci/jenkins-report.sh: its first old replaced by new.
type doctoring struct{ old, new string }

// publish runs ci/jenkins-report.sh (its text with doctor applied, when doctor
// names an edit) over a ci-results holding timing.md (none when timing is
// empty), with no suite results. The script runs as `sh -c <text> <its path>`,
// so $0, and the scripts it calls beside it, are the real ones.
func publish(t *testing.T, timing string, doctor doctoring) report {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	out := filepath.Join(work, "ci-results")
	if err := os.MkdirAll(filepath.Join(out, "distributed"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "ci", "jenkins-report.sh")
	src, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if doctor.old != "" {
		if !strings.Contains(text, doctor.old) {
			t.Fatalf("ci/jenkins-report.sh no longer contains %q, so this doctoring checks nothing", doctor.old)
		}
		text = strings.Replace(text, doctor.old, doctor.new, 1)
	}
	if timing != "" {
		if err := os.WriteFile(filepath.Join(out, "distributed", "timing.md"), []byte(timing), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "-c", text, script, out)
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "BUILD_URL=", "ALLURE_CACHE_DIR="+filepath.Join(work, "cache"))
	if combined, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ci/jenkins-report.sh: %v\n%s", err, combined)
	}
	markdown, err := os.ReadFile(filepath.Join(work, "ci-summary", "summary.md"))
	if err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile(filepath.Join(work, "ci-summary", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	line, err := os.ReadFile(filepath.Join(work, "ci-summary", "attempts.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return report{markdown: string(markdown), html: string(html), line: strings.TrimSpace(string(line))}
}

// retriesOf is the summary's "infrastructure retries" section.
func retriesOf(markdown string) string {
	_, after, found := strings.Cut(markdown, "#### infrastructure retries\n")
	if !found {
		return ""
	}
	section, _, _ := strings.Cut(after, "#### timing\n")
	return section
}

// infraTryProblems: the three tries of threeInfraTries are named, one row each,
// in every published summary.
func infraTryProblems(r report) []string {
	var problems []string
	const line = "3 infrastructure attempts"
	if r.line != line {
		problems = append(problems, "attempts.txt is "+r.line+", want "+line)
	}
	rows := []string{
		"| E2E | 1 | node-a | 30.2 | infra:docker-unavailable | docker unavailable |",
		"| E2E | 2 | int21h-ws | 30.4 | infra:agent-lost | agent lost |",
		"| Suite | 1 | int21h-ws | 31.0 | infra:image-pull-failed | image pull failed |",
	}
	retries := retriesOf(r.markdown)
	if !strings.Contains(retries, line) {
		problems = append(problems, "summary.md has no infrastructure retries section naming the infrastructure tries")
	}
	for _, row := range rows {
		if !strings.Contains(retries, row) {
			problems = append(problems, "summary.md lacks the row "+row)
		}
	}
	if strings.Contains(retries, "| pass |") {
		problems = append(problems, "summary.md lists a passing attempt as infrastructure")
	}
	if !strings.Contains(r.html, "<h4>infrastructure retries</h4>") || !strings.Contains(r.html, line) {
		problems = append(problems, "index.html has no infrastructure retries section naming the infrastructure tries")
	}
	if n := strings.Count(r.html, "<td>agent lost</td>"); n != 1 {
		problems = append(problems, fmt.Sprintf("index.html names the lost agent %d times, want 1", n))
	}
	return problems
}

func TestPublishedSummariesNameEveryInfrastructureTry(t *testing.T) {
	for _, p := range infraTryProblems(publish(t, threeInfraTries, doctoring{})) {
		t.Error(p)
	}
}

func TestInfrastructureTryCheckFailsForAReportThatDropsTheAttempts(t *testing.T) {
	for name, doctor := range map[string]doctoring{
		"no summary of the build": {`sh "$here/summary.sh" "$outdir" "$report_link" > "$summary"`, `: > "$summary"`},
		"no attempts.txt line":    {`sh "$here/attempts-summary.sh" --line "$timing" > ci-summary/attempts.txt`, `: > ci-summary/attempts.txt`},
		"another timing file":     {`timing="$outdir/distributed/timing.md"`, `timing="$outdir/timing.md"`},
	} {
		if len(infraTryProblems(publish(t, threeInfraTries, doctor))) == 0 {
			t.Errorf("a report with %s was not caught", name)
		}
	}
}

// A long queue, a failed command and a timeout no later try followed are no
// infrastructure retry.
func TestPublishedSummariesCountOnlyInfrastructureTries(t *testing.T) {
	r := publish(t, timingHeader+
		"| Image | pass | 1 | int21h-ws | 0.1 | 0.5 | infra:agent-lost |\n"+
		"| Image | pass | 2 | int21h-ws | 95.0 | 4.0 | pass |\n"+
		"| go-01 | pass | 1 | node-a | 29.9 | 20.0 | fail:timeout |\n"+
		"| Suite | fail | 1 | int21h-ws | 29.9 | 12.0 | fail:1 |\n", doctoring{})
	if r.line != "1 infrastructure attempt" {
		t.Errorf("attempts.txt is %q, want %q", r.line, "1 infrastructure attempt")
	}
	retries := retriesOf(r.markdown)
	if !strings.Contains(retries, "| Image | 1 | int21h-ws | 0.1 | infra:agent-lost | agent lost |") {
		t.Errorf("summary.md does not list the lost agent:\n%s", r.markdown)
	}
	if strings.Contains(retries+r.line, "queue wait") || strings.Contains(retries, "| Suite |") || strings.Contains(retries, "| go-01 |") {
		t.Errorf("a queue wait, a timeout that was not retried or a failed command is named as infrastructure:\n%s", r.markdown)
	}
}

func TestPublishedSummariesSayNoInfrastructureAttemptForACleanBuild(t *testing.T) {
	r := publish(t, timingHeader+"| E2E | pass | 1 | int21h-ws | 0.2 | 20.0 | pass |\n", doctoring{})
	if r.line != "no infrastructure attempt" || !strings.Contains(retriesOf(r.markdown), "\nno infrastructure attempt") {
		t.Errorf("a clean build: attempts.txt %q, summary.md:\n%s", r.line, r.markdown)
	}
}

func TestPublishedSummariesWithoutATimingTableSaySo(t *testing.T) {
	r := publish(t, "", doctoring{})
	if r.line != "" || !strings.Contains(retriesOf(r.markdown), "no timing table") {
		t.Errorf("no timing table: attempts.txt %q, summary.md:\n%s", r.line, r.markdown)
	}
}
