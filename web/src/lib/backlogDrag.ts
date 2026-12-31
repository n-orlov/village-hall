// The pointer drag of the Backlog's reordering (PRD R7, SPEC 11), with no DOM of its own: mouse, touch and pen all arrive as pointer
// events (no HTML5 drag-and-drop, no library). A press on a tile's handle becomes a drag after DRAG_THRESHOLD px of movement; the
// pointer picks a gap of the tile's initiative group (a placeholder shows it); the page scrolls while the pointer is near an edge;
// a release inside the group moves the task there, and a release outside it, Escape, a collapse of the group or a press that never
// moved send nothing.
// Boxes are in client coordinates; the DOM, the clock and the scroll come in through `DragEnv`, so the whole gesture is testable.

import { slotIndex } from './backlogOrder';

/** How far, in px, the pointer must move from where it went down before the press becomes a drag. */
export const DRAG_THRESHOLD = 4;
/** How close to the top or bottom edge of the viewport, in px, the pointer must be for the page to scroll. */
export const EDGE_ZONE = 64;
/** The most the page scrolls in one frame, in px, with the pointer on the edge itself. */
export const EDGE_SPEED = 24;
/** The thickness of the placeholder, in px, and how far it sits from the tile it is beside (half the grid's gap, less its own half). */
const BAR = 4;
const BAR_OFFSET = 8;

export interface Point {
  x: number;
  y: number;
}

export interface Box {
  left: number;
  top: number;
  width: number;
  height: number;
}

/** The boxes of one initiative group: its tiles in the order drawn, and the list that holds them. */
export interface Geometry {
  tiles: Box[];
  group: Box;
}

/** Whether the pointer has moved far enough from where it went down to start a drag. */
export function movedEnough(from: Point, to: Point): boolean {
  return Math.hypot(to.x - from.x, to.y - from.y) >= DRAG_THRESHOLD;
}

/** Whether `point` is inside `box`. */
export function contains(box: Box, point: Point): boolean {
  return point.x >= box.left && point.x <= box.left + box.width && point.y >= box.top && point.y <= box.top + box.height;
}

/** How far `point` is from `box` along each axis, vertical first: 0 inside it. The row it is at wins over the column. */
function distance(box: Box, point: Point): [number, number] {
  const dx = Math.max(box.left - point.x, 0, point.x - (box.left + box.width));
  const dy = Math.max(box.top - point.y, 0, point.y - (box.top + box.height));
  return [dy, dx];
}

/** Whether the distance `a` is shorter than `b`: by the vertical one first, then the horizontal one. */
function nearer(a: [number, number], b: [number, number]): boolean {
  return a[0] < b[0] || (a[0] === b[0] && a[1] < b[1]);
}

/** How many tiles share the first one's row: 1 in a list, 2 or 3 in the grid. */
export function columnCount(tiles: readonly Box[]): number {
  const first = tiles[0];
  if (first === undefined) return 0;
  return tiles.filter((t) => Math.abs(t.top - first.top) < 1).length;
}

/**
 * The gap of the group the pointer is at: 0 above the first tile, `tiles.length` below the last. The tile nearest the pointer is the
 * one it is at; the gap is before that tile when the pointer is in its first half (above the middle in a list, left of it in a grid).
 */
export function dropSlot(tiles: readonly Box[], point: Point): number {
  let nearest = 0;
  let best: [number, number] = [Infinity, Infinity];
  tiles.forEach((t, i) => {
    const d = distance(t, point);
    if (nearer(d, best)) {
      best = d;
      nearest = i;
    }
  });
  const tile = tiles[nearest];
  if (tile === undefined) return 0;
  const grid = columnCount(tiles) > 1;
  const before = grid ? point.x < tile.left + tile.width / 2 : point.y < tile.top + tile.height / 2;
  return before ? nearest : nearest + 1;
}

/** The placeholder of gap `slot`, in the coordinates of the group's list: a bar across the list between two cards, or a bar beside a card in the grid. */
export function placeholderBox(geometry: Geometry, slot: number): Box | undefined {
  const { tiles, group } = geometry;
  const last = tiles[tiles.length - 1];
  if (last === undefined) return undefined;
  const grid = columnCount(tiles) > 1;
  const at = tiles[slot];
  const edge = at ?? last;
  const near = at === undefined ? (grid ? edge.left + edge.width + BAR_OFFSET / 2 : edge.top + edge.height + BAR_OFFSET / 2) : grid ? edge.left - BAR_OFFSET : edge.top - BAR_OFFSET;
  const box = grid ? { left: near, top: edge.top, width: BAR, height: edge.height } : { left: group.left, top: near, width: group.width, height: BAR };
  return { left: box.left - group.left, top: box.top - group.top, width: box.width, height: box.height };
}

/** How far, in px, the page scrolls this frame for a pointer at `y` in a viewport `height` tall: up (negative) near the top, down near the bottom, 0 elsewhere. */
export function edgeScroll(y: number, height: number): number {
  if (y < EDGE_ZONE) return -Math.round((EDGE_SPEED * Math.min(EDGE_ZONE - y, EDGE_ZONE)) / EDGE_ZONE);
  if (y > height - EDGE_ZONE) return Math.round((EDGE_SPEED * Math.min(y - (height - EDGE_ZONE), EDGE_ZONE)) / EDGE_ZONE);
  return 0;
}

