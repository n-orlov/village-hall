package features

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cucumber/godog"
)

// ackEventHasData checks the data of the one lease_acked event the lease has:
// its ref, the task ref and on_close.
func (h *harness) ackEventHasData(ctx context.Context, ref, dataRef, task, onClose string) error {
	n, err := leaseNumber(ref)
	if err != nil {
		return err
	}
	raw, err := h.scalar(ctx, `SELECT e.data FROM events e JOIN leases l ON l.id = e.ref_id WHERE e.type = 'lease_acked' AND l.n = ?`, n)
	if err != nil {
		return fmt.Errorf("read the lease_acked event of %s: %w", ref, err)
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return fmt.Errorf("event data %q: %w", raw, err)
	}
	if fieldText(data["ref"]) != dataRef || fieldText(data["task"]) != task || fieldText(data["on_close"]) != onClose {
		return fmt.Errorf("lease_acked data of %s is %s, want ref %s, task %s, on_close %s", ref, raw, dataRef, task, onClose)
	}
	return nil
}

// rememberPath keeps the text at the response path under a name, for a later comparison.
func (h *harness) rememberPath(path, name string) error {
	got, ok, err := h.responsePath(path)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("the response %s has no %q", h.api.body, path)
	}
	if h.remembered == nil {
		h.remembered = map[string]string{}
	}
	h.remembered[name] = fieldText(got)
	return nil
}

// pathIsRemembered checks the text at the response path is the one kept under the name.
func (h *harness) pathIsRemembered(path, name string) error {
	want, ok := h.remembered[name]
	if !ok {
		return fmt.Errorf("nothing is remembered as %q", name)
	}
	return h.pathIs(path, want)
}

// eventTypeCount checks how many events of the type the database holds.
func (h *harness) eventTypeCount(ctx context.Context, want int, typ string) error {
	got, err := h.scalar(ctx, `SELECT count(*) FROM events WHERE type = ?`, typ)
	if err != nil {
		return err
	}
	if got != fmt.Sprint(want) {
		return fmt.Errorf("%s %s events in the database, want %d", got, typ, want)
	}
	return nil
}

func registerCloseAckSteps(sc *godog.ScenarioContext, h *harness) {
	sc.Step(`^I remember the response path "([^"]*)" as "([^"]*)"$`, h.rememberPath)
	sc.Step(`^the response path "([^"]*)" is the remembered "([^"]*)"$`, h.pathIsRemembered)
	sc.Step(`^there are (\d+) ([a-z_]+) events in the database$`, h.eventTypeCount)
	sc.Step(`^the lease_acked event of the lease "([^"]*)" has data ref "([^"]*)", task "([^"]*)" and on_close "([^"]*)"$`, h.ackEventHasData)
}
