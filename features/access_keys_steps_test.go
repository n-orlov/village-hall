package features

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strings"

	"github.com/cucumber/godog"
)

// In the refusal steps a backtick stands for a double quote.

// holdsOnlyTheGrant takes every grant of handle away and gives them the one the
// flags of `vh admin grants add` describe.
func (h *harness) holdsOnlyTheGrant(ctx context.Context, handle, flags string) error {
	for _, line := range []string{"vh admin grants revoke " + handle, "vh admin grants add " + handle + " " + flags} {
		if err := h.run(ctx, line); err != nil {
			return err
		}
		if h.exit != 0 {
			return fmt.Errorf("%s: exit %d: %s", line, h.exit, h.stderr)
		}
	}
	return nil
}

// createKeyInBrowser sends POST /api/v1/keys from the signed-in browser, under
// an Idempotency-Key unless it is empty. Single quotes in body stand for double
// quotes.
func (h *harness) createKeyInBrowser(ctx context.Context, body, key string) error {
	headers := map[string]string{"X-CSRF-Token": h.web.csrf, "Origin": "http://" + h.addr}
	if key != "" {
		headers["Idempotency-Key"] = key
	}
	err := h.sendBody(ctx, http.MethodPost, "/api/v1/keys", "application/json", headers, strings.ReplaceAll(body, "'", `"`))
	h.api.body = []byte(h.web.body)
	return err
}

func (h *harness) listKeysInBrowser(ctx context.Context) error {
	err := h.send(ctx, http.MethodGet, "/api/v1/keys", "application/json", nil)
	h.api.body = []byte(h.web.body)
	return err
}

// keyCreatedData requires the data of the key_created event of the key called
// name to be the JSON object want, written with single quotes.
func (h *harness) keyCreatedData(ctx context.Context, name, want string) error {
	raw, err := h.scalar(ctx, `SELECT CAST(e.data AS TEXT) FROM events e JOIN api_keys k ON k.id = e.ref_id WHERE e.type = 'key_created' AND k.name = ?`, name)
	if err != nil {
		return err
	}
	var got, wanted map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		return fmt.Errorf("data %q: %w", raw, err)
	}
	if err := json.Unmarshal([]byte(strings.ReplaceAll(want, "'", `"`)), &wanted); err != nil {
		return fmt.Errorf("step %q: %w", want, err)
	}
	if !reflect.DeepEqual(got, wanted) {
		return fmt.Errorf("data is %s, want %s", raw, want)
	}
	return nil
}

func (h *harness) responseHasNone(a, b, c string) error {
	for _, path := range []string{a, b, c} {
		if err := h.pathIsAbsent(path); err != nil {
			return err
		}
	}
	return nil
}

// listLine requires the `vh admin keys list` line of the key called name to end,
// after the day it was made, with words.
func (h *harness) listLine(name, words string) error {
	line := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + ` brd_\S{8} active created \d{4}-\d\d-\d\d ` + regexp.QuoteMeta(words) + `$`)
	if !line.MatchString(h.stdout) {
		return fmt.Errorf("stdout %q has no line of %q ending %q", h.stdout, name, words)
	}
	return nil
}

func registerKeyGrantSteps(sc *godog.ScenarioContext, h *harness) {
	sc.Step(`^"([^"]*)" holds only the grant "([^"]*)"$`, h.holdsOnlyTheGrant)
	sc.Step(`^the browser creates the key "([^"]*)"(?: with the Idempotency-Key "([^"]*)")?$`, h.createKeyInBrowser)
	sc.Step(`^the browser lists the keys$`, h.listKeysInBrowser)
	sc.Step(`^the refusal says "([^"]*)"$`, func(want string) error { return h.problemDetailContains(strings.ReplaceAll(want, "`", `"`)) })
	sc.Step(`^stderr is one line saying "([^"]*)"$`, func(want string) error {
		want = strings.ReplaceAll(want, "`", `"`)
		if strings.Count(h.stderr, "\n") != 1 || !strings.Contains(h.stderr, want) {
			return fmt.Errorf("stderr %q is not one line containing %q", h.stderr, want)
		}
		return nil
	})
	sc.Step(`^the key_created data of "([^"]*)" is "([^"]*)"$`, h.keyCreatedData)
	sc.Step(`^the response has no "([^"]*)", "([^"]*)" or "([^"]*)"$`, h.responseHasNone)
	sc.Step(`^the list line of "([^"]*)" ends with "([^"]*)"$`, h.listLine)
}
