package features

import (
	"fmt"
	"os"
	"testing"
)

// TestMain removes the package's shared Postgres container (sharedPostgres)
// and gathers the coverage of the processes (gatherCoverage) once every test
// has ended.
func TestMain(m *testing.M) {
	code := m.Run()
	closeSharedPostgres()
	if err := gatherCoverage(os.Getenv("GOCOVERDIR")); err != nil {
		fmt.Fprintln(os.Stderr, "gathering the coverage files:", err)
		code = max(code, 1)
	}
	os.Exit(code)
}
