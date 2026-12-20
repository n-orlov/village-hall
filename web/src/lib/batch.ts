// The batch runner the bulk lists share (PRD R3): one async step per item, run one after the other in the order given, never
// stopping on a failure and never retrying a step. It returns one outcome per item, reconciles them with a `Selection` (ok items
// are unticked; failed and skipped items that are still visible are ticked with their reason) and builds the one-line summary.
// No DOM, no Svelte; `subscribe` follows the Svelte store contract so a bar can show the progress with `$runner`.

import type { Selection } from './selection';

/** One thing a batch acts on: its selection key, the ref the summary names it by, and an optional reason to skip it. */
export interface BatchItem {
  key: string;
  ref: string;
  /** When set the step is not run for this item and the outcome is `skipped` with this text. */
  skip?: string;
}

/** What a step may return to skip its item. */
export interface StepSkip {
  skipped: string;
}

export type Step = (item: BatchItem) => Promise<void | StepSkip>;

export type Outcome =
  | { key: string; ref: string; status: 'ok' }
  | { key: string; ref: string; status: 'failed'; message: string }
  | { key: string; ref: string; status: 'skipped'; reason: string };

export interface RunOptions {
  /** The selection to reconcile the outcomes with. */
  selection: Selection;
  /** The summary's verb, `Closed` for `Closed 11`. */
  verb: string;
  /** Asked before anything runs; resolving false cancels the run and changes neither the items nor the selection. */
  confirm?: () => boolean | Promise<boolean>;
}

export interface RunResult {
  outcomes: Outcome[];
  summary: string;
}

/** The text of a thrown value. */
export function messageOf(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

// Every line boundary and control character: \p{Cc} is the C0 controls U+0000 to U+001F (TAB, LF, VT, FF, CR and the
// U+001C to U+001E separators among them), DEL and the C1 controls U+0080 to U+009F (NEL among them); U+2028 and U+2029 are
// the two line boundaries outside it.
const CONTROL_RUN = /[\p{Cc}\u2028\u2029]+/gu;

/**
 * Text on one line: each maximal run of line boundaries and control characters becomes one space, at either end too. Every
 * other character is kept as is (spaces, runs of spaces, NBSP and the other space separators included), so a text with no
 * line boundary or control character comes back byte for byte, untrimmed.
 */
export function oneLine(text: string): string {
  return text.replace(CONTROL_RUN, ' ');
}

/** The one-line summary of a run: `Closed 11, 1 failed: board-12 already closed, and 2 more, 3 skipped`. */
export function summarize(verb: string, outcomes: readonly Outcome[]): string {
  let ok = 0;
  let skipped = 0;
  const failures: Array<Extract<Outcome, { status: 'failed' }>> = [];
  for (const o of outcomes) {
    if (o.status === 'ok') ok++;
    else if (o.status === 'skipped') skipped++;
    else failures.push(o);
  }
  let line = `${oneLine(verb)} ${ok}`;
  if (failures.length > 0) {
    line += `, ${failures.length} failed: ${oneLine(failures[0].ref)} ${oneLine(failures[0].message)}`;
    if (failures.length > 1) line += `, and ${failures.length - 1} more`;
  }
  if (skipped > 0) line += `, ${skipped} skipped`;
  return line;
}

export class BatchRunner {
  private busy = false;
  private at = 0;
  private of = 0;
  private owner: Selection | undefined;
  private listeners = new Set<(self: BatchRunner) => void>();

  /** Svelte store contract: calls `run` now and after every change; the returned function stops it. */
  subscribe(run: (self: BatchRunner) => void): () => void {
    this.listeners.add(run);
    run(this);
    return () => {
      this.listeners.delete(run);
    };
  }

  private changed(): void {
    for (const run of this.listeners) run(this);
  }

  /** Whether a run is in flight. */
  get running(): boolean {
    return this.busy;
  }

  /** The 1-based position of the item being run, 0 when idle. */
  get current(): number {
    return this.at;
  }

  /** How many items the run in flight has, 0 when idle. */
  get total(): number {
    return this.of;
  }

  /**
   * Whether the run in flight is the one reconciling with `selection`. Views share one runner so a running batch locks every
   * bar, but only the bar of the batch actually running reports its progress.
   */
  runs(selection: Selection): boolean {
    return this.busy && this.owner === selection;
  }

  /** The progress text, `Closing 3 of 11`, empty when idle. */
  progress(verb: string): string {
    return this.busy ? `${verb} ${this.at} of ${this.of}` : '';
  }

  /**
   * Runs `step` over `items` in order. Resolves `undefined` when refused (a run is in flight) or cancelled (the confirm said
   * no); otherwise the outcomes and the summary. A step that throws fails its item; a step is never run twice.
   */
  async run(items: readonly BatchItem[], step: Step, options: RunOptions): Promise<RunResult | undefined> {
    if (this.busy) return undefined;
    this.busy = true;
    this.owner = options.selection;
    try {
      if (options.confirm !== undefined && !(await options.confirm())) return undefined;
      this.of = items.length;
      this.at = 0;
      this.changed();
      const outcomes: Outcome[] = [];
      for (const item of items) {
        this.at++;
        this.changed();
        const outcome = await this.one(item, step);
        outcomes.push(outcome);
        this.reconcile(options.selection, outcome);
      }
      return { outcomes, summary: summarize(options.verb, outcomes) };
    } finally {
      this.busy = false;
      this.owner = undefined;
      this.at = 0;
      this.of = 0;
      this.changed();
    }
  }

  private async one(item: BatchItem, step: Step): Promise<Outcome> {
    const { key, ref } = item;
    if (item.skip !== undefined) return { key, ref, status: 'skipped', reason: item.skip };
    try {
      const skipped = await step(item);
      if (skipped !== undefined) return { key, ref, status: 'skipped', reason: skipped.skipped };
      return { key, ref, status: 'ok' };
    } catch (error) {
      return { key, ref, status: 'failed', message: messageOf(error) };
    }
  }

  // Visibility wins: Selection.fail ticks only a key that is still visible, so an item that left stays unticked.
  private reconcile(selection: Selection, outcome: Outcome): void {
    if (outcome.status === 'ok') selection.succeed(outcome.key);
    else selection.fail(outcome.key, outcome.status === 'failed' ? outcome.message : outcome.reason);
  }
}
