package features

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/cucumber/godog"

	"github.com/n-orlov/village-hall/internal/auth"
	"github.com/n-orlov/village-hall/internal/store"
)

// accessData is every row a `vh admin grants` command may write, as text.
var accessData = []string{
	`SELECT handle || ' ' || kind || ' ' || CAST(last_seen_at AS TEXT) FROM actors ORDER BY handle`,
	`SELECT id || ' ' || actor_id || ' ' || role || ' ' || scope FROM grants ORDER BY id`,
	`SELECT grant_id || ' ' || member FROM grant_members ORDER BY grant_id, member`,
	`SELECT id FROM events ORDER BY id`,
}

func (h *harness) readAccessData(ctx context.Context) ([]string, error) {
	var out []string
	err := h.withStore(func(s *store.Store) error {
		for _, q := range accessData {
			rows, err := stringsOf(ctx, s, q)
			if err != nil {
				return err
			}
			out = append(append(out, q), rows...)
		}
		return nil
	})
	return out, err
}

// scopeText is a scope as the steps write it: `all`, or the kind and its members.
func scopeText(kind string, members ...[]string) string {
	if all := slices.Concat(members...); len(all) > 0 {
		return kind + " " + strings.Join(all, ",")
	}
	return kind
}

// grantEventsRead requires the grant events of the database, in order, to be
// those listed, as `type handle role scope`. Each must have no initiative or
// task, be made by an agent row that is no person, under `admin-cli`, and name a
// grant of the person its data names.
func (h *harness) grantEventsRead(ctx context.Context, list string) error {
	var got []string
	grantsOf := map[string]string{}
	err := h.withStore(func(s *store.Store) error {
		rows, err := s.Reader().QueryContext(ctx, `SELECT e.type, COALESCE(e.initiative_id, ''), COALESCE(e.task_id, ''),
			a.handle, a.kind, e.principal, e.ref_id, e.data FROM events e JOIN actors a ON a.id = e.actor_id
			WHERE e.type IN ('grant_added', 'grant_removed') ORDER BY e.n`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var typ, initiative, task, actor, kind, principal, ref, raw string
			if err := rows.Scan(&typ, &initiative, &task, &actor, &kind, &principal, &ref, &raw); err != nil {
				return err
			}
			who := strings.Join([]string{initiative, task, actor, kind, principal}, "|")
			if who != "||system:admin-cli|agent|admin-cli" {
				return fmt.Errorf("%s event has initiative|task|actor|kind|principal %s", typ, who)
			}
			var data struct {
				Handle, Role, Scope string
				Initiatives, Tags   []string
			}
			if err := json.Unmarshal([]byte(raw), &data); err != nil {
				return fmt.Errorf("data %q: %w", raw, err)
			}
			if other, ok := grantsOf[ref]; ok && other != data.Handle {
				return fmt.Errorf("grant %s is of %s and of %s", ref, other, data.Handle)
			}
			grantsOf[ref] = data.Handle
			got = append(got, strings.Join([]string{typ, data.Handle, data.Role, scopeText(data.Scope, data.Initiatives, data.Tags)}, " "))
		}
		return rows.Err()
	})
	if want := strings.Split(list, "; "); err == nil && !slices.Equal(got, want) {
		err = fmt.Errorf("grant events are %q, want %q", got, want)
	}
	return err
}

// removeGrantOf runs `vh admin grants remove` on the one grant of handle with
// the role.
func (h *harness) removeGrantOf(ctx context.Context, handle, role string) error {
	id, err := h.scalar(ctx, `SELECT g.id FROM grants g JOIN actors a ON a.id = g.actor_id WHERE a.handle = ? AND g.role = ?`, handle, role)
	if err != nil {
		return err
	}
	return h.run(ctx, "vh admin grants remove "+id)
}

// listedBy splits a step's list at its semicolons; an empty string lists nothing.
func listedBy(list string) []string {
	if list == "" {
		return nil
	}
	return strings.Split(list, "; ")
}

// grantLines requires the printed lines, without the grant id each starts with.
func (h *harness) grantLines(list string) error {
	var got []string
	for _, line := range strings.Split(strings.TrimSuffix(h.stdout, "\n"), "\n") {
		_, rest, _ := strings.Cut(line, " ")
		got = append(got, rest)
	}
	if want := strings.Split(list, "; "); !slices.Equal(got, want) {
		return fmt.Errorf("stdout lines are %q, want %q", got, want)
	}
	return nil
}

func (h *harness) listedJSONGrants(list string) error {
	var doc struct {
		Grants []auth.Grant `json:"grants"`
	}
	if err := json.Unmarshal([]byte(h.stdout), &doc); err != nil {
		return fmt.Errorf("stdout %q: %w", h.stdout, err)
	}
	var got []string
	for _, g := range doc.Grants {
		if g.ID == "" || g.CreatedAt.IsZero() || g.CreatedBy != "admin-cli" {
			return fmt.Errorf("grant %+v lacks its id, time or maker", g)
		}
		got = append(got, strings.Join([]string{g.Handle, g.Role, scopeText(g.Scope, g.Initiatives, g.Tags)}, " "))
	}
	if want := listedBy(list); !slices.Equal(got, want) {
		return fmt.Errorf("listed grants are %q, want %q", got, want)
	}
	return nil
}

func registerGrantSteps(sc *godog.ScenarioContext, h *harness) {
	var remembered []string
	sc.Step(`^the initiative "([^"]*)" exists for a grant$`, func(ctx context.Context, slug string) error {
		_, err := h.exec(ctx, `INSERT INTO initiatives (id, slug, title, description, status, created_by, created_at)
			SELECT ?, ?, ?, '', 'open', id, 1 FROM actors WHERE handle = 'boss'`, "IN-"+slug, slug, slug)
		return err
	})
	sc.Step(`^the actor row "([^"]*)" is of kind "([^"]*)"$`, func(ctx context.Context, handle, want string) error {
		got, err := h.scalar(ctx, `SELECT kind FROM actors WHERE handle = ?`, handle)
		if err == nil && got != want {
			err = fmt.Errorf("%s is of kind %q, want %q", handle, got, want)
		}
		return err
	})
	sc.Step(`^the actor row "([^"]*)" was last seen at (\d+)$`, func(ctx context.Context, handle, want string) error {
		got, err := h.scalar(ctx, `SELECT CAST(last_seen_at AS TEXT) FROM actors WHERE handle = ?`, handle)
		if err == nil && got != want {
			err = fmt.Errorf("%s was last seen at %s, want %s", handle, got, want)
		}
		return err
	})
	sc.Step(`^stdout contains the text "([^"]*)"$`, func(want string) error {
		if !strings.Contains(h.stdout, want) {
			return fmt.Errorf("stdout is %q, want it to hold %q", h.stdout, want)
		}
		return nil
	})
	sc.Step(`^the grant events are "([^"]*)"$`, h.grantEventsRead)
	sc.Step(`^I remove the grant of "([^"]*)" with the role "([^"]*)"$`, h.removeGrantOf)
	sc.Step(`^the grant lines are "([^"]*)"$`, h.grantLines)
	sc.Step(`^the listed JSON grants are "([^"]*)"$`, h.listedJSONGrants)
	sc.Step(`^the access data is remembered$`, func(ctx context.Context) (err error) {
		remembered, err = h.readAccessData(ctx)
		return err
	})
	sc.Step(`^the access data is unchanged$`, func(ctx context.Context) error {
		got, err := h.readAccessData(ctx)
		if err == nil && !slices.Equal(got, remembered) {
			err = fmt.Errorf("access data is %q, was %q", got, remembered)
		}
		return err
	})
}
