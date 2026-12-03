// The Backlog view's grouping and chips (PRD R5, SPEC 11): the rank-ordered tasks the server returns, grouped by initiative
// in the order they come, and the chip that says why a tile is not ready.
import type { TaskListItem } from './initiatives';

/** The chip on a tile that is not ready: why it is not, or `watch` for a watch task. */
export type BacklogChip = 'active' | 'asking' | 'stranded' | 'blocked' | 'watch';

/** The tasks of one initiative, in the order the server gave them. */
export interface BacklogGroup {
  /** The initiative's slug, which the group heading links to. */
  initiative: string;
  tasks: TaskListItem[];
}

/** The initiatives of a task list in the order each first appears, each holding its tasks in list order. A group has at least one task. */
export function groupByInitiative(tasks: readonly TaskListItem[]): BacklogGroup[] {
  const groups = new Map<string, BacklogGroup>();
  for (const task of tasks) {
    let group = groups.get(task.initiative);
    if (group === undefined) {
      group = { initiative: task.initiative, tasks: [] };
      groups.set(task.initiative, group);
    }
    group.tasks.push(task);
  }
  return [...groups.values()];
}

/** Whether the task's attention list holds a reason. */
function attends(task: TaskListItem, reason: 'stranded' | 'asking'): boolean {
  return task.attention.some((entry) => entry.reason === reason);
}

/**
 * The chip of a tile: `watch` for a watch task; otherwise the first of active (a live lease), asking (an open ask), stranded
 * (an unacknowledged expired lease) and blocked that applies; none for a task with no reason.
 */
export function chipOf(task: TaskListItem): BacklogChip | undefined {
  if (task.kind === 'watch') return 'watch';
  if (task.active === true) return 'active';
  if (attends(task, 'asking')) return 'asking';
  if (attends(task, 'stranded')) return 'stranded';
  if (task.blocked === true) return 'blocked';
  return undefined;
}
