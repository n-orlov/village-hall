// The model of the Tasks list's bulk confirms and batches (PRD R7, SPEC 11): the confirm each of the five actions opens, built
// from the ticked rows as drawn at that moment and frozen against any later refresh, what a typed tag comes to, the batch items
// and the step that sends one request per row (`POST /tasks/{ref}/close`, `/done`, `/reopen`, `PUT` or `DELETE /tasks/{ref}/tags/{tag}`),
// and the words around them. The rules of what applies are `lib/tasksBulk.ts`; this module only joins them to the runner. No DOM.
import type { BatchItem, Step } from './batch';
import { DEFAULT_RESOLUTION } from './nowBulk';
import type { Resolution } from './tasks';
import {
  closeLeaseLines,
  planSimple,
  planTag,
  removableTags,
  type BulkPlan,
  type BulkRow,
  type LeaseLines,
  type SimpleAction,
  type TagAction,
  type TasksAction,
} from './tasksBulk';

/** The part of the tasks API the batches use. */
export interface TasksWriter {
  close(ref: string, resolution: Resolution): Promise<unknown>;
  done(ref: string): Promise<unknown>;
  reopen(ref: string): Promise<unknown>;
  addTag(ref: string, tag: string): Promise<unknown>;
  removeTag(ref: string, tag: string): Promise<unknown>;
}

/** The confirm of a bulk action: `rows` are the ticked rows in visible order, a copy taken when it opened. */
export interface TasksConfirm {
  action: TasksAction;
  rows: readonly BulkRow[];
  /** The one resolution of a bulk close. */
  resolution: Resolution;
  /** What is typed in the tag field of Add tag and Remove tag. */
  tagText: string;
}

function frozen(row: BulkRow): BulkRow {
  return Object.freeze({
    ref: row.ref,
    title: row.title,
    status: row.status,
    tag_marks: Object.freeze(row.tag_marks.map((m) => Object.freeze({ ...m }))) as BulkRow['tag_marks'],
    live_leases: Object.freeze(row.live_leases.map((l) => Object.freeze({ ...l }))) as BulkRow['live_leases'],
  });
}

/** The confirm for `action` over `rows` (the ticked rows, in visible order), as they are now. Later changes to them do not reach it. */
export function openTasksConfirm(action: TasksAction, rows: readonly BulkRow[]): TasksConfirm {
  return { action, rows: Object.freeze(rows.map(frozen)), resolution: DEFAULT_RESOLUTION, tagText: '' };
}

/** The confirm with another resolution; the listed rows are the same. */
export function withTasksResolution(confirm: TasksConfirm, resolution: Resolution): TasksConfirm {
  return { ...confirm, resolution };
}

/** The confirm with the tag field's text; the listed rows are the same. */
export function withTagText(confirm: TasksConfirm, tagText: string): TasksConfirm {
  return { ...confirm, tagText };
}

/** Whether an action asks for a tag. */
export function isTagAction(action: TasksAction): action is TagAction {
  return action === 'addTag' || action === 'removeTag';
}

/** What the confirm comes to now: a message when the tag typed cannot be sent, else the rows it changes and those it skips. */
export type ConfirmPlan = { kind: 'invalid'; message: string } | { kind: 'ready'; plan: BulkPlan; tag?: string };

/** The plan of the confirm: `planSimple` for Close, Mark done and Reopen; `planTag` with the typed text for the tag actions. */
export function confirmPlan(confirm: TasksConfirm): ConfirmPlan {
  const { action, rows } = confirm;
  if (isTagAction(action)) {
    const tagged = planTag(action, rows, confirm.tagText);
    return tagged.kind === 'invalid' ? tagged : { kind: 'ready', plan: tagged.plan, tag: tagged.tag };
  }
  return { kind: 'ready', plan: planSimple(action as SimpleAction, rows) };
}

/** The lease lines a Close confirm shows: every row it closes that holds a live lease. Nothing for the other actions. */
export function confirmLeaseLines(confirm: TasksConfirm): LeaseLines[] {
  const plan = confirmPlan(confirm);
  return confirm.action === 'close' && plan.kind === 'ready' ? closeLeaseLines(plan.plan.change) : [];
}

