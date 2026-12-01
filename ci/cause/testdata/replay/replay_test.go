// Package replay runs feature files through Godog the way features/godog_test.go
// does, for ci/cause's replay tests (ci/cause/replay_test.go): each scenario is
// a subtest of TestFeatures, so go test names it as it names a feature
// scenario, and Godog writes its own JUnit beside. It lives under testdata, so
// `go test ./...` never runs it.
package replay

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

// TestFeatures runs the feature files of $REPLAY_FEATURES on the leg
// $REPLAY_LEG in the suites features/godog_test.go makes: the scenarios not
// tagged @serial, then the ones that are, so go test numbers a repeated name
// across both. The step `it is red on "<legs>"` fails on the comma-separated
// legs it names; `it is green` passes. With $REPLAY_GODOG_JUNIT set, Godog's
// JUnit formatter writes the first suite there and the second suite beside it,
// "-serial" before the extension, as ci/suite.sh has it.
func TestFeatures(t *testing.T) {
	dir := os.Getenv("REPLAY_FEATURES")
	if dir == "" {
		t.Skip("run by ci/cause/replay_test.go")
	}
	leg := os.Getenv("REPLAY_LEG")
	failed := false
	for i, tags := range []string{"~@serial", "@serial"} {
		format := "pretty"
		if path := os.Getenv("REPLAY_GODOG_JUNIT"); path != "" {
			if i > 0 {
				path = strings.TrimSuffix(path, filepath.Ext(path)) + "-serial" + filepath.Ext(path)
			}
			format += ",junit:" + path
		}
		suite := godog.TestSuite{
			ScenarioInitializer: func(sc *godog.ScenarioContext) {
				sc.Step(`^it is red on "([^"]*)"$`, func(legs string) error {
					for _, l := range strings.Split(legs, ",") {
						if l == leg {
							return fmt.Errorf("red on %s", leg)
						}
					}
					return nil
				})
				sc.Step(`^it is green$`, func() error { return nil })
			},
			Options: &godog.Options{
				Format:      format,
				Paths:       []string{dir},
				Strict:      true,
				Tags:        tags,
				Concurrency: 1,
				TestingT:    t,
			},
		}
		if suite.Run() != 0 {
			failed = true
		}
	}
	if failed {
		t.Fatal("godog feature suite failed")
	}
}