/** What the page draws of a drag: the task being dragged, and the placeholder (none while the pointer is outside the group). */
export interface DragView {
  ref: string;
  /** The slug of the task's initiative: the group that shows the placeholder. */
  group: string;
  placeholder: Box | undefined;
}

/** What the controller needs from the page. */
export interface DragEnv {
  /** The boxes of the group `group` as drawn now; `undefined` when it is gone. */
  geometry(group: string): Geometry | undefined;
  viewportHeight(): number;
  scrollBy(dy: number): void;
  /** Runs `callback` on the next animation frame; the result cancels it. */
  frame(callback: () => void): () => void;
  /** The drag to draw, or `undefined` when none. */
  show(view: DragView | undefined): void;
  /** The task `ref` is dropped at index `to` of its group. */
  drop(ref: string, to: number): void;
  /** A drag began (`true`) or is over (`false`, after any drop was handed over): the page holds its live refreshes in between. */
  hold(on: boolean): void;
}

/** A press on a handle. */
export interface Press {
  pointerId: number;
  point: Point;
  ref: string;
  group: string;
  /** The task's index in its group. */
  index: number;
}

/** One drag at a time: press, move, release (or cancel), with the page scrolling at the edges. */
export class DragController {
  private press: Press | undefined;
  private active = false;
  private point: Point = { x: 0, y: 0 };
  private cancelFrame: (() => void) | undefined;
  private slot: number | undefined;

  constructor(private readonly env: DragEnv) {}

  /** Whether a press is being followed (a drag, or a press that has not moved far enough yet). */
  get following(): boolean {
    return this.press !== undefined;
  }

  /** Whether the press has become a drag. */
  get dragging(): boolean {
    return this.active;
  }

  /** A pointer went down on a handle. A second press while one is followed is ignored. */
  down(press: Press): boolean {
    if (this.press !== undefined) return false;
    this.press = press;
    this.point = press.point;
    this.active = false;
    this.slot = undefined;
    return true;
  }

  /** The pointer moved; only the pointer that went down counts. */
  move(pointerId: number, point: Point): void {
    const press = this.press;
    if (press === undefined || press.pointerId !== pointerId) return;
    this.point = point;
    if (!this.active) {
      if (!movedEnough(press.point, point)) return;
      this.active = true;
      this.env.hold(true);
      this.schedule();
    }
    this.update();
  }

  /**
   * The pointer was released at `point`. The drop is judged where the pointer is released, never where it last moved: a release inside
   * the group, after a drag, moves the task to the gap at `point`; anything else sends nothing. Returns whether it was a drag.
   */
  up(pointerId: number, point: Point): boolean {
    const press = this.press;
    if (press === undefined || press.pointerId !== pointerId) return false;
    const wasDragging = this.active;
    if (wasDragging) {
      this.point = point;
      this.update();
    }
    const slot = this.slot;
    this.end();
    if (wasDragging && slot !== undefined) {
      const to = slotIndex(press.index, slot);
      if (to !== press.index) this.env.drop(press.ref, to);
    }
    if (wasDragging) this.env.hold(false); // after the drop, so a held refresh waits for the move it sent as well
    return wasDragging;
  }

  /** Escape, a cancelled pointer or a lost capture: nothing is sent and the order stays. */
  cancel(): void {
    const wasDragging = this.active;
    this.end();
    if (wasDragging) this.env.hold(false);
  }

  /**
   * The groups `groups` are being collapsed: a press or a drag on a tile of one of them is cancelled. Its handle leaves the
   * page, and a removed element hears neither the release nor the lost capture, which would leave the page on hold.
   */
  cancelIn(groups: readonly string[]): void {
    if (this.press !== undefined && groups.includes(this.press.group)) this.cancel();
  }

  private end(): void {
    this.cancelFrame?.();
    this.cancelFrame = undefined;
    const wasDragging = this.active;
    this.press = undefined;
    this.active = false;
    this.slot = undefined;
    if (wasDragging) this.env.show(undefined);
  }

  /** Reads the geometry now and puts the placeholder at the gap the pointer is at, or nowhere when it is outside the group. */
  private update(): void {
    const press = this.press;
    if (press === undefined) return;
    const geometry = this.env.geometry(press.group);
    if (geometry === undefined || !contains(geometry.group, this.point)) {
      this.slot = undefined;
      this.env.show({ ref: press.ref, group: press.group, placeholder: undefined });
      return;
    }
    this.slot = dropSlot(geometry.tiles, this.point);
    this.env.show({ ref: press.ref, group: press.group, placeholder: placeholderBox(geometry, this.slot) });
  }

  /** While dragging, each frame scrolls the page when the pointer is near an edge and then reads the gap again, since the tiles moved under it. */
  private schedule(): void {
    this.cancelFrame = this.env.frame(() => {
      if (!this.active) return;
      const dy = edgeScroll(this.point.y, this.env.viewportHeight());
      if (dy !== 0) {
        this.env.scrollBy(dy);
        this.update();
      }
      this.schedule();
    });
  }
}
