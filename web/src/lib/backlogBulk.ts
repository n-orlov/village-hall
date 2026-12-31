// The model of the Backlog's bulk To top and To bottom (PRD R8, SPEC 11): which ticked tiles of each initiative group move, the
// order the moves are sent in, the groups and tiles that need no request, the words around them and the flag that turns the bulk
// controls off while the read shown is not current. A group's ticked work tiles move as a block in their current relative order:
// To top sends `{top: true}` for them from last to first (so they end first in their order), To bottom `{bottom: true}` from first
// to last; groups go in display order. No DOM, no Svelte.
import type { BatchItem, Outcome, Step } from './batch';
import type { BacklogState } from './backlog';
import { planMove, type MoveBody, type Ordered } from './backlogOrder';
import { errorText } from './fetches';
import { bulkDisabled } from './nowBulk';
import type { AriaChecked, SelectAllState, Selection } from './selection';

/** The two block moves the bar offers. */
export type BlockAction = 'top' | 'bottom';

/** What the plan reads of a tile: the ref is also the tile's selection key. */
export interface BlockTile {
  ref: string;
  kind: string;
}

/** One initiative's tiles in the order drawn (watch tiles included: they hold a place in the group). */
export interface BlockGroup {
  initiative: string;
  tasks: readonly BlockTile[];
}

/** Why a watch tile is skipped: it has no reorder controls. */
export const WATCH_SKIP = 'watch task, not reordered';

/** The move of one tile: where it ends in its group (the index `BacklogStore.move` takes) and the body that move sends. */
export interface BlockMove {
  ref: string;
  to: number;
  body: MoveBody;
}

/** The plan of a block move over every group. */
export interface BlockPlan {
  action: BlockAction;
  /** One item per ticked tile, groups in display order and each group's tiles in the order its requests are sent. */
  items: BatchItem[];
  /** The move of every item that sends a request, by ref. A tile that is not here is skipped or already in place (ok). */
  moves: ReadonlyMap<string, BlockMove>;
}

/** Whether the ticked work tiles `moving` already are the first (To top) or last (To bottom) tiles of `tiles`, in that order. */
function inPlace(action: BlockAction, tiles: readonly BlockTile[], moving: readonly BlockTile[]): boolean {
  const edge = action === 'top' ? tiles.slice(0, moving.length) : tiles.slice(tiles.length - moving.length);
  return edge.every((tile, i) => tile.ref === moving[i]!.ref);
}

/**
 * The plan of `action` over `groups` (the tiles as drawn) for the ticked refs `ticked`. In each group the ticked watch tiles are
 * skipped with `WATCH_SKIP`; the ticked work tiles move as a block, and when they already form the block at the edge the action
 * names, in order, they get no request and count as ok. An unticked tile is never in the plan.
 */
export function planBlockMove(action: BlockAction, groups: readonly BlockGroup[], ticked: ReadonlySet<string>): BlockPlan {
  const items: BatchItem[] = [];
  const moves = new Map<string, BlockMove>();
  for (const group of groups) {
    const chosen = group.tasks.filter((tile) => ticked.has(tile.ref));
    const moving = chosen.filter((tile) => tile.kind !== 'watch');
    const quiet = inPlace(action, group.tasks, moving);
    const body: MoveBody = action === 'top' ? { top: true } : { bottom: true };
    const to = action === 'top' ? 0 : group.tasks.length - 1;
    for (const tile of action === 'top' ? chosen.slice().reverse() : chosen) {
      if (tile.kind === 'watch') {
        items.push({ key: tile.ref, ref: tile.ref, skip: WATCH_SKIP });
        continue;
      }
      items.push({ key: tile.ref, ref: tile.ref });
      if (!quiet) moves.set(tile.ref, { ref: tile.ref, to, body });
    }
  }
  return { action, items, moves };
}

/** How many of the ticked tiles the action moves or leaves in place: the number on its bar button, watch tiles not counted. */
export function movableCount(groups: readonly BlockGroup[], ticked: ReadonlySet<string>): number {
  return groups.reduce((n, group) => n + group.tasks.filter((tile) => ticked.has(tile.ref) && tile.kind !== 'watch').length, 0);
}

/** A bar button: `To top (3)`. */
export function blockLabel(action: BlockAction, count: number): string {
  return `${action === 'top' ? 'To top' : 'To bottom'} (${count})`;
}

/** The summary's verb: `Moved 3`. */
export const MOVE_VERB = 'Moved';

