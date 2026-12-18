// trivydb_test.go pins how trivy reaches its databases (SPEC 15.3): ci/run.sh
// forwards both cache repository variables, one function in ci/qualitycheck builds
// the database flags, every trivy call in ci/ that downloads a database takes them
// from it, and trivy's default lists are written once, beside the pinned version.
package repocheck

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestRunShForwardsTheTrivyDBRepositories runs ci/run.sh against a stub docker with
// both variables set and no health URL: both reach the sibling, by name and value.
func TestRunShForwardsTheTrivyDBRepositories(t *testing.T) {
	argv := runShRun(t, []string{
		"DEPS_TRIVY_DB_REPOSITORY=cache.invalid/trivy-db",
		"DEPS_TRIVY_JAVA_DB_REPOSITORY=cache.invalid/trivy-java-db",
		noSocket,
	}, "true")
	for _, want := range []string{
		"DEPS_TRIVY_DB_REPOSITORY=cache.invalid/trivy-db",
		"DEPS_TRIVY_JAVA_DB_REPOSITORY=cache.invalid/trivy-java-db",
	} {
		if indexOf(argv, want) < 0 {
			t.Errorf("ci/run.sh does not forward %q: %q", want, argv)
		}
	}
	for _, a := range runShRun(t, []string{noSocket}, "true") {
		if strings.HasPrefix(a, "DEPS_TRIVY_") {
			t.Errorf("a variable the caller did not set is forwarded: %q", a)
		}
	}
}

// ciSourceFiles lists the non-test files under ci/ that can hold a trivy call or a
// default list: shell, Go, Dockerfile and JSON, never a test or its testdata.
func ciSourceFiles(t *testing.T) map[string]string {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	files := map[string]string{}
	walkErr := filepath.WalkDir(filepath.Join(root, "ci"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, rerr := os.ReadFile(path) //nolint:gosec // G304: a file of this repository's ci/ tree
		if rerr != nil {
			return rerr
		}
		rel, _ := filepath.Rel(root, path)
		files[filepath.ToSlash(rel)] = string(raw)
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walking ci/: %v", walkErr)
	}
	return files
}

// TestTrivyDefaultListsAreWrittenOnce: trivy's default repositories appear in
// ci/qualitycheck/trivydb.go and nowhere else under ci/, and that file's
// trivyVersion is the release ci/Dockerfile pins.
func TestTrivyDefaultListsAreWrittenOnce(t *testing.T) {
	const home = "ci/qualitycheck/trivydb.go"
	for name, text := range ciSourceFiles(t) {
		if name != home && (strings.Contains(text, "aquasec/trivy-db") || strings.Contains(text, "aquasecurity/trivy-db") ||
			strings.Contains(text, "aquasec/trivy-java-db") || strings.Contains(text, "aquasecurity/trivy-java-db")) {
			t.Errorf("%s writes a trivy default database repository; they live only in %s", name, home)
		}
	}
	trivydb := ciSourceFiles(t)[home]
	for _, want := range []string{"mirror.gcr.io/aquasec/trivy-db:2", "ghcr.io/aquasecurity/trivy-db:2",
		"mirror.gcr.io/aquasec/trivy-java-db:1", "ghcr.io/aquasecurity/trivy-java-db:1"} {
		if !strings.Contains(trivydb, `"`+want+`"`) {
			t.Errorf("%s lacks the default repository %s", home, want)
		}
	}
	version := regexp.MustCompile(`const trivyVersion = "([0-9.]+)"`).FindStringSubmatch(trivydb)
	pinned := regexp.MustCompile(`(?m)^# Trivy ([0-9.]+), pinned by digest`).FindStringSubmatch(readRepoFile(t, "ci", "Dockerfile"))
	if version == nil || pinned == nil {
		t.Fatalf("trivyVersion (%v) or the Dockerfile's Trivy pin comment (%v) not found", version, pinned)
	}
	if version[1] != pinned[1] {
		t.Errorf("trivyVersion %s differs from the Trivy %s ci/Dockerfile pins: re-read trivy's default lists and update both", version[1], pinned[1])
	}
}

// TestDatabaseDownloadingTrivyCallsUseTheFunction: the two gates that download a
// database (trivy fs, trivy image) add trivyDBArgs' flags through trivyOptions.DBArgs,
// main.go fills that from the environment through the function, no other file in ci/
// spells a database flag, and no other trivy call in ci/ scans for vulnerabilities (the
// Quality image SBOM names no scanner, the fs SBOMs and the release scans run the license scanner).
func TestDatabaseDownloadingTrivyCallsUseTheFunction(t *testing.T) {
	files := ciSourceFiles(t)
	for _, name := range []string{"ci/qualitycheck/trivy.go", "ci/qualitycheck/trivyimage.go"} {
		if !strings.Contains(files[name], "append(args, o.DBArgs...)") {
			t.Errorf("%s builds a trivy command line without o.DBArgs", name)
		}
	}
	if !strings.Contains(files["ci/qualitycheck/main.go"], "trivyBase.DBArgs = trivyDBArgs(os.Getenv)") {
		t.Errorf("ci/qualitycheck/main.go does not fill trivyBase.DBArgs from trivyDBArgs(os.Getenv)")
	}
	for name, text := range files {
		if name != "ci/qualitycheck/trivydb.go" && (strings.Contains(text, "--db-repository") || strings.Contains(text, "--java-db-repository")) {
			t.Errorf("%s spells a trivy database flag itself; only trivyDBArgs builds them", name)
		}
	}
	// The calls that do not use the function run no vulnerability scanner, so request no vulnerability database.
	if !strings.Contains(files["ci/qualitycheck/sbom.go"], `[]string{"fs", "--scanners", "license"}`) {
		t.Errorf("ci/qualitycheck/sbom.go: the fs SBOM scan is no longer license-only, so it would download a database without the function")
	}
	release := files["ci/release-build.sh"]
	calls := 0
	for _, line := range strings.Split(release, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") || !regexp.MustCompile(`\btrivy (rootfs|image|fs|sbom|config|repo|vm|k8s)\b`).MatchString(line) {
			continue
		}
		calls++
		if !strings.Contains(line, "--scanners license") {
			t.Errorf("ci/release-build.sh trivy call is not license-only (it would download a database without trivyDBArgs): %s", line)
		}
	}
	if calls == 0 {
		t.Errorf("ci/release-build.sh has no trivy call this pin recognises: update the pin")
	}
}
