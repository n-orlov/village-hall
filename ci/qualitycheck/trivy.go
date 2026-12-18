// R190's trivy gate: `trivy fs` over the repo with vuln, secret and
// misconfig scanners at HIGH,CRITICAL, --ignore-unfixed, its database
// cache in a temp dir of the container it runs in. Exceptions live in
// .trivyignore only: one entry per line, each with a reason and a
// review-by date, and a date that has passed fails the gate (an
// exception must be reviewed, never silently outlive its reason).
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// trivyConfig is the "trivy" section of ci/quality.json. Severity is a
// comma-separated list; it must name at least HIGH and CRITICAL (the
// gate refuses a list that leaves either out, so the severity cannot be
// loosened by editing the config).
type trivyConfig struct {
	Enabled  bool   `json:"enabled"`
	Severity string `json:"severity"`
}

// trivySkipDirs are skipped by exact path (relative to the scan target):
// ci-results/ is ci/suite.sh's own output directory (raw test logs, the
// Allure results), generated during the run and gitignored -- not repo
// content, and scanning it would make the gate judge its own run's logs.
var trivySkipDirs = []string{"ci-results"}

// gitIgnoredUntracked lists, relative to dir, every path git itself
// reports as untracked AND ignored there (`git ls-files --others --ignored
// --exclude-standard --directory`; a wholly ignored directory is one entry
// ending in "/"). These are a checkout's local leftovers -- an editor's or
// agent's scratch tree, a spike clone, bin/ -- never repository content:
// git cannot commit them without -f, and a clean CI checkout has none, so
// a scan that judged them would pass or fail on what happens to lie in the
// developer's directory rather than on the repo. A tracked file is never
// in this list (even one that matches an ignore pattern), so nothing the
// repository holds is ever skipped. When dir is not a git work tree or git
// cannot run, the list is empty and the whole directory is scanned: the
// fallback is the stricter scan, never a narrower one.
func gitIgnoredUntracked(dir string) []string {
	out, err := exec.Command("git", "-C", dir, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory").Output() //nolint:gosec // G204: fixed git argv, dir is the gate's scan target
	if err != nil {
		return nil
	}
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

// trivyGlobEscaper escapes the glob metacharacters trivy's --skip-dirs and
// --skip-files patterns honour, so a local path is skipped exactly and
// never widens into a pattern.
var trivyGlobEscaper = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `{`, `\{`)

// localSkipArgs turns gitIgnoredUntracked(dir) into trivy skip flags: a
// directory entry ("x/") becomes --skip-dirs x, a file --skip-files.
func localSkipArgs(dir string) []string {
	var args []string
	for _, p := range gitIgnoredUntracked(dir) {
		flag := "--skip-files"
		if strings.HasSuffix(p, "/") {
			flag, p = "--skip-dirs", strings.TrimSuffix(p, "/")
		}
		args = append(args, flag, trivyGlobEscaper.Replace(p))
	}
	return args
}

// trivyOptions is everything one gate run needs; tests build their own
// (a fake binary, an injected clock) without touching the process env.
type trivyOptions struct {
	Binary     string // trivy executable (default "trivy")
	Target     string // directory to scan
	CacheDir   string // --cache-dir (a temp dir of the container, on no volume)
	IgnoreFile string // .trivyignore path; may be absent
	Severity   string
	Now        time.Time
	// Image, when set, is the tar of a container image to scan (trivy image
	// --input) instead of Target, a directory (trivy fs).
	Image string
	// DBRetryDelay is the pause between attempts when trivy could not
	// download its vulnerability database (zero: no pause; the gate
	// itself sets trivyDBRetryDelay).
	DBRetryDelay time.Duration
	// DBArgs are the database flags trivyDBArgs built from the environment;
	// both scan commands put them on the command line.
	DBArgs []string
}

// trivyDBAttempts is how many times one gate run tries trivy when the
// failure is the vulnerability-database download, never a finding.
const trivyDBAttempts = 3

// trivyDBRetryDelay is the gate's pause between those attempts.
const trivyDBRetryDelay = 20 * time.Second

// trivyDBDownloadFailure is trivy's own wording when its database fetch
// fails (a mirror 404, a registry outage): a transient infrastructure
// failure that says nothing about the scanned tree.
const trivyDBDownloadFailure = "failed to download vulnerability DB"

// reviewByRe finds the review-by token of a .trivyignore entry.
var reviewByRe = regexp.MustCompile(`(?:^|\s)review-by:(\d{4}-\d{2}-\d{2})(?:\s|$)`)

var validTrivySeverities = map[string]bool{"UNKNOWN": true, "LOW": true, "MEDIUM": true, "HIGH": true, "CRITICAL": true}

// validateTrivySeverity checks that severity names only known levels and
// includes both HIGH and CRITICAL.
func validateTrivySeverity(severity string) error {
	have := map[string]bool{}
	for _, s := range strings.Split(severity, ",") {
		s = strings.TrimSpace(s)
		if !validTrivySeverities[s] {
			return fmt.Errorf("trivy.severity %q: %q is not a Trivy severity", severity, s)
		}
		have[s] = true
	}
	for _, need := range []string{"HIGH", "CRITICAL"} {
		if !have[need] {
			return fmt.Errorf("trivy.severity %q must include %s", severity, need)
		}
	}
	return nil
}

// checkTrivyIgnore reads the .trivyignore at path (absent is fine: no
// exceptions) and returns one problem per bad line. A comment-only or
// blank line is allowed; every other line must be
//
//	<ID> review-by:YYYY-MM-DD # <reason>
//
// with a non-empty reason, a parseable date, and a date not before now
// (the date itself is the last good day).
func checkTrivyIgnore(path string, now time.Time) ([]string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the .trivyignore path is the gate's configured file
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // read-only handle: Close cannot lose data

	today := now.UTC().Format("2006-01-02")
	var problems []string
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if problem := trivyIgnoreLineProblem(path, n, line, today); problem != "" {
			problems = append(problems, problem)
		}
	}
	return problems, sc.Err()
}

