package features

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cucumber/godog"

	"github.com/n-orlov/village-hall/internal/store"
)

// listed splits a step's comma-separated list; an empty string lists nothing.
func listed(list string) []string {
	if list == "" {
		return nil
	}
	return strings.Split(list, ", ")
}

// grantsAre requires the grants, each as `handle kind role scope`, to be those
// listed, in handle order.
func (h *harness) grantsAre(ctx context.Context, list string) error {
	return h.withStore(func(s *store.Store) error {
		return requireStrings(ctx, s,
			`SELECT a.handle || ' ' || a.kind || ' ' || g.role || ' ' || g.scope FROM grants g JOIN actors a ON a.id = g.actor_id ORDER BY a.handle`,
			listed(list)...)
	})
}

// grantEventsAre requires one grant_added event for the grant of each listed
// person, made by actor under principal, whose data names the person, `admin`
// and `all`, and no other grant_added event.
func (h *harness) grantEventsAre(ctx context.Context, list, actor, principal string) error {
	var want []string
	for _, handle := range listed(list) {
		want = append(want, fmt.Sprintf(`%s %s %s {"handle":%q,"role":"admin","scope":"all"}`, actor, principal, handle, handle))
	}
	return h.withStore(func(s *store.Store) error {
		if err := requireStrings(ctx, s,
			`SELECT a.handle || ' ' || e.principal || ' ' || p.handle || ' ' || e.data FROM events e
				JOIN actors a ON a.id = e.actor_id JOIN grants g ON g.id = e.ref_id JOIN actors p ON p.id = g.actor_id
				WHERE e.type = 'grant_added' AND e.initiative_id IS NULL AND e.task_id IS NULL ORDER BY p.handle`, want...); err != nil {
			return err
		}
		all, err := stringsOf(ctx, s, `SELECT id FROM events WHERE type = 'grant_added'`)
		if err == nil && len(all) != len(want) {
			err = fmt.Errorf("%d grant_added events, want %d", len(all), len(want))
		}
		return err
	})
}

func (h *harness) firstStartRecorded(ctx context.Context) error {
	return h.withStore(func(s *store.Store) error {
		got, err := stringsOf(ctx, s, `SELECT id FROM first_start WHERE done_at > 0`)
		if err == nil && !slices.Equal(got, []string{"1"}) {
			err = fmt.Errorf("first_start holds %q, want one row", got)
		}
		return err
	})
}

func (h *harness) noRowForHandle(ctx context.Context, handle string) error {
	got, err := h.scalar(ctx, `SELECT CAST(COUNT(*) AS TEXT) FROM actors WHERE handle = ?`, handle)
	if err == nil && got != "0" {
		err = fmt.Errorf("%s actor rows hold the handle %q", got, handle)
	}
	return err
}

func (h *harness) keyLosesOwner(ctx context.Context, name string) error {
	n, err := h.exec(ctx, `UPDATE api_keys SET owner = NULL WHERE name = ?`, name)
	if err == nil && n != 1 {
		err = fmt.Errorf("%d keys are named %q", n, name)
	}
	return err
}

func registerFirstStartSteps(sc *godog.ScenarioContext, h *harness) {
	sc.Step(`^the board server is running on a free port with (BOARD_[A-Z_]+) set to "([^"]*)"$`, h.startServerWithVar)
	sc.Step(`^the board server is stopped and started again with (BOARD_[A-Z_]+) set to "([^"]*)"$`,
		func(ctx context.Context, name, value string) (context.Context, error) {
			endServer(h.server)
			return h.startServerWithVar(ctx, name, value)
		})
	sc.Step(`^the grants are "([^"]*)"$`, h.grantsAre)
	sc.Step(`^the grant_added events name "([^"]*)", made by "([^"]*)" under principal "([^"]*)"$`, h.grantEventsAre)
	sc.Step(`^the first start is recorded once$`, h.firstStartRecorded)
	sc.Step(`^no actor row holds the handle "([^"]*)"$`, h.noRowForHandle)
	sc.Step(`^the api_keys row "([^"]*)" loses its owner$`, h.keyLosesOwner)
}
