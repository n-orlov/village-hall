// The model of Now's Expired leases bulk acknowledge (PRD R6, SPEC 11): the light confirm a bulk acknowledge opens, built from
// the rows as drawn at that moment and frozen against any later refresh, the batch items and the step that sends one
// `POST /leases/{ref}/ack` per row, the labels, and the flag that turns the bulk buttons off. No DOM, no Svelte.
import type { BatchItem, Step } from './batch';
import type { ItemRow } from './attentionView';
import { bulkDisabled, type ReadState } from './nowBulk';

/** The part of the leases API the batch uses. */
export interface AckApi {
  acknowledge(lease: string): Promise<unknown>;
}

/** One row the confirm lists: the lease's ref, the task it was on and that task's title as the band drew them. */
export interface AckRow {
  lease: string;
  task: string;
  title: string;
}

/** The confirm of a bulk acknowledge; `rows` is a copy taken when it opened. */
export interface AckConfirm {
  rows: readonly AckRow[];
}

/** A band row's own title is `<lease> on <task> <title>`; the confirm lists the three apart. */
function splitTitle(row: ItemRow): AckRow {
  const prefix = `${row.id} on `;
  const rest = row.title.startsWith(prefix) ? row.title.slice(prefix.length) : row.title;
  const space = rest.indexOf(' ');
  return space < 0 ? { lease: row.id, task: rest, title: '' } : { lease: row.id, task: rest.slice(0, space), title: rest.slice(space + 1) };
}

/**
 * The confirm for acknowledging `rows` (the rows to acknowledge, in the order the band draws them), as they are now. Later
 * changes to `rows`, or to the band, do not reach it.
 */
export function openAckConfirm(rows: readonly ItemRow[]): AckConfirm {
  return { rows: Object.freeze(rows.map((row) => Object.freeze(splitTitle(row)))) };
}

/** The confirm's question, which is also the dialog's name: `Acknowledge 3 expired leases?`. */
export function ackHeading(confirm: AckConfirm): string {
  const n = confirm.rows.length;
  return `Acknowledge ${n} expired ${n === 1 ? 'lease' : 'leases'}?`;
}

/** The batch items of a confirm, one per listed row, in the order listed. The key and the ref are the lease's ref. */
export function ackItems(confirm: AckConfirm): BatchItem[] {
  return confirm.rows.map((row) => ({ key: row.lease, ref: row.lease }));
}

/** The step of a confirm: `POST /leases/{ref}/ack` for the item it is given. */
export function ackStep(api: AckApi): Step {
  return async (item) => {
    await api.acknowledge(item.ref);
  };
}

/** The label of the band's header button: `Acknowledge all (4)`, N the rows shown under the current Now filters. */
export function ackAllLabel(shown: number): string {
  return `Acknowledge all (${shown})`;
}

/** The label of the bulk bar's button: `Acknowledge selected (2)`. */
export function ackSelectedLabel(selected: number): string {
  return `Acknowledge selected (${selected})`;
}

/**
 * Whether `Acknowledge all (N)` and the header checkbox are off: while the rows shown do not answer the current filters (a read
 * pending, or failed with the previous rows drawn) and while a batch runs in the Done, not closed band.
 */
export function ackDisabled(read: ReadState, otherBandRunning: boolean): boolean {
  return bulkDisabled(read, otherBandRunning);
}
