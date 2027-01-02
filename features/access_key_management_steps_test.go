package features

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/cucumber/godog"
)

// revokeKeyInBrowser revokes the key called name from the signed-in browser.
func (h *harness) revokeKeyInBrowser(ctx context.Context, name string) error {
	headers := map[string]string{"X-CSRF-Token": h.web.csrf, "Origin": "http://" + h.addr}
	err := h.sendBody(ctx, http.MethodPost, "/api/v1/keys/"+name+"/revoke", "application/json", headers, "")
	h.api.body = []byte(h.web.body)
	return err
}

// keyListIs requires the last response to list exactly the keys named, in that
// order.
func (h *harness) keyListIs(names string) error {
	var doc struct {
		Items []struct {
			Name string `json:"name"`
		} `json:"items"`
	}
	if err := json.Unmarshal(h.api.body, &doc); err != nil {
		return fmt.Errorf("response %q: %w", h.api.body, err)
	}
	got := make([]string, len(doc.Items))
	for i, k := range doc.Items {
		got[i] = k.Name
	}
	if strings.Join(got, ",") != names {
		return fmt.Errorf("the list holds %v, want %s", got, names)
	}
	return nil
}

// sendAs sends a request without a body with the key of that name.
func (h *harness) sendAs(ctx context.Context, st *keyOriginState, name, method, path string) error {
	key, err := h.keyNamed(st, name)
	if err != nil {
		return err
	}
	return h.sendKeyed(ctx, method, path, key, "claude@laptop", nil)
}

// registerKeyManagementSteps adds the steps about who manages keys; st holds the
// keys a scenario made.
func registerKeyManagementSteps(sc *godog.ScenarioContext, h *harness, st *keyOriginState) {
	sc.Step(`^I create the admin key "([^"]*)" of role "([^"]*)" owned by "([^"]*)"$`, func(ctx context.Context, name, role, owner string) error {
		return h.adminKey(ctx, st, name, owner+" --role "+role)
	})
	sc.Step(`^the browser revokes the key "([^"]*)"$`, h.revokeKeyInBrowser)
	sc.Step(`^the key "([^"]*)" lists the keys$`, func(ctx context.Context, name string) error {
		return h.sendAs(ctx, st, name, http.MethodGet, "/api/v1/keys")
	})
	sc.Step(`^the key "([^"]*)" revokes the key "([^"]*)"$`, func(ctx context.Context, name, other string) error {
		return h.sendAs(ctx, st, name, http.MethodPost, "/api/v1/keys/"+other+"/revoke")
	})
	sc.Step(`^the key "([^"]*)" gets (\d+) at its next request$`, func(ctx context.Context, name string, want int) error {
		if err := h.sendAs(ctx, st, name, http.MethodGet, "/readyz"); err != nil {
			return err
		}
		if h.status != want {
			return fmt.Errorf("the key %q got %d, want %d: %s", name, h.status, want, h.api.body)
		}
		return nil
	})
	sc.Step(`^the key "([^"]*)" is the client's key$`, func(name string) (err error) {
		h.key, err = h.keyNamed(st, name)
		return err
	})
	sc.Step(`^the key list is "([^"]*)"$`, h.keyListIs)
}