// trivyIgnoreLineProblem checks one non-blank, non-comment .trivyignore line
// (line n of path) against today's date (YYYY-MM-DD) and returns the problem
// with it, or "" when the line is an acceptable dated, reasoned exception.
func trivyIgnoreLineProblem(path string, n int, line, today string) string {
	entry, reason, hasReason := strings.Cut(line, "#")
	if !hasReason || strings.TrimSpace(reason) == "" {
		return fmt.Sprintf("%s:%d: %q has no reason (want \"<ID> review-by:YYYY-MM-DD # <reason>\")", path, n, line)
	}
	m := reviewByRe.FindStringSubmatch(entry)
	if m == nil {
		return fmt.Sprintf("%s:%d: %q has no review-by:YYYY-MM-DD date", path, n, line)
	}
	if _, perr := time.Parse("2006-01-02", m[1]); perr != nil {
		return fmt.Sprintf("%s:%d: review-by date %q is not a real date", path, n, m[1])
	}
	if m[1] < today {
		return fmt.Sprintf("%s:%d: %q expired on %s -- fix the finding or review the exception and move the date", path, n, strings.Fields(entry)[0], m[1])
	}
	return ""
}

// scanTargetHasFiles reports whether dir holds at least one regular
// file and a go.mod, so an empty or wrongly pointed target can never
// read as a clean scan (Trivy itself exits 0 on an empty directory).
func scanTargetHasFiles(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("scan target %q: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("scan target %q is not a directory", dir)
	}
	files := 0
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			files++
		}
		return nil
	})
	if files == 0 {
		return fmt.Errorf("scan target %q is empty (no files to scan)", dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		return fmt.Errorf("scan target %q has no go.mod: a scan of the wrong tree would pass vacuously", dir)
	}
	return nil
}

