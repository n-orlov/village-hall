// The model of the Tasks list's bulk actions (PRD R7, SPEC 11): which ticked rows each of the five actions applies to and why
// it skips the others, the lease lines a bulk close shows, the tag plans (Add tag, Remove tag), the tags Remove tag offers, the
// order the selection uses (the Needs attention section, then the sorted table) and the flag that turns the bulk controls off
// while the rows shown do not answer the filters. No DOM, no Svelte.
import type { TaskListItem } from './initiatives';
import { NO_NEEDS, type NeedsAttention } from './needsAttention';
import { bulkDisabled } from './nowBulk';
import { normalizeTag, ownTags, planAdd } from './taskTags';

/** What the bulk actions read of a task: the row as the list drew it. */
export type BulkRow = Pick<TaskListItem, 'ref' | 'title' | 'status' | 'tag_marks' | 'live_leases'>;

/** The actions that need no more than the rows. */
export type SimpleAction = 'close' | 'done' | 'reopen';
/** The actions that also need a tag. */
export type TagAction = 'addTag' | 'removeTag';
export type TasksAction = SimpleAction | TagAction;

/** The five actions in the order the bar lists them. */
export const TASKS_ACTIONS: readonly TasksAction[] = ['close', 'done', 'reopen', 'addTag', 'removeTag'];

const LABELS: Record<TasksAction, string> = {
  close: 'Close',
  done: 'Mark done',
  reopen: 'Reopen',
  addTag: 'Add tag',
  removeTag: 'Remove tag',
};

/** A bar button: `Mark done (3)`, N the ticked rows the action applies to. */
export function actionLabel(action: TasksAction, count: number): string {
  return `${LABELS[action]} (${count})`;
}

/** Why a status makes an action skip a row; a status absent here takes the action. */
const NOT_BY_STATUS: Record<TasksAction, Readonly<Record<string, string>>> = {
  close: { closed: 'already closed' },
  done: { done: 'already done', closed: 'closed' },
  reopen: { open: 'already open' },
  addTag: { closed: 'closed' },
  removeTag: { closed: 'closed' },
};

/** The live leases of a row as the reason Mark done skips it: `held by alice (L3), held by bob (L4)`. */
function heldReason(row: BulkRow): string {
  return row.live_leases.map((lease) => `held by ${lease.actor} (${lease.ref})`).join(', ');
}

/** Whether a Mark done skips an open row for the leases it holds. */
function held(action: TasksAction, row: BulkRow): boolean {
  return action === 'done' && row.live_leases.length > 0;
}

/**
 * Why `action` skips `row`, or undefined when it applies. For Add tag and Remove tag this is the rule behind the button's count
 * (a row that is not closed; for Remove tag, one that carries an own tag), before any tag is typed.
 */
export function skipReason(action: TasksAction, row: BulkRow): string | undefined {
  const byStatus = NOT_BY_STATUS[action][row.status];
  if (byStatus !== undefined) return byStatus;
  if (held(action, row)) return heldReason(row);
  if (action === 'removeTag' && ownTags(row.tag_marks).length === 0) return 'no own tags';
  return undefined;
}

/** Whether `action` applies to `row`. */
export function appliesTo(action: TasksAction, row: BulkRow): boolean {
  return skipReason(action, row) === undefined;
}

/** How many of `rows` the action applies to: the number on its button. */
export function actionCount(action: TasksAction, rows: readonly BulkRow[]): number {
  return rows.filter((row) => appliesTo(action, row)).length;
}

/** A row an action skips, with the reason the confirm lists and the row keeps ticked. */
export interface SkippedRow {
  ref: string;
  title: string;
  reason: string;
}

/** What an action does to the ticked rows, each in the order given: those it sends a request for and those it skips. */
export interface BulkPlan {
  change: BulkRow[];
  skipped: SkippedRow[];
}

function skipped(row: BulkRow, reason: string): SkippedRow {
  return { ref: row.ref, title: row.title, reason };
}

/** Splits `rows` by `reasonOf`: no reason is a row to change, a reason is a skip. */
function split(rows: readonly BulkRow[], reasonOf: (row: BulkRow) => string | undefined): BulkPlan {
  const plan: BulkPlan = { change: [], skipped: [] };
  for (const row of rows) {
    const reason = reasonOf(row);
    if (reason === undefined) plan.change.push(row);
    else plan.skipped.push(skipped(row, reason));
  }
  return plan;
}

/** The plan of Close, Mark done or Reopen over the ticked rows. */
export function planSimple(action: SimpleAction, rows: readonly BulkRow[]): BulkPlan {
  return split(rows, (row) => skipReason(action, row));
}

/** The line a bulk close shows under a row for a live lease it ends. */
export function leaseLine(lease: BulkRow['live_leases'][number]): string {
  return `ends lease ${lease.ref} of ${lease.actor}: ${lease.intent}`;
}

/** A row the bulk close ends leases of, with one line per lease, oldest first. */
export interface LeaseLines {
  ref: string;
  title: string;
  lines: string[];
}

/** The lease lines of a close of `rows` (the rows it closes): every row with a live lease, whoever holds it, in the order given. */
export function closeLeaseLines(rows: readonly BulkRow[]): LeaseLines[] {
  return rows
    .filter((row) => row.live_leases.length > 0)
    .map((row) => ({ ref: row.ref, title: row.title, lines: row.live_leases.map(leaseLine) }));
}

/** What a typed tag came to: a message when the tag cannot be sent, else the plan over the rows. */
export type BulkTagPlan = { kind: 'invalid'; message: string } | { kind: 'ready'; tag: string; plan: BulkPlan };

