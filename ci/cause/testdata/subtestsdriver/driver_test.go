// Package subtestsdriver runs a subtest for each title under
// $SUBTEST_FIXTURES (ci/cause/testdata/subtests/<case>/title), as
// features/godog_test.go runs a scenario as a subtest of TestFeatures, so
// go test itself names each one: ci/cause/subtests_test.go reads those names
// from go test -json and compares them with the committed <case>/name files.
// It lives under testdata, so `go test ./...` never runs it.
package subtestsdriver

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFeatures(t *testing.T) {
	dir := os.Getenv("SUBTEST_FIXTURES")
	if dir == "" {
		t.Skip("run by ci/cause/subtests_test.go")
	}
	titles, err := filepath.Glob(filepath.Join(dir, "*", "title"))
	if err != nil || len(titles) == 0 {
		t.Fatalf("no title under %s: %v", dir, err)
	}
	for _, path := range titles {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(string(b), func(t *testing.T) {})
	}
}
