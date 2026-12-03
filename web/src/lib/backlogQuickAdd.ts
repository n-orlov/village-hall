// The Backlog's quick-add box (PRD R6, SPEC 11): a title and an initiative become a work task, filed with `POST /tasks`.
import type { InitiativeListItem, TaskListItem } from './initiatives';
import { errorText } from './fetches';
import type { TaskCreate } from './newTask';
import type { TasksApi } from './tasks';

/** The initiative the box starts on: the built-in inbox, which every board has. */
export const QUICK_ADD_INITIATIVE = 'inbox';

/** What the field says for an empty title. */
export const EMPTY_TITLE_ERROR = 'Enter a title for the task.';

/** The body of `POST /tasks` for a title typed in the box: the trimmed title as a work task of the initiative; undefined for a blank title. */
export function quickAddBody(initiative: string, title: string): TaskCreate | undefined {
  const text = title.trim();
  return text === '' ? undefined : { initiative, title: text, kind: 'work' };
}

/**
 * The slugs the select offers: the inbox first, then the open initiatives in the order given, and `chosen` when the list does not
 * name it (an initiative closed behind the page stays chosen until another is picked).
 */
export function quickAddOptions(open: readonly string[], chosen: string): string[] {
  return [...new Set([QUICK_ADD_INITIATIVE, ...open, chosen])];
}

/** The slugs of the open initiatives. */
export function openSlugs(list: readonly Pick<InitiativeListItem, 'slug'>[]): string[] {
  return list.map((initiative) => initiative.slug);
}

/** What the box shows: whether a request is out, the field's own error, and a refusal's message. */
export interface QuickAddState {
  busy: boolean;
  /** The title field's error: set by an empty title, cleared by the next one that is not. */
  titleError: string | undefined;
  /** Why the server refused, or why the request failed. */
  error: string | undefined;
}

/** What a submit came to: `filed` with the task, `empty` (nothing sent), `busy` (another request is out) or `refused`. */
export type QuickAddOutcome = { kind: 'filed'; task: TaskListItem } | { kind: 'empty' } | { kind: 'busy' } | { kind: 'refused' };

type QuickAddApi = Pick<TasksApi, 'create'>;

export class QuickAddStore {
  private current: QuickAddState = { busy: false, titleError: undefined, error: undefined };

  constructor(
    private readonly api: QuickAddApi,
    private readonly onChange: (state: QuickAddState) => void,
  ) {}

  get state(): QuickAddState {
    return this.current;
  }

  private set(patch: Partial<QuickAddState>): void {
    this.current = { ...this.current, ...patch };
    this.onChange(this.current);
  }

  /** The title was edited: its error goes, the refusal stays until the next request. */
  edited(): void {
    if (this.current.titleError !== undefined) this.set({ titleError: undefined });
  }

  /**
   * Files the title in the initiative. A blank title sends nothing and sets the field's error; while a request is out another submit
   * is ignored; a refusal or failure sets `error` and files nothing, so the caller keeps the title.
   */
  async submit(initiative: string, title: string): Promise<QuickAddOutcome> {
    if (this.current.busy) return { kind: 'busy' };
    const body = quickAddBody(initiative, title);
    if (body === undefined) {
      this.set({ titleError: EMPTY_TITLE_ERROR, error: undefined });
      return { kind: 'empty' };
    }
    this.set({ busy: true, titleError: undefined, error: undefined });
    try {
      const task = (await this.api.create(body)) as TaskListItem;
      this.set({ busy: false });
      return { kind: 'filed', task };
    } catch (e) {
      this.set({ busy: false, error: errorText(e) });
      return { kind: 'refused' };
    }
  }
}
