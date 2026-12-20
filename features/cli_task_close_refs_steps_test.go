package features

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/cucumber/godog"
)

// registerCLITaskCloseRefsSteps adds the stderr line check the several-ref
// vh task close scenarios need.
func registerCLITaskCloseRefsSteps(sc *godog.ScenarioContext, h *harness) {
	sc.Step(`^stderr line (\d+) matches "([^"]*)"$`, h.stderrLineMatches)
}

func (h *harness) stderrLineMatches(n int, pattern string) error {
	lines := strings.Split(strings.TrimSuffix(h.stderr, "\n"), "\n")
	if n < 1 || n > len(lines) {
		return fmt.Errorf("stderr %q has %d lines, want a line %d", h.stderr, len(lines), n)
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return err
	}
	if !re.MatchString(lines[n-1]) {
		return fmt.Errorf("stderr line %d %q does not match %q", n, lines[n-1], pattern)
	}
	return nil
}

