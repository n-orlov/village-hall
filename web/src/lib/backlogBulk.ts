// The model of the Backlog's bulk To top and To bottom (PRD R8, SPEC 11): which ticked tiles of each initiative group move, the
// order the moves are sent in, the groups and tiles that need no request, the words around them and the flag that turns the bulk
// controls off while the read shown is not current. A group's ticked work tiles move as a block in their current relative order:
// To top sends `{top: true}` for them from last to first (so they end first in their order), To bottom `{bottom: true}` from first
// to last; groups go in display order. No DOM, no Svelte.
import type { BatchItem, Step } from './batch';
import type { BacklogState } from './backlog';
import type { MoveBody } from './backlogOrder';
import { bulkDisabled } from './nowBulk';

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
 * The step of a plan: sends the one move of the item it is given through `move` (the store's `move(ref, to)`, which answers the
 * message of a refusal or a failure, or nothing). A refusal fails the item with that message; an item with no move sends nothing.
 */
export function blockStep(plan: BlockPlan, move: (ref: string, to: number) => Promise<string | undefined>): Step {
  return async (item) => {
    const one = plan.moves.get(item.ref);
    if (one === undefined) return;
    const message = await move(one.ref, one.to);
    if (message !== undefined) throw new Error(message);
  };
}

/**
 * Whether the bulk buttons, the group select-alls and the checkboxes are off: while the read shown is pending (the first read or
 * a read for new filters is out) or failed, the tiles drawn do not answer the filters.
 */
export function backlogBulkDisabled(state: Pick<BacklogState, 'loading' | 'error'>): boolean {
  return bulkDisabled({ pending: state.loading, failed: !state.loading && state.error !== undefined }, false);
}