/** The bar's progress verb: `Moving 2 of 3`. */
export const MOVE_PROGRESS = 'Moving';

/**
 * The step of a plan: sends the one move of the item it is given through `move` (given the ref, the index it ends at and the body
 * to send; it answers the message of a refusal or a failure, or nothing). A refusal fails the item with that message; an item with
 * no move sends nothing.
 */
export function blockStep(plan: BlockPlan, move: (ref: string, to: number, body: MoveBody) => Promise<string | undefined>): Step {
  return async (item) => {
    const one = plan.moves.get(item.ref);
    if (one === undefined) return;
    const message = await move(one.ref, one.to, one.body);
    if (message !== undefined) throw new Error(message);
  };
}

/** Sends one request through `send`: nothing when it goes through, the message of a refusal or a failure when it does not. */
export async function moveMessage(send: () => Promise<unknown>): Promise<string | undefined> {
  try {
    await send();
    return undefined;
  } catch (e) {
    return errorText(e);
  }
}

/**
 * The tiles `tasks` with the whole of `plan` applied, every block in its new place: what the Backlog draws the moment the batch
 * starts, before any request goes out. The moves are applied in the order they are sent, each to the index it names, which is
 * where the server puts each block once every request went through. A copy: the argument is not changed.
 */
export function blockOrder<T extends Ordered>(tasks: readonly T[], plan: BlockPlan): T[] {
  return plan.items.reduce<T[]>((list, item) => {
    const one = plan.moves.get(item.ref);
    return (one === undefined ? undefined : planMove(list, one.ref, one.to)?.next) ?? list;
  }, tasks.slice());
}

/**
 * Whether the bulk buttons, the group select-alls and the checkboxes are off: while the read shown is pending (the first read or
 * a read for new filters is out) or failed, the tiles drawn do not answer the filters.
 */
export function backlogBulkDisabled(state: Pick<BacklogState, 'loading' | 'answersFilter'>): boolean {
  return bulkDisabled({ pending: state.loading, failed: !state.loading && !state.answersFilter }, false);
}

/** The accessible name of a tile's checkbox. */
export function tileLabel(title: string): string {
  return `Select ${title}`;
}

/** The accessible name of an initiative group's select-all. */
export function groupLabel(initiative: string): string {
  return `Select all tasks of ${initiative}`;
}

/** `none`, `some` or `all` over one group's refs: how many of them are ticked. An empty group is `none`. */
export function groupState(refs: readonly string[], ticked: (ref: string) => boolean): SelectAllState {
  const n = refs.filter(ticked).length;
  if (n === 0) return 'none';
  return n === refs.length ? 'all' : 'some';
}

/** The `aria-checked` value of a group's select-all for its state. */
export function groupAria(state: SelectAllState): AriaChecked {
  if (state === 'all') return 'true';
  return state === 'some' ? 'mixed' : 'false';
}

/**
 * A click on a tile's checkbox. A shift click ticks the range from the anchor only when the anchor is a tile of the same group
 * (`refs`, the group's tiles in order); otherwise it is a plain click, so a range never reaches into another group.
 */
export function pickTile(selection: Selection, refs: readonly string[], ref: string, shift: boolean): void {
  const anchor = selection.anchorKey;
  selection.toggle(ref, { shift: shift && anchor !== undefined && refs.includes(anchor) });
}

/** A click on a group's select-all: ticks every tile of the group unless all are ticked, in which case it unticks them. Other groups are left. */
export function pickGroup(selection: Selection, refs: readonly string[]): void {
  const all = groupState(refs, (ref) => selection.has(ref)) === 'all';
  for (const ref of refs) if (selection.has(ref) === all) selection.toggle(ref);
}

/**
 * The collapsed groups to open when a batch has ended and the list is up to date again: those of `groups` (the tiles as drawn
 * now) that are in `collapsed` and hold a tile the batch failed or skipped and that still has its `reason` to show. A tile that
 * has left the result is in no group.
 */
export function groupsToOpen(
  outcomes: readonly Outcome[],
  groups: readonly BlockGroup[],
  collapsed: ReadonlySet<string>,
  reason: (ref: string) => string | undefined,
): string[] {
  const missed = new Set(outcomes.filter((one) => one.status !== 'ok' && reason(one.key) !== undefined).map((one) => one.key));
  return groups.filter((group) => collapsed.has(group.initiative) && group.tasks.some((tile) => missed.has(tile.ref))).map((group) => group.initiative);
}