// trivyArgs builds the trivy command line.
func trivyArgs(o trivyOptions) []string {
	if o.Image != "" {
		return trivyImageArgs(o)
	}
	args := []string{"fs",
		"--scanners", "vuln,secret,misconfig",
		"--severity", o.Severity,
		"--ignore-unfixed",
		"--exit-code", "1",
		"--cache-dir", o.CacheDir,
		"--skip-version-check",
		"--no-progress",
	}
	args = append(args, o.DBArgs...)
	for _, d := range trivySkipDirs {
		args = append(args, "--skip-dirs", d)
	}
	args = append(args, localSkipArgs(o.Target)...)
	if _, err := os.Stat(o.IgnoreFile); err == nil {
		args = append(args, "--ignorefile", o.IgnoreFile)
	}
	return append(args, o.Target)
}

// runTrivyGate runs the gate. ok=false with a nil error is a finding (or
// an expired/malformed exception, or an empty target); a non-nil error
// is an input/tooling failure (exit 2): trivy missing, or exiting with
// anything but 0 or 1.
func runTrivyGate(o trivyOptions) (ok bool, output string, err error) {
	if err := validateTrivySeverity(o.Severity); err != nil {
		return false, "", err
	}
	if o.CacheDir == "" {
		return false, "", fmt.Errorf("trivy gate: no cache dir")
	}
	if terr := scanTargetHasFiles(o.Target); terr != nil {
		return false, "trivy gate: " + terr.Error() + "\nwhat to do: point the gate at the repository root.\n", nil
	}
	problems, perr := checkTrivyIgnore(o.IgnoreFile, o.Now)
	if perr != nil {
		return false, "", fmt.Errorf("reading %s: %w", o.IgnoreFile, perr)
	}
	if len(problems) > 0 {
		return false, "trivy gate: .trivyignore is not acceptable:\n" + strings.Join(problems, "\n") +
			"\nwhat to do: every entry needs \"<ID> review-by:YYYY-MM-DD # <reason>\" with a date not yet passed; " +
			"remove the entry once the finding is fixed.\n", nil
	}
	return runTrivyScan(o)
}

// runTrivyScan runs trivy over the target (retrying a failed database
// download) and sorts the outcome the way runTrivyGate documents: a clean
// scan passes, exit code 1 is a finding, anything else is a tooling error.
func runTrivyScan(o trivyOptions) (ok bool, output string, err error) {
	bin := o.Binary
	if bin == "" {
		bin = "trivy"
	}
	text, runErr := runTrivyWithDBRetry(bin, o)
	if runErr == nil {
		return true, text + "what to do: nothing -- no unfixed-excluded HIGH/CRITICAL vulnerability, secret or misconfiguration.\n", nil
	}
	var ee *exec.ExitError
	if errors.As(runErr, &ee) && ee.ExitCode() == 1 {
		return false, text + "what to do: bump the named module to its fixed version (go get <module>@<fixed> && go mod tidy), " +
			"remove the secret or misconfiguration, or -- only if neither is possible -- add a dated, reasoned .trivyignore entry.\n", nil
	}
	return false, text, fmt.Errorf("running %s: %w", bin, runErr)
}

// runTrivyWithDBRetry runs trivy, repeating it up to trivyDBAttempts
// times ONLY while its output names a failed vulnerability-database
// download. A finding, a tooling error of any other kind, and a clean
// scan all return from the first attempt; the retry never reruns a scan
// to look for a different answer, it only waits out a flaky database
// mirror.
func runTrivyWithDBRetry(bin string, o trivyOptions) (string, error) {
	var text string
	var runErr error
	for attempt := 1; attempt <= trivyDBAttempts; attempt++ {
		cmd := exec.Command(bin, trivyArgs(o)...) //nolint:gosec // G204: the trivy binary is the operator's gate option, default trivy
		out, err := cmd.CombinedOutput()
		text, runErr = string(out), err
		if runErr == nil || !strings.Contains(text, trivyDBDownloadFailure) {
			return text, runErr
		}
		time.Sleep(o.DBRetryDelay)
	}
	return text, runErr
}
