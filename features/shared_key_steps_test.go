package features

import (
	"context"
	"fmt"

	"github.com/cucumber/godog"
)

// makeSharedKey makes the key of a scenario that is not about access: one with
// role (`operator`, or `admin` where the scenario manages keys through it) that
// is a delegate, and reads it back. Only a key with an owner takes that grant,
// so the server must have started once.
func (h *harness) makeSharedKey(ctx context.Context, name, role string) error {
	line := "vh admin keys create " + name + " --role " + role + " --delegate"
	if err := h.run(ctx, line); err != nil {
		return err
	}
	if h.exit != 0 {
		return fmt.Errorf("%s: exit %d: %s", line, h.exit, h.stderr)
	}
	got, err := h.scalar(ctx, `SELECT role || CASE WHEN delegate THEN ' delegate' ELSE '' END FROM api_keys WHERE name = ?`, name)
	if err != nil {
		return fmt.Errorf("read the shared key %q back: %w", name, err)
	}
	if want := role + " delegate"; got != want {
		return fmt.Errorf("the shared key %q is %q, want %q", name, got, want)
	}
	return nil
}

func registerSharedKeySteps(sc *godog.ScenarioContext, h *harness) {
	sc.Step(`^I make the shared key "([^"]*)"$`, func(ctx context.Context, name string) error {
		return h.makeSharedKey(ctx, name, "operator")
	})
	sc.Step(`^I make the shared admin key "([^"]*)"$`, func(ctx context.Context, name string) error {
		return h.makeSharedKey(ctx, name, "admin")
	})
}
