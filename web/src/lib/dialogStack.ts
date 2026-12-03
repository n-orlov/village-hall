// The open dialogs, oldest first. A dialog opened over another (the task dialog's Close confirmation over the task dialog)
// is the top one; only the top one answers Escape and the Tab trap, so Escape closes the confirmation and not both.
export class DialogStack {
  private open: symbol[] = [];

  /** Records a dialog as the newest; the token it is removed with. */
  push(): symbol {
    const token = Symbol('dialog');
    this.open.push(token);
    return token;
  }

  /** Forgets a dialog, wherever it stands in the stack. */
  remove(token: symbol): void {
    this.open = this.open.filter((t) => t !== token);
  }

  /** Whether `token` is the newest open dialog. */
  isTop(token: symbol): boolean {
    return this.open.length > 0 && this.open[this.open.length - 1] === token;
  }
}

export const dialogStack = new DialogStack();
