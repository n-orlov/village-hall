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
	sc.Step(`^the backlog order of "([^"]*)" is "([^"]*)"$`, h.backlogOrderIs)
	sc.Step(`^the latest ([a-z_]+) event of "([^"]*)" has no data.([a-z_]+)$`, h.eventDataLacks)
}
