package features

import (
	"fmt"

	"github.com/cucumber/godog"
)

// registerCLINoteLsSteps adds the steps that keep the stdout of one command
// and compare it with the stdout of another.
func registerCLINoteLsSteps(sc *godog.ScenarioContext, h *harness) {
	sc.Step(`^I remember the stdout as "([^"]*)"$`, h.rememberStdout)
	sc.Step(`^stdout is the remembered "([^"]*)"$`, h.stdoutIsRemembered)
}

func (h *harness) rememberStdout(name string) error {
	if h.remembered == nil {
		h.remembered = map[string]string{}
	}
	h.remembered[name] = h.stdout
	return nil
}

func (h *harness) stdoutIsRemembered(name string) error {
	want, ok := h.remembered[name]
	if !ok {
		return fmt.Errorf("nothing is remembered as %q", name)
	}
	if h.stdout != want {
		return fmt.Errorf("stdout is %q, want the remembered %q", h.stdout, want)
	}
	return nil
}
