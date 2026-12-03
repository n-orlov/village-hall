// The history entry of a dialog that a page opens over itself without changing what the fragment names (the task page's
// Edit dialog). Opening pushes a copy of the current entry, at the same fragment, that carries a flag in `history.state`,
// so Back closes the dialog instead of leaving the page. Back on a form with unsaved changes is undone (Forward to the
// dialog's entry again) and asks the form's guard "Discard changes" instead; Discard, Cancel and Save and close go Back
// for real. The page routes open, close and every popstate through a `DialogEntry`; it keeps none of this itself.

import { CloseGuard } from './closeGuard';
import { pushHash } from './historyEntry';
import type { HostWindow } from './taskDialogHost';

/** The slice of `Window` a `DialogEntry` uses: tests pass a fake. */
export interface EntryWindow extends HostWindow {
  readonly location: { readonly hash: string };
}

/** Whether `state` is a history entry pushed for the dialog `flag`. */
export function entryFlagged(state: unknown, flag: string): boolean {
  return typeof state === 'object' && state !== null && (state as Record<string, unknown>)[flag] === true;
}

export class DialogEntry {
  private shown = false;
  /** Set by `close`, so the Back it makes is not asked about again. */
  private leaving = false;
  /** The dialog's form attaches here; the dialog asks it on Escape and the backdrop, and `follow` asks it on Back. */
  readonly guard = new CloseGuard();

  constructor(
    /** The key of the flag the dialog's entry carries in `history.state`. */
    private readonly flag: string,
    /** The dialog opened (true) or closed (false): the page shows or hides it. */
    private readonly changed: (open: boolean) => void,
    private readonly win: EntryWindow = window,
  ) {}

  /** Whether the dialog is open. */
  get open(): boolean {
    return this.shown;
  }

  /** Opens the dialog on a new entry at the same fragment, so Back closes it. A second open while it is open is ignored. */
  show(): void {
    if (this.shown) return;
    this.shown = true;
    this.leaving = false;
    pushHash(this.win.location.hash, { [this.flag]: true }, this.win);
    this.changed(true);
  }

  /** Closes the dialog: Back from its own entry, or at once when it is not on one (its entry was left some other way). */
  close(): void {
    if (!this.shown) return;
    if (entryFlagged(this.win.history.state, this.flag)) {
      this.leaving = true;
      this.win.history.back();
      return;
    }
    this.shown = false;
    this.changed(false);
  }

  /**
   * A popstate (Back, Forward, or a script push). Leaving the dialog's entry closes the dialog, unless its form is dirty.
   * Coming back to such an entry later (Forward) does not open the dialog again: the page opens it only through `show`.
   */
  follow(): void {
    if (!this.shown || entryFlagged(this.win.history.state, this.flag)) return;
    if (!this.leaving && this.guard.blocks()) {
      // Back from a dirty form: go Forward to the dialog's entry again and ask, rather than lose what was typed.
      this.win.history.forward();
      this.guard.request(() => undefined);
      return;
    }
    this.leaving = false;
    this.shown = false;
    this.changed(false);
  }
}
