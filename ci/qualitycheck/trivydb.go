// How trivy reaches its databases (SPEC 15.3). The Jenkins site points trivy at
// the LAN dependency cache through DEPS_TRIVY_DB_REPOSITORY and
// DEPS_TRIVY_JAVA_DB_REPOSITORY (ci/run.sh forwards both; ci/deps-env.sh drops
// them when the cache is unhealthy). trivyDBArgs is the one function that turns
// them into trivy flags: the cache's repository first, trivy's own default list
// behind it. Trivy 0.72.0 moves to the next repository only on a retryable OCI
// registry error from a manifest or layer request (all codes UNKNOWN,
// UNAVAILABLE, TOOMANYREQUESTS or BLOB_UPLOAD_INVALID; no code and status 408,
// 429, 500, 502, 503 or 504; or any BLOB_UNKNOWN). A 404, 401, 403, a refused
// connection or a truncated layer fails the download, so an unhealthy cache is
// kept out by the deps-env.sh probe, not by this list.
// Every trivy call in ci/ that can reach a database takes its flags from here: the two
// gates that scan for vulnerabilities, and the SBOM and license scans, which request the
// Java database whenever the scanned tree or image holds a Java archive.
package main

import (
	"fmt"
	"io"
	"strings"
)

// dbArgsLine is trivyDBArgs as one line of space-separated words, what
// `ci/qualitycheck -trivy-db-args` prints for ci/release-build.sh. No flag value holds
// a space, so the shell can split it.
func dbArgsLine(getenv func(string) string) string {
	return strings.Join(trivyDBArgs(getenv), " ")
}

// printDBArgsMode is the -trivy-db-args mode of main: when requested it writes
// dbArgsLine's line, newline-terminated, to w and reports true, meaning the run
// is over; otherwise it writes nothing and reports false.
func printDBArgsMode(requested bool, getenv func(string) string, w io.Writer) (stop bool) {
	if !requested {
		return false
	}
	_, _ = fmt.Fprintln(w, dbArgsLine(getenv))
	return true
}

// trivyVersion is the trivy release ci/Dockerfile pins; the defaults below are
// the ones that release ships (`trivy image --help`). A repocheck test fails when
// the two version numbers differ, so bumping the pin means re-reading the lists.
const trivyVersion = "0.72.0"

// trivyDefaultDBRepositories and trivyDefaultJavaDBRepositories are trivy's
// default --db-repository and --java-db-repository lists, in its order of priority.
// They are written here and nowhere else in ci/.
var (
	trivyDefaultDBRepositories     = []string{"mirror.gcr.io/aquasec/trivy-db:2", "ghcr.io/aquasecurity/trivy-db:2"}
	trivyDefaultJavaDBRepositories = []string{"mirror.gcr.io/aquasec/trivy-java-db:1", "ghcr.io/aquasecurity/trivy-java-db:1"}
)

// trivyDBArgs returns the database flags for getenv's view of the environment:
// --db-repository "<DEPS_TRIVY_DB_REPOSITORY>,<default list>" when that variable
// is set and non-empty, --java-db-repository likewise for
// DEPS_TRIVY_JAVA_DB_REPOSITORY, and no flag for a variable that is unset or empty.
func trivyDBArgs(getenv func(string) string) []string {
	var args []string
	for _, f := range []struct {
		flag, env string
		defaults  []string
	}{
		{"--db-repository", "DEPS_TRIVY_DB_REPOSITORY", trivyDefaultDBRepositories},
		{"--java-db-repository", "DEPS_TRIVY_JAVA_DB_REPOSITORY", trivyDefaultJavaDBRepositories},
	} {
		if cache := getenv(f.env); cache != "" {
			args = append(args, f.flag, strings.Join(append([]string{cache}, f.defaults...), ","))
		}
	}
	return args
}