/** The tag a text names, or the message that refuses it (the rule of `lib/taskTags.ts`: trimmed, lowercased, the grammar). */
function checkTag(action: TagAction, text: string): { tag: string } | { message: string } {
  const checked = planAdd([], text);
  if (checked.kind === 'invalid') {
    return { message: action === 'removeTag' && normalizeTag(text) === '' ? 'Choose a tag to remove.' : checked.message };
  }
  return { tag: checked.tag };
}

/** Why Add tag skips a row that is not closed: it has the tag of its own, or it is at the limit. */
function addSkip(row: BulkRow, text: string): string | undefined {
  const plan = planAdd(ownTags(row.tag_marks), text);
  if (plan.kind === 'duplicate') return `already has tag ${plan.tag}`;
  return plan.kind === 'invalid' ? plan.message : undefined;
}

/** Why Remove tag skips a row that carries an own tag: not this one. */
function removeSkip(row: BulkRow, tag: string): string | undefined {
  return ownTags(row.tag_marks).includes(tag) ? undefined : `no own tag ${tag}`;
}

/**
 * The plan of Add tag or Remove tag with the tag typed in `text`. A tag the rule refuses sends nothing; otherwise the rows the
 * button counts are split: Add tag skips a row that has the tag of its own (a tag only its initiative gives does not count) or
 * has as many own tags as the limit allows; Remove tag changes the rows that carry the tag as their own.
 */
export function planTag(action: TagAction, rows: readonly BulkRow[], text: string): BulkTagPlan {
  const checked = checkTag(action, text);
  if ('message' in checked) return { kind: 'invalid', message: checked.message };
  const { tag } = checked;
  const rowSkip = action === 'addTag' ? (row: BulkRow) => addSkip(row, tag) : (row: BulkRow) => removeSkip(row, tag);
  return { kind: 'ready', tag, plan: split(rows, (row) => skipReason(action, row) ?? rowSkip(row)) };
}

/**
 * The tags the Remove tag field offers: the own tags of the ticked rows (PRD R7), each once, sorted. A closed row's own tags are
 * offered too; the plan then skips that row as closed, and only the rows the button counts are changed.
 */
export function removableTags(rows: readonly BulkRow[]): string[] {
  const own = rows.flatMap((row) => ownTags(row.tag_marks));
  return [...new Set(own)].sort();
}

/**
 * The order the selection uses: the Needs attention section's tasks as drawn, then the table's rows in the order it draws them.
 * A task in both (the two reads landed apart) is where the section has it.
 */
export function visibleOrder(needs: Pick<NeedsAttention, 'items'>, table: readonly { ref: string }[]): string[] {
  return [...new Set([...needs.items.map((task) => task.ref), ...table.map((row) => row.ref)])];
}

/** One side of the view, the section or the table: whether the rows it holds were read under the filters now set. */
export interface SideRead {
  answersFilter: boolean;
  /** A read that is not a live refresh is out and is newer than the answer the side holds (`Fetches.awaiting`). */
  loading: boolean;
}

/**
 * Whether the bulk buttons and the select-all checkboxes are off: the rows shown do not answer the filters. That is so from the
 * moment a filter change starts until BOTH sides have landed their rows for it, whichever side is still out or has failed (the
 * rows drawn are those of the last complete read), and while any read that is not a live refresh is out. A live refresh under the filter shown, pending or failed, never turns them off.
 */
export function tasksBulkDisabled(table: SideRead, section: SideRead): boolean {
  return bulkDisabled({ pending: table.loading || section.loading || !(table.answersFilter && section.answersFilter), failed: false }, false);
}

/** The rows the view draws: the section and the table read together under one filter. */
export interface ShownRows<T> {
  tasks: readonly T[];
  needs: NeedsAttention;
}

/**
 * The rows to draw after a side changed: the new ones only when both sides answer the filters now set (a filter change is published
 * once, when its last side has landed, and a live refresh under the filter shown is published as each side lands); until then
 * `previous`, the last complete rows, stays (`undefined` before the first complete read: see `drawnRows`).
 */
export function nextShown<T>(previous: ShownRows<T> | undefined, table: SideRead & { tasks: readonly T[] }, section: SideRead & { needs: NeedsAttention }): ShownRows<T> | undefined {
  if (!table.answersFilter || !section.answersFilter) return previous;
  if (previous !== undefined && previous.tasks === table.tasks && previous.needs === section.needs) return previous;
  return { tasks: table.tasks, needs: section.needs };
}

/**
 * The rows the view draws for what `nextShown` published: before the first complete read, none, whichever side has landed, so the
 * first rows on screen are those of a read that both sides answered, never one side's alone.
 */
export function drawnRows<T>(published: ShownRows<T> | undefined): DrawnRows<T> {
  return published === undefined ? { tasks: [], needs: NO_NEEDS, complete: false } : { ...published, complete: true };
}

/** The rows drawn, and whether they are those of a complete read (`false` before the first one). */
export interface DrawnRows<T> extends ShownRows<T> {
  complete: boolean;
}

/**
 * Whether the view says it has no tasks: a complete read drew no row, no read that is not a live refresh is out and the table's
 * last read did not fail. Before the first complete read nothing is said, even when one side landed empty.
 */
export function shownEmpty(drawn: { complete: boolean }, table: SideRead & { error: string | undefined }, section: SideRead, count: number): boolean {
  return drawn.complete && !table.loading && !section.loading && table.error === undefined && count === 0;
}

/** The accessible name of a row's checkbox: `Select board-3 Fix the build`. */
export function selectLabel(row: { ref: string; title: string }): string {
  return `Select ${row.ref} ${row.title}`;
}
