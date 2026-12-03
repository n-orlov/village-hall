// The close guard of a dialog that holds a form (PRD R9): every way out of the dialog (Cancel, the close button, Escape, the
// backdrop, Back) asks the guard first. A clean form lets the dialog close at once; a dirty one is asked "Discard changes"
// inside the dialog instead, and only Discard closes it. The form attaches its dirty test and its question; the dialog, the
// close button and the history host call `request` or `blocks`. No DOM, no Svelte.

/** What a form gives the guard. */
export interface GuardedForm {
  /** Whether closing now would lose something. */
  dirty: () => boolean;
  /** Shows the question "Discard changes?" in the dialog. */
  ask: () => void;
}

export class CloseGuard {
  private form: GuardedForm | undefined;

  /** Attaches the form; the returned function detaches it again (only if it is still the attached one). */
  attach(form: GuardedForm): () => void {
    this.form = form;
    return () => {
      if (this.form === form) this.form = undefined;
    };
  }

  /** Whether a form is attached and has something to lose. */
  blocks(): boolean {
    return this.form?.dirty() === true;
  }

  /** Closes through `close` when nothing would be lost; otherwise asks the question and does not close. True when it closed. */
  request(close: () => void): boolean {
    if (this.form?.dirty() === true) {
      this.form.ask();
      return false;
    }
    close();
    return true;
  }
}
