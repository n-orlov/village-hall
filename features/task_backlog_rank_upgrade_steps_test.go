package features

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cucumber/godog"

	"github.com/n-orlov/village-hall/internal/store"
)

// seedTasksAtVersion18 migrates the scenario's empty database to schema version
// 18, where tasks have no backlog_rank, and writes the initiative aa with one
// task for each ref, numbered 1, 2, 3 in the order given.
func (h *harness) seedTasksAtVersion18(ctx context.Context, refs []string) error {
	if err := h.emptyDatabase(); err != nil {
		return err
	}
	s, err := store.Open(h.dbURL)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.MigrateTo(ctx, 18); err != nil {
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
	if err := exec(`INSERT INTO initiatives (id, slug, title, created_by, created_at, next_task_seq) VALUES (?, 'aa', 'First', ?, 1, ?)`,
		"01SEEDINIT", "01SEEDACTOR", len(refs)+1); err != nil {
		return err
	}
	for i, ref := range refs {
		if want := fmt.Sprintf("aa-%d", i+1); ref != want {
			return fmt.Errorf("task %q must be %q: the seed numbers the tasks from 1", ref, want)
		}
		if err := exec(`INSERT INTO tasks (id, initiative_id, seq, title, created_by, created_at, updated_at) VALUES (?, '01SEEDINIT', ?, ?, ?, 1, 1)`,
			fmt.Sprintf("01SEEDTASK%d", i+1), i+1, "Task "+ref, "01SEEDACTOR"); err != nil {
			return err
		}
	}
	return nil
}

// responseListsTasksWithRanks requires the list in the response to hold exactly
// the refs, each with the backlog_rank at the same position in ranks.
func (h *harness) responseListsTasksWithRanks(refs []string, ranks []int64) error {
	var doc struct {
		Items []struct {
			Ref         string `json:"ref"`
			BacklogRank *int64 `json:"backlog_rank"`
		} `json:"items"`
	}
	if err := json.Unmarshal(h.api.body, &doc); err != nil {
		return fmt.Errorf("response %q: %w", h.api.body, err)
	}
	got := map[string]*int64{}
	for _, it := range doc.Items {
		got[it.Ref] = it.BacklogRank
	}
	if len(got) != len(refs) {
		return fmt.Errorf("the response lists %d tasks, want %d: %s", len(got), len(refs), h.api.body)
	}
	for i, ref := range refs {
		rank, ok := got[ref]
		if !ok || rank == nil || *rank != ranks[i] {
			return fmt.Errorf("task %s has backlog_rank %v, want %d: %s", ref, rank, ranks[i], h.api.body)
		}
	}
	return nil
}

func registerTaskBacklogRankUpgradeSteps(sc *godog.ScenarioContext, h *harness) {
	sc.Step(`^a database at schema version 18 holding the tasks "([^"]*)", "([^"]*)" and "([^"]*)"$`,
		func(ctx context.Context, a, b, c string) error { return h.seedTasksAtVersion18(ctx, []string{a, b, c}) })
	sc.Step(`^the response lists the tasks "([^"]*)", "([^"]*)" and "([^"]*)" with backlog_rank (\d+), (\d+) and (\d+)$`,
		func(a, b, c string, x, y, z int64) error {
			return h.responseListsTasksWithRanks(strings.Fields(a+" "+b+" "+c), []int64{x, y, z})
		})
}
