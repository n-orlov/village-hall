// The order logic of the Backlog's reordering (PRD R7, SPEC 11), with no DOM: the `POST /tasks/{ref}/move` request an index change
// makes, the optimistic reorder and how it is drawn again when a move fails, and the target and disabled state of the five ways to move a tile (To top, To bottom,
// Move up, Move down, and on the handle ArrowUp, ArrowDown, Home and End). Indexes are positions inside one initiative's group.

/** The body of `POST /tasks/{ref}/move`: exactly one field, as the API requires. */
export type MoveBody = { top: true } | { bottom: true } | { before: string };

/** A move to send: the task and where it goes. */
export interface MoveRequest {
  ref: string;
  body: MoveBody;
}

/** What a tile's controls do. `top` and `bottom` are To top and To bottom; `up` and `down` are Move up and Move down. */
export type MoveAction = 'top' | 'bottom' | 'up' | 'down';

/** The controls of a tile, in the order they are drawn. */
export const MOVE_ACTIONS: readonly MoveAction[] = ['top', 'up', 'down', 'bottom'];

/** The keys of the drag handle that move its task, and what each does. */
const KEY_ACTIONS: Readonly<Record<string, MoveAction>> = {
  ArrowUp: 'up',
  ArrowDown: 'down',
  Home: 'top',
  End: 'bottom',
};

/** Whether `index` is a position of a group of `count` tasks. */
function inside(index: number, count: number): boolean {
  return Number.isInteger(index) && index >= 0 && index < count;
}

/**
 * The index a task ends at when it is dropped into a gap: `slot` is the gap's position in the group as drawn (0 above the first tile,
 * `count` below the last), so the gap just above the task and the one just below it both leave it where it is.
 */
export function slotIndex(from: number, slot: number): number {
  return slot > from ? slot - 1 : slot;
}

/**
 * The request that takes the task at `from` of the group `refs` to index `to` of the order after the move: `top` when it ends first,
 * `bottom` when it ends last, otherwise `before` the task that follows it there. A move that changes nothing (the same index, a
 * group of one, an index outside the group) is `undefined`: no request is sent.
 */
export function moveRequest(refs: readonly string[], from: number, to: number): MoveRequest | undefined {
  const count = refs.length;
  if (count < 2 || !inside(from, count) || !inside(to, count) || from === to) return undefined;
  const ref = refs[from]!;
  if (to === 0) return { ref, body: { top: true } };
  if (to === count - 1) return { ref, body: { bottom: true } };
  const following = refs.filter((_, i) => i !== from)[to]!;
  return { ref, body: { before: following } };
}

/** The group `refs` after the task at `from` is taken out and put back at index `to`; a copy, the argument is not changed. */
export function reordered<T>(items: readonly T[], from: number, to: number): T[] {
  const out = items.slice();
  if (!inside(from, out.length) || !inside(to, out.length)) return out;
  out.splice(to, 0, ...out.splice(from, 1));
  return out;
}

/** The one thing `planMove` needs to know about a task. */
export interface Ordered {
  ref: string;
  initiative: string;
}

/** A move made optimistically: the request to send and the list to show at once. */
export interface PendingMove<T extends Ordered> {
  request: MoveRequest;
  /** The whole list with the task already at its new place. */
  next: T[];
}

/** The indexes of `items` that hold a task of `initiative`, in list order. */
function groupSlots<T extends Ordered>(items: readonly T[], initiative: string): number[] {
  return items.flatMap((t, i) => (t.initiative === initiative ? [i] : []));
}

/** `items` with the tasks of one group put in the order `group`, in the slots `slots` the group holds: a copy. */
function placed<T>(items: readonly T[], slots: readonly number[], group: readonly T[]): T[] {
  const out = items.slice();
  group.forEach((t, k) => {
    out[slots[k]!] = t;
  });
  return out;
}

/**
 * The optimistic move of the task `ref` to index `to` of its initiative's group inside `items` (the Backlog's tasks in the order
 * drawn). The group's tasks keep the slots the group held in the list; only their order among themselves changes. `undefined` when
 * the task is not in the list or the move changes nothing.
 */
