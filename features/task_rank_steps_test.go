package features

import (
	"context"
	"fmt"

	"github.com/cucumber/godog"
)

// setBacklogRank writes a task's rank directly, as the setup of a scenario that
// needs ranks the create route alone never produces.
func (h *harness) setBacklogRank(ctx context.Context, ref string, rank int64) error {
	n, err := h.exec(ctx, `UPDATE tasks SET backlog_rank = ? WHERE id = (SELECT t.id FROM tasks t
		JOIN initiatives i ON i.id = t.initiative_id WHERE i.slug || '-' || t.seq = ?)`, rank, ref)
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("task %q: %d rows updated, want 1", ref, n)
	}
	return nil
}

// taskRanksAboveItsInitiative requires the task's backlog_rank to exceed that of
// every other task of the initiative, and the initiative to hold another task.
func (h *harness) taskRanksAboveItsInitiative(ctx context.Context, ref, slug string) error {
	got, err := h.scalar(ctx, `SELECT count(*) || '/' || sum(CASE WHEN t.backlog_rank < (SELECT n.backlog_rank FROM tasks n
		JOIN initiatives j ON j.id = n.initiative_id WHERE j.slug || '-' || n.seq = ?) THEN 1 ELSE 0 END)
		FROM tasks t JOIN initiatives i ON i.id = t.initiative_id WHERE i.slug = ? AND i.slug || '-' || t.seq <> ?`, ref, slug, ref)
	if err != nil {
		return err
	}
	var others, below int
	if _, err := fmt.Sscanf(got, "%d/%d", &others, &below); err != nil {
		return fmt.Errorf("read the counts %q: %w", got, err)
	}
	if others == 0 || others != below {
		return fmt.Errorf("task %s is above %d of the %d other tasks of %s", ref, below, others, slug)
	}
	return nil
}

func registerTaskRankSteps(sc *godog.ScenarioContext, h *harness) {
	sc.Step(`^the backlog_rank of the task "([^"]*)" is set to (\d+) in the database$`, h.setBacklogRank)
	sc.Step(`^the task "([^"]*)" has a backlog_rank above every other task of "([^"]*)"$`, h.taskRanksAboveItsInitiative)
}
