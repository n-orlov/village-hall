// The loading rule the list pages share (SPEC 11): a list is loading while ANY loading fetch of it is
// pending, the first or a reload after a create or a revoke, and only once every one of them has
// succeeded or failed is it not. A live refresh is a quiet fetch: it takes part in newest-wins but
// never holds the loading state, so refreshes that keep overlapping (events arriving faster than a
// read lands) cannot keep a list on its skeleton after its own load has landed. Fetches can overlap (a create submitted while the first fetch is
// still out) and can land out of order; the outcome of a fetch that lands after a newer one has
// already landed is stale and is dropped, so the page never goes back to an older list.

/** What of a landed fetch's outcome is shown (see `Fetches.settle`). */
export interface Settled {
  /** The rows it read are the newest successful answer. */
  data: boolean;
  /** The error shown is cleared: no newer failure has landed. */
  clearsError: boolean;
  /** The failure is the newest outcome and is reported. */
  error: boolean;
}

export class Fetches {
  private readonly loading = new Set<number>();
  private started = 0;
  private landed = 0;
  private landedOk = 0;
  private landedFailed = 0;

  /** Records that a fetch started, a loading one unless `quiet`; the ticket is what `end` takes when it lands. */
  begin(quiet = false): number {
    this.started += 1;
    if (!quiet) this.loading.add(this.started);
    return this.started;
  }

  /** Records that the fetch with `ticket` landed (worked or failed); whether its outcome is to be shown. */
  end(ticket: number): boolean {
    this.loading.delete(ticket);
    const newest = ticket > this.landed;
    if (newest) this.landed = ticket;
    return newest;
  }

  /**
   * Records that the fetch with `ticket` landed and says what of its outcome is to be shown, keeping the answers apart from the
   * failures (`end` lets a failed fetch advance the one mark an older, successful answer is judged by). A success is shown unless
   * a newer success has landed (`data`), and clears the error shown only when no newer failure is behind it (`clearsError`); a
   * failure is shown (`error`) only when neither a newer success nor a newer failure has landed, so a failed live refresh can
   * never discard the answer of an older read that lands after it. A fetch that is `current` no longer (read under a filter
   * since replaced) only stops being pending: it moves no mark.
   */
  settle(ticket: number, ok: boolean, current = true): Settled {
    this.loading.delete(ticket);
    const none = { data: false, clearsError: false, error: false };
    if (!current) return none;
    if (ok) {
      if (ticket <= this.landedOk) return none;
      this.landedOk = ticket;
      return { data: true, clearsError: ticket > this.landedFailed, error: false };
    }
    if (ticket <= this.landedOk || ticket <= this.landedFailed) return none;
    this.landedFailed = ticket;
    return { ...none, error: true };
  }

  /** Whether any loading fetch is still pending: the list's `loading`. */
  get busy(): boolean {
    return this.loading.size > 0;
  }

  /**
   * Whether a loading fetch that can still be shown is pending: the `loading` of a list whose fetches land through `settle`. A
   * loading fetch older than the newest answer shown is obsolete (its answer and its failure would both be dropped), so once a
   * newer fetch, quiet or not, has answered, the list is not held loading by it.
   */
  get awaiting(): boolean {
    for (const ticket of this.loading) if (ticket > this.landedOk) return true;
    return false;
  }
}

/** The text of a thrown value: an Error's message, else the value itself. */
export function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}
