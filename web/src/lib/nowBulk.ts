// The model of Now's Done, not closed bulk close (PRD R4, SPEC 11): the confirm a bulk close opens, built from the rows as
// drawn at that moment and frozen against any later refresh, the one resolution of the batch, the batch items and the
// step that sends one `POST /tasks/{ref}/close` per row, and the flag that turns the bulk buttons off. No DOM, no Svelte.
import type { BatchItem, Step } from './batch';
import { nowHash, type AttentionFilter } from './attention';
import type { ItemRow } from './attentionView';
import { RESOLUTIONS } from './taskPage';
import type { Resolution } from './tasks';

/** What the confirm's resolution select offers, in order: `completed` first, then `dropped`, `superseded`, `duplicate`. */
export const CLOSE_RESOLUTIONS: readonly { value: Resolution; label: string }[] = RESOLUTIONS;

/** The resolution a bulk close starts with. */
export const DEFAULT_RESOLUTION: Resolution = 'completed';

/** The part of the closing API the batch uses. */
export interface CloseApi {
  close(task: string, resolution: Resolution): Promise<unknown>;
}

/** One row the confirm lists: the task's ref and its title as the band drew them. */
export interface CloseRow {
  ref: string;
  title: string;
}

/** The confirm of a bulk close; `rows` is a copy taken when it opened. */
export interface CloseConfirm {
  rows: readonly CloseRow[];
  resolution: Resolution;
}

/** A band row's own title is `<ref> <title>`; the confirm lists the ref and the title apart. */
function splitTitle(row: ItemRow): CloseRow {
  const prefix = `${row.id} `;
  return { ref: row.id, title: row.title.startsWith(prefix) ? row.title.slice(prefix.length) : row.title };
}

/**
 * The confirm for closing `rows` (the rows to close, in the order the band draws them), as they are now. Later changes to
 * `rows`, or to the band, do not reach it.
 */
export function openCloseConfirm(rows: readonly ItemRow[]): CloseConfirm {
  return { rows: Object.freeze(rows.map((row) => Object.freeze(splitTitle(row)))), resolution: DEFAULT_RESOLUTION };
}

/** The confirm with another resolution; the listed rows are the same. */
export function withResolution(confirm: CloseConfirm, resolution: Resolution): CloseConfirm {
  return { rows: confirm.rows, resolution };
}

/** The confirm's button: `Close 3`. */
export function confirmLabel(confirm: CloseConfirm): string {
  return `Close ${confirm.rows.length}`;
}

/** The batch items of a confirm, one per listed row, in the order listed. The key and the ref are the task's ref. */
export function closeItems(confirm: CloseConfirm): BatchItem[] {
  return confirm.rows.map((row) => ({ key: row.ref, ref: row.ref }));
}

/** The step of a confirm: `POST /tasks/{ref}/close` with the confirm's resolution for the item it is given. */
export function closeStep(api: CloseApi, confirm: CloseConfirm): Step {
  const resolution = confirm.resolution;
  return async (item) => {
    await api.close(item.ref, resolution);
  };
}

/** The label of the band's Close all button: `Close all (4)`, N the rows shown under the current Now filters. */
export function closeAllLabel(shown: number): string {
  return `Close all (${shown})`;
}

/** The label of the bulk bar's button: `Close selected (2)`. */
export function closeSelectedLabel(selected: number): string {
  return `Close selected (${selected})`;
}

/** Whether the rows shown answer the current filters; false while a read for them is out or it failed. */
export interface ReadState {
  /** A read for the current filters is still out. */
  pending: boolean;
  /** The read failed and the previous rows are still drawn. */
  failed: boolean;
}

/**
 * Whether the bulk buttons, `Close all (N)` and the header checkbox are off: while the rows shown do not answer the current
 * filters (a read pending, or failed with the previous rows drawn), and while a batch runs in the Expired leases band.
 */
export function bulkDisabled(read: ReadState, otherBandRunning: boolean): boolean {
  return read.pending || read.failed || otherBandRunning;
}

/**
 * Whether the rows drawn answer the filter now set. `answered` is the filter the drawn rows were read under (undefined while
 * nothing is drawn). A read for another filter is `pending` while it is out and `failed` once it is over without rows for
 * it; a live refresh under the same filter changes nothing, since the rows still answer it.
 */
export function readState(filter: AttentionFilter, answered: AttentionFilter | undefined, loading: boolean): ReadState {
  const stale = answered !== undefined && nowHash(filter) !== nowHash(answered);
  return { pending: stale && loading, failed: stale && !loading };
}

/**
 * Whether a band's header actions (select-all, `Close all (N)` / `Acknowledge all (N)`) are drawn: only while the band is
 * open, since "all" means the rows shown and a collapsed band shows none.
 */
export function headerShown(open: boolean, rows: number): boolean {
  return open && rows > 0;
}
