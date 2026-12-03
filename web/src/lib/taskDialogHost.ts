// The history logic of a task dialog that a view shows over itself (the Timeline's task preview). One place owns it:
//
// - the `task=<ref>` fragment parameter (what a deep link, a reload and Forward carry to open the dialog again);
// - the history entry that opening pushes, so that Back closes the dialog, and the flag in `history.state` that tells
//   such a pushed dialog from a deep-linked one (the flag survives a reload);
// - closing: Back when the dialog sits on a pushed entry, otherwise the parameter is dropped from the fragment in place,
//   so Back still leaves the view.
// A view builds its fragment with `withTaskParam` / reads it with `taskFromQuery`, and routes open, close and the
// fragment's changes through a `TaskDialogHost`; it keeps none of this itself.

import { CloseGuard } from './closeGuard';
import { pushHash, replaceHash, type EntryHistory, type PushWindow } from './historyEntry';

/** The fragment parameter that names the task the dialog shows. */
export const TASK_PARAM = 'task';
/** The flag a pushed dialog's history entry carries in `history.state`. */
export const PUSHED_FLAG = 'preview';
/** The longest task ref the fragment's `task` is taken for: anything longer is not a ref. */
export const TASK_REF_MAX = 128;

/** The task a query names, or undefined when `task` is missing, blank or too long to be a ref. */
export function taskFromQuery(query: string): string | undefined {
  const task = new URLSearchParams(query).get(TASK_PARAM)?.trim() ?? '';
  return task === '' || task.length > TASK_REF_MAX ? undefined : task;
}

/** `params` with the task set when there is one (and left alone when there is not). */
export function withTaskParam(params: URLSearchParams, task: string | undefined): URLSearchParams {
  if (task !== undefined) params.set(TASK_PARAM, task);
  return params;
}

/** Whether the history entry shown was pushed for a dialog (it carries the flag), rather than reached by a link. */
export function dialogPushed(state: unknown): boolean {
  return typeof state === 'object' && state !== null && (state as Record<string, unknown>)[PUSHED_FLAG] === true;
}

/** The slice of `Window` the host uses: tests pass a fake. */
export interface HostWindow extends PushWindow {
  readonly history: PushWindow['history'] & { back: () => void; forward: () => void };
}

/** What a view gives its host. */
export interface HostOptions {
  /** The view's fragment for the dialog on `task` (none: the dialog closed), with the filter and the window it shows. */
  hashFor: (task: string | undefined) => string;
  /** The dialog's task changed (opened, closed in place, or followed by the history): the view shows or hides it. */
  changed: (task: string | undefined) => void;
  /** The view saves what it displays to the entry being left, just before a new one is pushed. */
  beforePush?: () => void;
}

export class TaskDialogHost {
  private task: string | undefined;
  /** Set by `close`, so the Back it makes is not asked about again. */
  private leaving = false;
  /** The dialog's form attaches here: Back on a dirty form is undone and asks "Discard changes" instead of closing. */
  readonly guard = new CloseGuard();

  constructor(
    private readonly options: HostOptions,
    initial?: string,
    private readonly win: HostWindow = window,
  ) {
    this.task = initial;
  }

  /** The task the dialog shows now, or undefined when it is closed. */
  get current(): string | undefined {
    return this.task;
  }

  /** Opens the dialog on `ref` on a new history entry, so Back closes it. A second open while one is open is ignored. */
  open(ref: string): void {
    if (this.task !== undefined) return;
    this.options.beforePush?.();
    this.task = ref;
    pushHash(this.options.hashFor(ref), { [PUSHED_FLAG]: true }, this.win);
    this.options.changed(ref);
  }

  /** Closes the dialog: Back from a pushed entry, or the parameter dropped in place from a deep-linked one. */
  close(): void {
    if (dialogPushed(this.win.history.state)) {
      this.leaving = true;
      this.win.history.back();
      return;
    }
    this.task = undefined;
    replaceHash(this.options.hashFor(undefined), this.win.history as EntryHistory);
    this.options.changed(undefined);
  }

  /** The fragment changed (Back, Forward, a hand edit): the dialog follows the task it names. */
  follow(task: string | undefined): void {
    if (task === this.task) return;
    if (task === undefined && !this.leaving && this.guard.blocks()) {
      // Back from a dirty form: go forward to the dialog's entry again and ask, rather than lose what was typed.
      this.win.history.forward();
      this.guard.request(() => undefined);
      return;
    }
    this.leaving = false;
    this.task = task;
    this.options.changed(task);
  }
}