export function planMove<T extends Ordered>(items: readonly T[], ref: string, to: number): PendingMove<T> | undefined {
  const task = items.find((t) => t.ref === ref);
  if (task === undefined) return undefined;
  const slots = groupSlots(items, task.initiative);
  const group = slots.map((i) => items[i]!);
  const from = group.findIndex((t) => t.ref === ref);
  const request = moveRequest(
    group.map((t) => t.ref),
    from,
    to,
  );
  if (request === undefined) return undefined;
  return { request, next: placed(items, slots, reordered(group, from, to)) };
}

/**
 * `items` after the server applies `request` to them, as `POST /tasks/{ref}/move` reads its body: the task goes first (`top`) or
 * last (`bottom`) in its initiative's group, or just before the task `before` names. The group keeps the slots it holds; the other
 * groups do not change. A request naming a task the list does not hold, or an anchor outside the task's group, changes nothing.
 * A copy: the argument is not changed.
 */
export function applyMove<T extends Ordered>(items: readonly T[], request: MoveRequest): T[] {
  const task = items.find((t) => t.ref === request.ref);
  if (task === undefined) return items.slice();
  const slots = groupSlots(items, task.initiative);
  const rest = slots.map((i) => items[i]!).filter((t) => t !== task);
  const body = request.body;
  const at = 'before' in body ? rest.findIndex((t) => t.ref === body.before) : 'top' in body ? 0 : rest.length;
  if (at < 0) return items.slice();
  rest.splice(at, 0, task);
  return placed(items, slots, rest);
}

/**
 * The list to show while moves are out: `settled` (the order the server is known to hold, every move that went through applied)
 * with each request still out applied in the order it was sent. When a move fails it is dropped from `out` and the list is drawn
 * again from here, so the tiles it moved go back to the relative order the server holds, while every other move still out (of
 * the same group or another) and every create drawn meanwhile stays shown.
 */
export function replayMoves<T extends Ordered>(settled: readonly T[], out: readonly MoveRequest[]): T[] {
  return out.reduce<T[]>((list, request) => applyMove(list, request), settled.slice());
}

/** One control of a tile: where its task would go, or that it is disabled. */
export interface MoveControl {
  disabled: boolean;
  /** The index the task ends at; `undefined` when the control is disabled. */
  target: number | undefined;
}

/** Where each control would take the task at `index` of a group of `count`, before the check that it moves inside the group. */
const DESTINATIONS: Record<MoveAction, (index: number, count: number) => number> = {
  top: () => 0,
  up: (index) => index - 1,
  down: (index) => index + 1,
  bottom: (index, count) => count - 1,
};

/**
 * The index the control `action` takes the task at `index` of a group of `count` to, or `undefined` when it is disabled: when the
 * task would stay where it is (the first tile's To top, the last tile's To bottom) or leave the group (the first tile's Move up,
 * the last tile's Move down).
 */
export function moveTarget(action: MoveAction, index: number, count: number): number | undefined {
  if (!inside(index, count)) return undefined;
  const to = DESTINATIONS[action](index, count);
  return to === index || !inside(to, count) ? undefined : to;
}

/** The four controls of the tile at `index` in a group of `count`: To top and Move up are disabled on the first, To bottom and Move down on the last, all four in a group of one. */
export function moveControls(index: number, count: number): Record<MoveAction, MoveControl> {
  const control = (action: MoveAction): MoveControl => {
    const target = moveTarget(action, index, count);
    return { disabled: target === undefined, target };
  };
  return { top: control('top'), up: control('up'), down: control('down'), bottom: control('bottom') };
}

/** The action a key of the drag handle stands for (ArrowUp, ArrowDown, Home, End), or `undefined` for any other key. */
export function keyAction(key: string): MoveAction | undefined {
  return Object.hasOwn(KEY_ACTIONS, key) ? KEY_ACTIONS[key] : undefined;
}

/** The index a key takes the task at `index` to, or `undefined` when the key is not a move key or the move is disabled (the first tile's ArrowUp, for one). */
export function keyTarget(key: string, index: number, count: number): number | undefined {
  const action = keyAction(key);
  return action === undefined ? undefined : moveTarget(action, index, count);
}

/**
 * Whether the handle of a tile moved by a key takes the focus back once the move has answered: only when the focus is nowhere (on
 * `body`, or `null`: redrawing the order, or putting it back after a refusal, took it off the moved tile) or still on that handle.
 * Focus the user moved elsewhere while the request was out stays where they put it, so the next key goes where they meant.
 */
export function refocusAfterAnswer<T>(active: T | null, body: T | null, handle: T | null): boolean {
  return handle !== null && (active === null || active === body || active === handle);
}
