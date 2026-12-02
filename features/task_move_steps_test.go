package features

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/cucumber/godog"
)

func (h *harness) moveTask(ctx context.Context, ref, body, actor string) error {
	return h.sendTask(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(ref)+"/move", body, actor)
}

// backlogRankIs requires the stored backlog_rank of a task.
func (h *harness) backlogRankIs(ctx context.Context, ref string, want int64) error {
	got, err := h.scalar(ctx, `SELECT t.backlog_rank FROM tasks t JOIN initiatives i ON i.id = t.initiative_id
		WHERE i.slug || '-' || t.seq = ?`, ref)
	if err != nil {
		return fmt.Errorf("read the backlog_rank of %s: %w", ref, err)
	}
	if got != fmt.Sprint(want) {
		return fmt.Errorf("the backlog_rank of %s is %s, want %d", ref, got, want)
	}
	return nil
}

const stampQuery = `SELECT t.backlog_rank || '/' || t.updated_at FROM tasks t JOIN initiatives i ON i.id = t.initiative_id
	WHERE i.slug || '-' || t.seq = ?`

// noteStamp remembers the backlog_rank and updated_at of a task.
func (h *harness) noteStamp(ctx context.Context, ref string) error {
	got, err := h.scalar(ctx, stampQuery, ref)
	if err != nil {
		return fmt.Errorf("read the backlog_rank and updated_at of %s: %w", ref, err)
	}
	if h.api.stamps == nil {
		h.api.stamps = map[string]string{}
	}
	h.api.stamps[ref] = got
	return nil
}

// stampUnchanged requires the backlog_rank and updated_at of a task to be what
// noteStamp saw.
func (h *harness) stampUnchanged(ctx context.Context, ref string) error {
	got, err := h.scalar(ctx, stampQuery, ref)
	if err != nil {
		return fmt.Errorf("read the backlog_rank and updated_at of %s: %w", ref, err)
	}
	want, noted := h.api.stamps[ref]
	if !noted || got != want {
		return fmt.Errorf("the backlog_rank/updated_at of %s is %s, was %q", ref, got, want)
	}
	return nil
}

// allStamps reads ref=backlog_rank/updated_at of every task, in ref order.
func (h *harness) allStamps(ctx context.Context) (string, error) {
	db, err := h.openDB()
	if err != nil {
		return "", err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT i.slug || '-' || t.seq || '=' || t.backlog_rank || '/' || t.updated_at
		FROM tasks t JOIN initiatives i ON i.id = t.initiative_id ORDER BY i.slug, t.seq`)
	if err != nil {
		return "", fmt.Errorf("read the backlog stamps: %w", err)
	}
	defer rows.Close()
	var all []string
	for rows.Next() {
		var row string
		if err := rows.Scan(&row); err != nil {
			return "", fmt.Errorf("read a backlog stamp: %w", err)
		}
		all = append(all, row)
	}
	return strings.Join(all, ","), rows.Err()
}

// noteAllStamps remembers the backlog_rank and updated_at of every task.
func (h *harness) noteAllStamps(ctx context.Context) error {
	got, err := h.allStamps(ctx)
	if err != nil {
		return err
	}
	if got == "" {
		return fmt.Errorf("there is no task to note")
	}
	h.api.allStamps = got
	return nil
}

// allStampsUnchanged requires every task's backlog_rank and updated_at to be
// what noteAllStamps saw, and no task to have appeared or gone.
func (h *harness) allStampsUnchanged(ctx context.Context) error {
	got, err := h.allStamps(ctx)
	if err != nil {
		return err
	}
	if h.api.allStamps == "" || got != h.api.allStamps {
		return fmt.Errorf("the backlog stamps are %s, were %q", got, h.api.allStamps)
	}
	return nil
}

// taskAbsent requires no stored task to carry a ref.
func (h *harness) taskAbsent(ctx context.Context, ref string) error {
	got, err := h.scalar(ctx, `SELECT COUNT(*) FROM tasks t JOIN initiatives i ON i.id = t.initiative_id
		WHERE i.slug || '-' || t.seq = ?`, ref)
	if err != nil {
		return fmt.Errorf("count the tasks %s: %w", ref, err)
	}
	if got != "0" {
		return fmt.Errorf("%s tasks %s exist, want none", got, ref)
	}
	return nil
}

// backlogOrderIs requires the refs of an initiative's tasks, lowest backlog_rank
// first, to be the list given.
func (h *harness) backlogOrderIs(ctx context.Context, slug, want string) error {
	var got []string
	for i := 0; i < len(strings.Split(want, ",")); i++ {
		ref, err := h.scalar(ctx, `SELECT i.slug || '-' || t.seq FROM tasks t JOIN initiatives i ON i.id = t.initiative_id
			WHERE i.slug = ? ORDER BY t.backlog_rank, t.seq LIMIT 1 OFFSET `+fmt.Sprint(i), slug)
		if err != nil {
			return fmt.Errorf("read place %d of %s: %w", i+1, slug, err)
		}
		got = append(got, ref)
	}
	if strings.Join(got, ",") != want {
		return fmt.Errorf("the backlog order of %s is %s, want %s", slug, strings.Join(got, ","), want)
	}
	return nil
}

// eventDataLacks requires the newest event of a type on a task to carry no key.
func (h *harness) eventDataLacks(ctx context.Context, typ, ref, key string) error {
	data, err := h.latestEventData(ctx, typ, ref)
	if err != nil {
		return err
	}
	if v, ok := data[key]; ok {
		return fmt.Errorf("data.%s is %v, want it absent", key, v)
	}
	return nil
}

func registerTaskMoveSteps(sc *godog.ScenarioContext, h *harness) {
	sc.Step(`^I move the task "([^"]*)" with body "([^"]*)" as actor "([^"]*)"$`, h.moveTask)
	sc.Step(`^I move the task "([^"]*)" without a body as actor "([^"]*)"$`, func(ctx context.Context, ref, actor string) error {
		return h.moveTask(ctx, ref, "", actor)
	})
	sc.Step(`^the task "([^"]*)" has the stored backlog_rank (-?\d+)$`, h.backlogRankIs)
	sc.Step(`^I note the backlog_rank and updated_at of the task "([^"]*)"$`, h.noteStamp)
	sc.Step(`^the backlog_rank and updated_at of the task "([^"]*)" are unchanged$`, h.stampUnchanged)
	sc.Step(`^I note the backlog_rank and updated_at of every task$`, h.noteAllStamps)
	sc.Step(`^the backlog_rank and updated_at of every task are unchanged$`, h.allStampsUnchanged)
	sc.Step(`^no task "([^"]*)" exists$`, h.taskAbsent)
	sc.Step(`^the backlog order of "([^"]*)" is "([^"]*)"$`, h.backlogOrderIs)
	sc.Step(`^the latest ([a-z_]+) event of "([^"]*)" has no data.([a-z_]+)$`, h.eventDataLacks)
}
