// The selection store the bulk lists share (PRD R3): Now's two bands, the Tasks list and the Backlog all tick rows through
// this one class, keyed by the row's stable key (a task ref or a lease ref) over the ordered list of keys the view draws.
// It holds the ticks, the anchor of a shift range, the reason text a failed or skipped item carries, and the stale-read hold:
// while the rows shown do not answer the current filters (a read pending, or failed with the previous rows drawn) the bulk
// actions are off, and row toggles, select-all, clear and the header click change nothing: the ticked keys stay as they
// are until the read lands (a batch outcome that arrives meanwhile is applied then, against the rows the read brought). No DOM, no Svelte; `subscribe` follows the
// Svelte store contract so a component can read the state with `$store`.

/** The state of the select-all checkbox over the visible keys. */
export type SelectAllState = 'none' | 'some' | 'all';

/** The `aria-checked` value of the header checkbox for a state. */
export type AriaChecked = 'true' | 'false' | 'mixed';

/** What a click on a row's checkbox may carry. */
export interface ToggleOptions {
  /** A shift click: tick or untick the range from the anchor. */
  shift?: boolean;
}

export class Selection {
  private visible: string[] = [];
  private ticked = new Set<string>();
  private reasons = new Map<string, string>();
  private anchor: string | undefined;
  private stale = false;
  // The visible keys a `setVisible` brought while the hold was on; they replace the shown ones when the read lands.
  private pending: string[] | undefined;
  // The batch outcomes (`fail`/`succeed`) that arrived while the hold was on, in order; applied when the read lands.
  private parked: Array<() => void> = [];
  private listeners = new Set<(self: Selection) => void>();

  /** Svelte store contract: calls `run` now and after every change; the returned function stops it. */
  subscribe(run: (self: Selection) => void): () => void {
    this.listeners.add(run);
    run(this);
    return () => {
      this.listeners.delete(run);
    };
  }

  private changed(): void {
    for (const run of this.listeners) run(this);
  }

  /** Whether `key` is ticked. */
  has(key: string): boolean {
    return this.ticked.has(key);
  }

  /** The key a shift range starts from: the last key ticked or unticked on its own, undefined when none or it left the list. */
  get anchorKey(): string | undefined {
    return this.anchor;
  }

  /** The ticked keys, in visible order. */
  get keys(): string[] {
    return this.visible.filter((k) => this.ticked.has(k));
  }

  /** How many keys are ticked. */
  get count(): number {
    return this.ticked.size;
  }

  /** The keys the view draws, in order. */
  get shown(): string[] {
    return [...this.visible];
  }

  /** `none`, `some` or `all` over the visible keys; an empty list is `none`. */
  get state(): SelectAllState {
    if (this.ticked.size === 0) return 'none';
    return this.visible.every((k) => this.ticked.has(k)) ? 'all' : 'some';
  }

  /** The header checkbox's `checked`. */
  get checked(): boolean {
    return this.state === 'all';
  }

  /** The header checkbox's `indeterminate`. */
  get indeterminate(): boolean {
    return this.state === 'some';
  }

  /** The header checkbox's `aria-checked`. */
  get ariaChecked(): AriaChecked {
    const state = this.state;
    if (state === 'all') return 'true';
    return state === 'some' ? 'mixed' : 'false';
  }

  /** Whether the stale-read hold is on. */
  get isStale(): boolean {
    return this.stale;
  }

  /** Whether the bulk actions, the row checkboxes and the header checkbox may be used: false while the hold is on. */
  get actionsEnabled(): boolean {
    return !this.stale;
  }

  /**
   * Turns the stale-read hold on or off. Turning it off applies the visible keys that arrived during it, which prunes,
   * then the batch outcomes parked during it, in order, against those keys.
   */
  setStale(stale: boolean): void {
    if (stale === this.stale) return;
    this.stale = stale;
    if (!stale) {
      if (this.pending !== undefined) {
        const keys = this.pending;
        this.pending = undefined;
        this.apply(keys);
      }
      const parked = this.parked;
      this.parked = [];
      for (const outcome of parked) outcome();
    }
    this.changed();
  }

  /** The reason text of a key, or undefined. */
  reason(key: string): string | undefined {
    return this.reasons.get(key);
  }

  /**
   * Ticks or unticks one key; with `shift` and an anchor, the whole range from the anchor to `key` takes the state `key`
   * takes. Refused (nothing changes) while the stale-read hold is on.
   */
  toggle(key: string, options: ToggleOptions = {}): void {
    if (this.stale) return;
    const at = this.visible.indexOf(key);
    if (at < 0) return;
    const to = !this.ticked.has(key);
    const from = options.shift === true && this.anchor !== undefined ? this.visible.indexOf(this.anchor) : -1;
    if (from < 0) {
      this.set(key, to);
      this.anchor = key;
    } else {
      for (let i = Math.min(from, at); i <= Math.max(from, at); i++) this.set(this.visible[i], to);
    }
    this.changed();
  }

  private set(key: string, on: boolean): void {
    if (on) {
      this.ticked.add(key);
    } else {
      this.ticked.delete(key);
      this.reasons.delete(key);
    }
  }

  /** Ticks every visible key. Refused (nothing changes) while the stale-read hold is on. */
  selectAll(): void {
    if (this.stale) return;
    for (const k of this.visible) this.ticked.add(k);
    this.changed();
  }

  /** Unticks everything and drops the anchor and the reasons. Refused while the stale-read hold is on. */
  clear(): void {
    if (this.stale) return;
    this.ticked.clear();
    this.reasons.clear();
    this.anchor = undefined;
    this.changed();
  }

  /** A click on the header checkbox: ticks all from `none` or `some`, clears from `all`. Refused while the hold is on. */
  headerClick(): void {
    if (this.state === 'all') this.clear();
    else this.selectAll();
  }

  /** Brings the keys the view draws now: ticked keys that left are pruned, the rest stay, new keys arrive unticked. */
  setVisible(keys: readonly string[]): void {
    if (this.stale) {
      this.pending = [...keys];
      return;
    }
    this.apply(keys);
    this.changed();
  }

  private apply(keys: readonly string[]): void {
    this.visible = [...keys];
    const here = new Set(keys);
    for (const k of [...this.ticked]) if (!here.has(k)) this.set(k, false);
    for (const k of [...this.reasons.keys()]) if (!here.has(k)) this.reasons.delete(k);
    if (this.anchor !== undefined && !here.has(this.anchor)) this.anchor = undefined;
  }

  /**
   * What a batch does with a failed or skipped item: ticks it with its reason, only if it is visible when the outcome
   * lands. While the hold is on a visible key's outcome is parked and applied when the read lands, ticking it only if it
   * is still visible then; an outcome for a key already absent is dropped, so a later read cannot bring it back ticked.
   */
  fail(key: string, reason: string): void {
    if (this.stale) {
      // Visibility wins at the moment the outcome lands: a key not drawn now is never ticked, even if a read brings it back.
      if (this.visible.includes(key)) this.parked.push(() => this.markFailed(key, reason));
      return;
    }
    this.markFailed(key, reason);
    this.changed();
  }

  private markFailed(key: string, reason: string): void {
    if (!this.visible.includes(key)) return;
    this.ticked.add(key);
    this.reasons.set(key, reason);
  }

  /** What a batch does with an item that succeeded: unticks it and drops its reason. Parked like `fail` during the hold. */
  succeed(key: string): void {
    if (this.stale) {
      this.parked.push(() => this.set(key, false));
      return;
    }
    this.set(key, false);
    this.changed();
  }
}
