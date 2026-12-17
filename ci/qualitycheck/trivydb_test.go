package main

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

const (
	testCacheDB   = "cache.invalid/trivy-db"
	testCacheJava = "cache.invalid/trivy-java-db"
	defaultDBList = "mirror.gcr.io/aquasec/trivy-db:2,ghcr.io/aquasecurity/trivy-db:2"
	defaultJava   = "mirror.gcr.io/aquasec/trivy-java-db:1,ghcr.io/aquasecurity/trivy-java-db:1"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// TestTrivyDBArgsFourCombinations pins the exact argument list for each set/unset
// combination of the two variables: the cache entry first, trivy's default list
// behind it, and no flag for a variable that is unset.
func TestTrivyDBArgsFourCombinations(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"both unset", nil, nil},
		{"db only", map[string]string{"DEPS_TRIVY_DB_REPOSITORY": testCacheDB},
			[]string{"--db-repository", testCacheDB + "," + defaultDBList}},
		{"java only", map[string]string{"DEPS_TRIVY_JAVA_DB_REPOSITORY": testCacheJava},
			[]string{"--java-db-repository", testCacheJava + "," + defaultJava}},
		{"both set", map[string]string{"DEPS_TRIVY_DB_REPOSITORY": testCacheDB, "DEPS_TRIVY_JAVA_DB_REPOSITORY": testCacheJava},
			[]string{"--db-repository", testCacheDB + "," + defaultDBList, "--java-db-repository", testCacheJava + "," + defaultJava}},
		{"empty counts as unset", map[string]string{"DEPS_TRIVY_DB_REPOSITORY": "", "DEPS_TRIVY_JAVA_DB_REPOSITORY": ""}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := trivyDBArgs(envOf(c.env)); !reflect.DeepEqual(got, c.want) {
				t.Errorf("trivyDBArgs = %q, want %q", got, c.want)
			}
		})
	}
}

// TestTrivyScansCarryTheDBFlags checks that both database-downloading commands
// (fs and image) put the function's flags on the command line, and none when the
// function gave none.
func TestTrivyScansCarryTheDBFlags(t *testing.T) {
	dir := t.TempDir()
	with := trivyDBArgs(envOf(map[string]string{"DEPS_TRIVY_DB_REPOSITORY": testCacheDB, "DEPS_TRIVY_JAVA_DB_REPOSITORY": testCacheJava}))
	for _, image := range []string{"", dir + "/image.tar"} {
		o := opts(t, "trivy", dir)
		o.Image = image
		o.DBArgs = with
		got := strings.Join(trivyArgs(o), " ")
		for _, want := range []string{"--db-repository " + testCacheDB + "," + defaultDBList, "--java-db-repository " + testCacheJava + "," + defaultJava} {
			if !strings.Contains(got, want) {
				t.Errorf("image=%q: argv lacks %q: %s", image, want, got)
			}
		}
		o.DBArgs = nil
		if got := strings.Join(trivyArgs(o), " "); strings.Contains(got, "db-repository") {
			t.Errorf("image=%q: a database flag with none configured: %s", image, got)
		}
	}
}

// TestTrivyVersionNamesARelease: trivyVersion is the pinned release's number, the
// anchor the default lists are written next to (ci/repocheck compares it to the
// ci/Dockerfile pin).
func TestTrivyVersionNamesARelease(t *testing.T) {
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(trivyVersion) {
		t.Errorf("trivyVersion %q is not a MAJOR.MINOR.PATCH release", trivyVersion)
	}
}
