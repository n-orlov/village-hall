// The Backlog view's grouping and chips (PRD R5, SPEC 11): the rank-ordered tasks the server returns, grouped by initiative
// in the order they come, and the chip that says why a tile is not ready.
import { errorText, Fetches } from './fetches';
import type { TaskListItem } from './initiatives';
import type { Live } from './live';
import { affectsTasks, type TasksApi } from './tasks';

/** The page size of the backlog read: as large as the API allows, so a refresh of a long backlog is one call. */
const BACKLOG_PAGE = '1000';

/** The read of the Backlog: the open tasks that are ready, in backlog order (initiative creation order, then rank). */
export function backlogQuery(): URLSearchParams {
  return new URLSearchParams({ ready: 'true', sort: 'rank', status: 'open', limit: BACKLOG_PAGE });
}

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

/** What the Backlog view shows: the ready tasks in server order, whether the first read is out, and why a read failed. */
export interface BacklogState {
  tasks: TaskListItem[];
  loading: boolean;
  error: string | undefined;
}

type BacklogApi = Pick<TasksApi, 'listQuery'>;

export class BacklogStore {
  private current: BacklogState = { tasks: [], loading: true, error: undefined };
  private readonly fetches = new Fetches();

  constructor(
    private readonly api: BacklogApi,
    private readonly onChange: (state: BacklogState) => void,
  ) {}

  get state(): BacklogState {
    return this.current;
  }

  private set(patch: Partial<BacklogState>): void {
    this.current = { ...this.current, ...patch };
    this.onChange(this.current);
  }

  private async read(quiet: boolean): Promise<void> {
    const ticket = this.fetches.begin(quiet);
    if (!quiet) this.set({ loading: true });
    let outcome: Partial<BacklogState>;
    try {
      outcome = { tasks: await this.api.listQuery(backlogQuery()), error: undefined };
    } catch (e) {
      outcome = { error: errorText(e) };
    }
    const shown = this.fetches.end(ticket) ? outcome : {};
    this.set({ ...shown, loading: this.fetches.busy });
  }

  /** Reads the backlog, showing the skeleton until it lands; of overlapping reads the newest outcome to land is shown. */
  load(): Promise<void> {
    return this.read(false);
  }

  /**
   * Reads it again for a live event: the tiles stay on screen (no `loading`, so scroll and focus hold), a task that left the
   * backlog just goes, and a failed read keeps what was shown and says why in the inline error.
   */
  refresh(): Promise<void> {
    return this.read(true);
  }
}

/** Whether a live event can change the backlog: any event that names a task or an initiative, but a note, a milestone or a recorded check. */
export function affectsBacklog(event: { type: string; task?: string }): boolean {
  return affectsTasks(event);
}

/** Refreshes the Backlog on each burst of events `affectsBacklog` admits (and on a reset or reconnect); returns the unsubscribe. */
export function watchBacklog(live: Pick<Live, 'subscribe'>, refresh: () => unknown): () => void {
  return live.subscribe(affectsBacklog, refresh);
}