/** The message under the tag field: the refusal once something is typed or the confirm was tried, nothing otherwise. */
export function tagMessage(confirm: TasksConfirm, tried: boolean): string {
  const plan = confirmPlan(confirm);
  if (plan.kind !== 'invalid') return '';
  return tried || confirm.tagText.trim() !== '' ? plan.message : '';
}

/** The batch items of a confirm whose plan is ready: one per ticked row in visible order, a skipped row carrying its reason. */
export function confirmItems(confirm: TasksConfirm): BatchItem[] {
  const plan = confirmPlan(confirm);
  if (plan.kind !== 'ready') return [];
  const why = new Map(plan.plan.skipped.map((row) => [row.ref, row.reason]));
  return confirm.rows.map((row) => ({ key: row.ref, ref: row.ref, skip: why.get(row.ref) }));
}

/** The step of a confirm: the one request its action sends for the item it is given. */
export function confirmStep(api: TasksWriter, confirm: TasksConfirm): Step {
  const { action, resolution } = confirm;
  const plan = confirmPlan(confirm);
  const tag = plan.kind === 'ready' ? (plan.tag ?? '') : '';
  return async (item) => {
    if (action === 'close') await api.close(item.ref, resolution);
    else if (action === 'done') await api.done(item.ref);
    else if (action === 'reopen') await api.reopen(item.ref);
    else if (action === 'addTag') await api.addTag(item.ref, tag);
    else await api.removeTag(item.ref, tag);
  };
}

/** The summary's verb: `Closed 3`, `Marked done 2`. */
export function summaryVerb(action: TasksAction): string {
  return { close: 'Closed', done: 'Marked done', reopen: 'Reopened', addTag: 'Tagged', removeTag: 'Untagged' }[action];
}

/** The bar's progress verb: `Closing 3 of 11`. */
export function progressVerb(action: TasksAction): string {
  return { close: 'Closing', done: 'Marking done', reopen: 'Reopening', addTag: 'Tagging', removeTag: 'Untagging' }[action];
}

function tasks(n: number): string {
  return n === 1 ? 'task' : 'tasks';
}

/** The confirm's heading, which is also the dialog's name: `Close 3 tasks`, `Add tag to 2 tasks`. */
export function confirmHeading(confirm: TasksConfirm): string {
  const n = confirm.rows.length;
  const noun = `${n} ${tasks(n)}`;
  return {
    close: `Close ${noun}`,
    done: `Mark ${noun} done`,
    reopen: `Reopen ${noun}?`,
    addTag: `Add a tag to ${noun}`,
    removeTag: `Remove a tag from ${noun}`,
  }[confirm.action];
}

/** The confirm's button: how many rows it changes, `Close 3`, `Add tag 2`. A refused tag counts none. */
export function confirmButton(confirm: TasksConfirm): string {
  const plan = confirmPlan(confirm);
  const n = plan.kind === 'ready' ? plan.plan.change.length : 0;
  return `${{ close: 'Close', done: 'Mark done', reopen: 'Reopen', addTag: 'Add tag', removeTag: 'Remove tag' }[confirm.action]} ${n}`;
}

/** The sentence under the heading. */
export function confirmBody(action: TasksAction): string {
  return {
    close: 'Each task below is closed with the resolution you pick. A closed task can be reopened later.',
    done: 'Each task below is marked done. A task with a live lease is skipped: mark it done from its own page.',
    reopen: 'Each task below goes back to open.',
    addTag: 'The tag is added to each task below as one of its own tags.',
    removeTag: 'The tag is removed from each task below. A tag only its initiative gives is not the task’s own and stays.',
  }[action];
}

/**
 * The tags the tag field offers: for Remove tag the own tags of the rows the confirm lists, for Add tag the tags in use on the board
 * (the ones that none of the rows has as its own are not worth hiding: the plan skips a row that has it). None for the other actions.
 */
export function tagOffers(confirm: TasksConfirm, inUse: readonly string[]): string[] {
  if (confirm.action === 'removeTag') return removableTags(confirm.rows);
  if (confirm.action !== 'addTag') return [];
  return [...new Set(inUse)].sort();
}
