package features

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/cucumber/godog"

	"github.com/n-orlov/village-hall/internal/store"
)

// seedAsksAtVersion19 migrates the scenario's empty database to schema version
// 19, where an ask's options are a JSON list of strings, and writes the asks A1
// (open, two options), A2 (open, with a repeated, a padded and a multi-line
// option), A3 (answered) and A4 (open, a padded option whose unpadded text is no
// option).
func (h *harness) seedAsksAtVersion19(ctx context.Context) error {
	if err := h.emptyDatabase(); err != nil {
		return err
	}
	s, err := store.Open(h.dbURL)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.MigrateTo(ctx, 19); err != nil {
		return err
	}
	d := s.Dialect()
	exec := func(q string, args ...any) error {
		if _, err := s.Writer().ExecContext(ctx, d.Rebind(q), args...); err != nil {
			return fmt.Errorf("seed %q: %w", q, err)
		}
		return nil
	}
	if err := exec(`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES (?, ?, 'agent', 1, 1)`, "01SEEDACTOR", "seed@host"); err != nil {
		return err
	}
	for _, k := range []struct{ id, options, state string }{
		{"01K0000000000000000000000A", `["sqlite","postgres"]`, "open"},
		{"01K0000000000000000000000B", `["yes","  no, not yet  ","yes","first line\nsecond line","no, not yet"]`, "open"},
		{"01K0000000000000000000000C", `["yes","no"]`, "answered"},
		{"01K0000000000000000000000D", `["  maybe later  ","no"]`, "open"},
	} {
		if err := exec(`INSERT INTO asks (id, actor_id, question, options, state, created_at) VALUES (?, '01SEEDACTOR', 'Which?', ?, ?, 1)`,
			k.id, k.options, k.state); err != nil {
			return err
		}
	}
	return exec(`UPDATE asks SET answer = ?, answered_by = '01SEEDACTOR', channel = 'api', answered_at = 2 WHERE state = 'answered'`,
		"yes, but not before Friday")
}

// migratedAsk requires the ask ref in the listed asks to have the state, the
// options (a JSON list) and the answer, none when answer is empty.
func (h *harness) migratedAsk(ref, state, options, answer string) error {
	var doc struct {
		Items []struct {
			Ref     string   `json:"ref"`
			State   string   `json:"state"`
			Options []string `json:"options"`
			Answer  *string  `json:"answer"`
		} `json:"items"`
	}
	if err := json.Unmarshal(h.api.body, &doc); err != nil {
		return fmt.Errorf("response %q: %w", h.api.body, err)
	}
	var want []string
	if err := json.Unmarshal([]byte(options), &want); err != nil {
		return fmt.Errorf("options %q: %w", options, err)
	}
	for _, k := range doc.Items {
		if k.Ref != ref {
			continue
		}
		got := ""
		if k.Answer != nil {
			got = *k.Answer
		}
		if k.State != state || got != answer || !reflect.DeepEqual(k.Options, want) {
			return fmt.Errorf("ask %s = %s %q answer %q, want %s %q answer %q", ref, k.State, k.Options, got, state, want, answer)
		}
		return nil
	}
	return fmt.Errorf("the response lists no ask %s: %s", ref, h.api.body)
}

func registerStructuredAsksUpgradeSteps(sc *godog.ScenarioContext, h *harness) {
	sc.Step(`^a database at schema version 19 holding an open ask with string options, an open ask with a duplicate, a padded and a multi-line option, an answered ask and an open ask with only a padded option$`,
		h.seedAsksAtVersion19)
	sc.Step(`^the migrated ask "([^"]*)" is "([^"]*)" with the options '([^']*)' and no answer$`,
		func(ref, state, options string) error { return h.migratedAsk(ref, state, options, "") })
	sc.Step(`^the migrated ask "([^"]*)" is "([^"]*)" with the options '([^']*)' and the answer "([^"]*)"$`, h.migratedAsk)
}
