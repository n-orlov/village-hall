// The order logic of the Backlog's reordering (PRD R7, SPEC 11), with no DOM: the `POST /tasks/{ref}/move` request an index change
// makes, the optimistic reorder and its rollback, and the target and disabled state of the five ways to move a tile (To top, To bottom,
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
interface Ordered {
  ref: string;
  initiative: string;
}

/** A move made optimistically: the request to send, the list to show at once, and the list to put back when it fails. */
export interface PendingMove<T extends Ordered> {
  request: MoveRequest;
  /** The whole list with the task already at its new place. */
  next: T[];
  /** The whole list as it was, in its exact prior order. */
  prior: T[];
}

/**
 * The optimistic move of the task `ref` to index `to` of its initiative's group inside `items` (the Backlog's tasks in the order
 * drawn). The group's tasks keep the slots the group held in the list; only their order among themselves changes. `undefined` when
 * the task is not in the list or the move changes nothing.
 */
export function planMove<T extends Ordered>(items: readonly T[], ref: string, to: number): PendingMove<T> | undefined {
  const task = items.find((t) => t.ref === ref);
  if (task === undefined) return undefined;
  const slots: number[] = [];
  items.forEach((t, i) => {
    if (t.initiative === task.initiative) slots.push(i);
  });
  const group = slots.map((i) => items[i]!);
  const from = group.findIndex((t) => t.ref === ref);
  const request = moveRequest(
    group.map((t) => t.ref),
    from,
    to,
  );
  if (request === undefined) return undefined;
  const next = items.slice();
  reordered(group, from, to).forEach((t, k) => {
    next[slots[k]!] = t;
  });
  return { request, next, prior: items.slice() };
}

/** The index just after the last task of `initiative` in `list`, or the end when it holds none. */
function afterGroup<T extends Ordered>(list: readonly T[], initiative: string): number {
  const last = list.map((t) => t.initiative).lastIndexOf(initiative);
  return last < 0 ? list.length : last + 1;
}

/**
 * The list to show when a move fails, from `shown` (the list on screen now, which may hold changes made since the move began: a
 * Quick-add drawn, another group's own optimistic move). Only the moved task's group is put back: the tasks it held before the move
 * return to the exact relative order they had, in the slots they now fill. Every other tile stays where it is, and a task of that
 * group that was not there before the move (a create drawn meanwhile) is kept and placed again by `place`, the index in a list
 * where that task goes by its stored rank. With nothing added meanwhile the result is the exact prior order of that group.
 */
export function rollback<T extends Ordered>(move: PendingMove<T>, shown: readonly T[] = move.next, place?: (list: readonly T[], task: T) => number): T[] {
  const initiative = move.prior.find((t) => t.ref === move.request.ref)?.initiative;
  const before = move.prior.filter((t) => t.initiative === initiative).map((t) => t.ref);
  const known = new Set(before);
  const extras = shown.filter((t) => t.initiative === initiative && !known.has(t.ref));
  const rest = shown.filter((t) => !extras.includes(t));
  const slots: number[] = [];
  rest.forEach((t, i) => {
    if (t.initiative === initiative) slots.push(i);
  });
  const held = new Map(rest.filter((t) => t.initiative === initiative).map((t) => [t.ref, t]));
  const out = rest.slice();
  before
    .filter((ref) => held.has(ref))
    .forEach((ref, k) => {
      out[slots[k]!] = held.get(ref)!;
    });
  for (const extra of extras) {
    const at = place === undefined ? afterGroup(out, extra.initiative) : place(out, extra);
    out.splice(at, 0, extra);
  }
  return out;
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
