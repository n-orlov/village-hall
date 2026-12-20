// The wording and the guards of the bulk bar (BulkBar.svelte, PRD R3): the `N selected` count, the `Closing 3 of 11` progress
// line, whether the bar is drawn and whether its buttons may be used, and the clear handler. No DOM, no Svelte.

import type { BatchRunner } from './batch';
import type { Selection } from './selection';

/** The count label of the bar: `3 selected`. */
export function countLabel(count: number): string {
  return `${count} selected`;
}

/** The progress line of a batch in flight: `Closing 3 of 11`. */
export function progressLabel(verb: string, at: number, total: number): string {
  return `${verb} ${at} of ${total}`;
}

/**
 * The progress a bar shows: `Closing 3 of 11` while the runner runs this bar's own batch (the one reconciling with its
 * selection), empty otherwise, so the bar of another band locked by the shared runner shows no progress of its own.
 */
export function barProgress(runner: BatchRunner, selection: Selection, verb: string): string {
  return runner.runs(selection) ? progressLabel(verb, runner.current, runner.total) : '';
}

/** The bar is drawn only with something ticked and its band open. */
export function barShown(count: number, collapsed: boolean): boolean {
  return count > 0 && !collapsed;
}

/** The action buttons and `Clear selection` are off while a batch runs or the selection is stale. */
export function actionsDisabled(running: boolean, stale: boolean): boolean {
  return running || stale;
}

/** `Clear selection` is off while a batch runs or the selection is stale: the ticked keys cannot change until the read lands. */
export function clearDisabled(running: boolean, stale: boolean): boolean {
  return running || stale;
}

/** The clear handler of the bar: unticks everything unless the bar's `Clear selection` is off. */
export function clearSelection(selection: Selection, running: boolean): void {
  if (clearDisabled(running, selection.isStale)) return;
  selection.clear();
}
