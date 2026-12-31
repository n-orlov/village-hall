import { describe, expect, it } from 'vitest';
import {
  columnCount,
  contains,
  DRAG_THRESHOLD,
  DragController,
  dropSlot,
  EDGE_SPEED,
  EDGE_ZONE,
  edgeScroll,
  movedEnough,
  placeholderBox,
  type Box,
  type DragEnv,
  type DragView,
  type Geometry,
  type Press,
} from './backlogDrag';

// A list: four cards 100 tall, 10 apart, 300 wide, from y=0.
const list: Geometry = {
  tiles: [0, 1, 2, 3].map((i) => ({ left: 0, top: i * 110, width: 300, height: 100 })),
  group: { left: 0, top: 0, width: 300, height: 430 },
};
// A grid of three columns, four cards: a b c / d.
const grid: Geometry = {
  tiles: [
    { left: 0, top: 0, width: 100, height: 100 },
    { left: 110, top: 0, width: 100, height: 100 },
    { left: 220, top: 0, width: 100, height: 100 },
    { left: 0, top: 110, width: 100, height: 100 },
  ],
  group: { left: 0, top: 0, width: 320, height: 210 },
};

describe('movedEnough', () => {
  it('starts at 4 px and not before', () => {
    expect(DRAG_THRESHOLD).toBe(4);
    expect(movedEnough({ x: 0, y: 0 }, { x: 3, y: 0 })).toBe(false);
    expect(movedEnough({ x: 0, y: 0 }, { x: 4, y: 0 })).toBe(true);
    expect(movedEnough({ x: 10, y: 10 }, { x: 10, y: 6 })).toBe(true);
    expect(movedEnough({ x: 0, y: 0 }, { x: 2, y: 2 })).toBe(false);
    expect(movedEnough({ x: 0, y: 0 }, { x: 3, y: 3 })).toBe(true);
  });
});

describe('contains', () => {
  const box: Box = { left: 10, top: 20, width: 30, height: 40 };
  it('includes the edges and nothing past them', () => {
    expect(contains(box, { x: 10, y: 20 })).toBe(true);
    expect(contains(box, { x: 40, y: 60 })).toBe(true);
    expect(contains(box, { x: 9, y: 30 })).toBe(false);
    expect(contains(box, { x: 41, y: 30 })).toBe(false);
    expect(contains(box, { x: 20, y: 19 })).toBe(false);
    expect(contains(box, { x: 20, y: 61 })).toBe(false);
  });
});

describe('columnCount', () => {
  it('counts the tiles in the first row', () => {
    expect(columnCount([])).toBe(0);
    expect(columnCount(list.tiles)).toBe(1);
    expect(columnCount(grid.tiles)).toBe(3);
  });
});

describe('dropSlot in a list', () => {
  it('is the gap before a tile in its upper half and after it in its lower half', () => {
    expect(dropSlot(list.tiles, { x: 50, y: 10 })).toBe(0);
    expect(dropSlot(list.tiles, { x: 50, y: 49 })).toBe(0);
    expect(dropSlot(list.tiles, { x: 50, y: 50 })).toBe(1);
    expect(dropSlot(list.tiles, { x: 50, y: 159 })).toBe(1);
    expect(dropSlot(list.tiles, { x: 50, y: 170 })).toBe(2);
    expect(dropSlot(list.tiles, { x: 50, y: 425 })).toBe(4);
  });
  it('uses the nearest tile in a gap and beyond either end', () => {
    expect(dropSlot(list.tiles, { x: 50, y: 105 })).toBe(1);
    expect(dropSlot(list.tiles, { x: 50, y: -50 })).toBe(0);
    expect(dropSlot(list.tiles, { x: 50, y: 900 })).toBe(4);
    expect(dropSlot([], { x: 0, y: 0 })).toBe(0);
  });
});

describe('dropSlot in a grid', () => {
  it('is before a tile left of its middle and after it right of it', () => {
    expect(dropSlot(grid.tiles, { x: 10, y: 50 })).toBe(0);
    expect(dropSlot(grid.tiles, { x: 90, y: 50 })).toBe(1);
    expect(dropSlot(grid.tiles, { x: 120, y: 50 })).toBe(1);
    expect(dropSlot(grid.tiles, { x: 300, y: 50 })).toBe(3);
    expect(dropSlot(grid.tiles, { x: 10, y: 150 })).toBe(3);
    expect(dropSlot(grid.tiles, { x: 300, y: 150 })).toBe(4);
  });
});

describe('placeholderBox', () => {
  it('is a bar across the list in the gap, relative to the list', () => {
    expect(placeholderBox(list, 0)).toEqual({ left: 0, top: -8, width: 300, height: 4 });
    expect(placeholderBox(list, 2)).toEqual({ left: 0, top: 212, width: 300, height: 4 });
    expect(placeholderBox(list, 4)).toEqual({ left: 0, top: 434, width: 300, height: 4 });
  });
  it('is a bar beside a card in the grid', () => {
    expect(placeholderBox(grid, 1)).toEqual({ left: 102, top: 0, width: 4, height: 100 });
    expect(placeholderBox(grid, 4)).toEqual({ left: 104, top: 110, width: 4, height: 100 });
  });
  it('is nothing for no tiles', () => {
    expect(placeholderBox({ tiles: [], group: list.group }, 0)).toBeUndefined();
  });
  it('is relative to the group when it is not at the origin', () => {
    const moved: Geometry = {
      tiles: list.tiles.map((t) => ({ ...t, left: t.left + 40, top: t.top + 500 })),
      group: { ...list.group, left: 40, top: 500 },
    };
    expect(placeholderBox(moved, 1)).toEqual({ left: 0, top: 102, width: 300, height: 4 });
  });
});

describe('edgeScroll', () => {
  it('is zero away from the edges', () => {
    expect(edgeScroll(EDGE_ZONE, 800)).toBe(0);
    expect(edgeScroll(400, 800)).toBe(0);
    expect(edgeScroll(800 - EDGE_ZONE, 800)).toBe(0);
  });
  it('scrolls up near the top and down near the bottom, faster nearer the edge', () => {
    expect(edgeScroll(0, 800)).toBe(-EDGE_SPEED);
    expect(edgeScroll(EDGE_ZONE / 2, 800)).toBe(-EDGE_SPEED / 2);
    expect(edgeScroll(800, 800)).toBe(EDGE_SPEED);
    expect(edgeScroll(800 - EDGE_ZONE / 2, 800)).toBe(EDGE_SPEED / 2);
    expect(edgeScroll(-100, 800)).toBe(-EDGE_SPEED);
    expect(edgeScroll(900, 800)).toBe(EDGE_SPEED);
  });
});

/** A page for the controller: the geometry it reports, the frames it holds, and what it was told. */
function page(geometry: Geometry | undefined = list) {
  const log = {
    shown: [] as (DragView | undefined)[],
    drops: [] as [string, number][],
    scrolls: [] as number[],
    frames: [] as (() => void)[],
    cancelled: 0,
    holds: [] as string[],
    geometry: geometry as Geometry | undefined,
    height: 800,
  };
  const env: DragEnv = {
    geometry: () => log.geometry,
    viewportHeight: () => log.height,
    scrollBy: (dy) => log.scrolls.push(dy),
    frame: (cb) => {
      const run = () => {
        log.frames = log.frames.filter((f) => f !== run);
        cb();
      };
      log.frames.push(run);
      return () => {
        log.cancelled += 1;
        log.frames = log.frames.filter((f) => f !== run);
      };
    },
    show: (view) => log.shown.push(view),
    drop: (ref, to) => {
      log.drops.push([ref, to]);
      log.holds.push(`drop ${ref}`);
    },
    hold: (on) => log.holds.push(on ? 'hold' : 'release'),
  };
  return { log, controller: new DragController(env) };
}

const press = (index: number, x = 50, y = index * 110 + 50): Press => ({ pointerId: 1, point: { x, y }, ref: `t-${index}`, group: 'g', index });

describe('DragController', () => {
  it('drops inside the group at the gap: one drop, the task and its new index', () => {
    const { log, controller } = page();
    expect(controller.down(press(0))).toBe(true);
    controller.move(1, { x: 50, y: 170 });
    expect(controller.dragging).toBe(true);
    expect(log.shown.at(-1)).toEqual({ ref: 't-0', group: 'g', placeholder: { left: 0, top: 212, width: 300, height: 4 } });
    expect(controller.up(1, { x: 50, y: 170 })).toBe(true);
    expect(log.drops).toEqual([['t-0', 1]]);
    expect(log.shown.at(-1)).toBeUndefined();
    expect(controller.following).toBe(false);
  });

  it('drops first and last', () => {
    const top = page();
    top.controller.down(press(2));
    top.controller.move(1, { x: 50, y: 5 });
    top.controller.up(1, { x: 50, y: 5 });
    expect(top.log.drops).toEqual([['t-2', 0]]);
    const bottom = page();
    bottom.controller.down(press(1));
    bottom.controller.move(1, { x: 50, y: 428 });
    bottom.controller.up(1, { x: 50, y: 428 });
    expect(bottom.log.drops).toEqual([['t-1', 3]]);
  });

  it('sends nothing for a drop at the place the task already is (the gap above or below it)', () => {
    const { log, controller } = page();
    controller.down(press(1));
    controller.move(1, { x: 50, y: 112 });
    controller.up(1, { x: 50, y: 112 });
    controller.down(press(1));
    controller.move(1, { x: 50, y: 205 });
    controller.up(1, { x: 50, y: 205 });
    expect(log.drops).toEqual([]);
  });

  it('does not start before 4 px, and a release without a drag sends nothing and is not a drag', () => {
    const { log, controller } = page();
    controller.down(press(0));
    controller.move(1, { x: 52, y: 52 });
    expect(controller.dragging).toBe(false);
    expect(controller.following).toBe(true);
    expect(log.shown).toEqual([]);
    expect(log.frames).toHaveLength(0);
    expect(controller.up(1, { x: 52, y: 52 })).toBe(false);
    expect(log.drops).toEqual([]);
    expect(controller.following).toBe(false);
  });

  it('sends nothing for a drop outside the group, and shows no placeholder there', () => {
    const { log, controller } = page();
    controller.down(press(0));
    controller.move(1, { x: 50, y: 170 });
    controller.move(1, { x: 500, y: 170 });
    expect(log.shown.at(-1)).toEqual({ ref: 't-0', group: 'g', placeholder: undefined });
    controller.up(1, { x: 500, y: 170 });
    expect(log.drops).toEqual([]);
    controller.down(press(0));
    controller.move(1, { x: 50, y: 900 });
    controller.up(1, { x: 50, y: 900 });
    expect(log.drops).toEqual([]);
  });

  it('judges a drop where the pointer is released, not where it last moved: a release just outside the group sends nothing', () => {
    const { log, controller } = page();
    controller.down(press(1));
    // The last move is 1 px inside the group's left edge, at the gap above the first card ...
    controller.move(1, { x: 1, y: 5 });
    expect(log.shown.at(-1)?.placeholder).toBeDefined();
    // ... and the release is 2 px outside it.
    expect(controller.up(1, { x: -2, y: 5 })).toBe(true);
    expect(log.drops).toEqual([]);
    expect(log.shown.at(-1)).toBeUndefined();
    expect(controller.following).toBe(false);
  });

  it('drops at the gap the pointer is released at when it differs from the last move', () => {
    const { log, controller } = page();
    controller.down(press(0));
    controller.move(1, { x: 50, y: 170 });
    controller.up(1, { x: 50, y: 428 });
    expect(log.drops).toEqual([['t-0', 3]]);
    // A drag whose last move was outside the group still drops when it is released inside it.
    controller.down(press(3));
    controller.move(1, { x: 500, y: 170 });
    controller.up(1, { x: 50, y: 5 });
    expect(log.drops).toEqual([
      ['t-0', 3],
      ['t-3', 0],
    ]);
  });

  it('a release far from the press that never became a drag sends nothing', () => {
    const { log, controller } = page();
    controller.down(press(0));
    expect(controller.up(1, { x: 50, y: 428 })).toBe(false);
    expect(log.drops).toEqual([]);
    expect(log.shown).toEqual([]);
  });

  it('sends nothing when the group is gone from the page', () => {
    const { log, controller } = page();
    controller.down(press(0));
    controller.move(1, { x: 50, y: 170 });
    log.geometry = undefined;
    controller.move(1, { x: 50, y: 180 });
    controller.up(1, { x: 50, y: 180 });
    expect(log.drops).toEqual([]);
  });

  it('cancels with nothing sent, and a later release does nothing', () => {
    const { log, controller } = page();
    controller.down(press(0));
    controller.move(1, { x: 50, y: 170 });
    controller.cancel();
    expect(log.shown.at(-1)).toBeUndefined();
    expect(controller.following).toBe(false);
    controller.move(1, { x: 50, y: 300 });
    expect(controller.up(1, { x: 50, y: 300 })).toBe(false);
    expect(log.drops).toEqual([]);
    expect(log.frames).toHaveLength(0);
  });

  it('holds the page'+"'"+'s live refreshes from the first move past 4 px to the end of the drag, after the drop is handed over', () => {
    const { log, controller } = page();
    controller.down(press(0));
    controller.move(1, { x: 52, y: 52 });
    expect(log.holds).toEqual([]); // a press that has not become a drag holds nothing
    controller.move(1, { x: 50, y: 170 });
    controller.move(1, { x: 50, y: 171 });
    expect(log.holds).toEqual(['hold']);
    controller.up(1, { x: 50, y: 170 });
    expect(log.holds).toEqual(['hold', 'drop t-0', 'release']);
  });

  it('releases the hold on Escape, on a drop outside the group and on a release in place, and never for a press that did not move', () => {
    const escaped = page();
    escaped.controller.down(press(0));
    escaped.controller.move(1, { x: 50, y: 170 });
    escaped.controller.cancel();
    expect(escaped.log.holds).toEqual(['hold', 'release']);
    const outside = page();
    outside.controller.down(press(0));
    outside.controller.move(1, { x: 500, y: 170 });
    outside.controller.up(1, { x: 500, y: 170 });
    expect(outside.log.holds).toEqual(['hold', 'release']);
    const still = page();
    still.controller.down(press(0));
    still.controller.up(1, { x: 50, y: 50 });
    still.controller.down(press(0));
    still.controller.cancel();
    expect(still.log.holds).toEqual([]);
  });

  it('a cancel for the dragged group sends no drop, releases the hold on live refreshes and lets another drag start', () => {
    const { log, controller } = page();
    controller.down(press(0));
    controller.move(1, { x: 50, y: 170 });
    controller.cancelIn(['other', 'g']);
    expect(log.holds).toEqual(['hold', 'release']);
    expect(log.shown.at(-1)).toBeUndefined();
    expect(log.frames).toHaveLength(0);
    expect(controller.up(1, { x: 50, y: 170 })).toBe(false);
    expect(log.drops).toEqual([]);
    expect(controller.down(press(1))).toBe(true);
    controller.move(1, { x: 50, y: 5 });
    controller.up(1, { x: 50, y: 5 });
    expect(log.drops).toEqual([['t-1', 0]]);
    expect(log.holds).toEqual(['hold', 'release', 'hold', 'drop t-1', 'release']);
  });

  it('a cancel for the group of a press that never moved sends nothing and lets another drag start', () => {
    const { log, controller } = page();
    controller.down(press(0));
    controller.cancelIn(['g']);
    expect(controller.following).toBe(false);
    expect(log.holds).toEqual([]);
    expect(controller.down(press(1))).toBe(true);
  });

  it('a cancel for another group leaves the drag alone', () => {
    const { log, controller } = page();
    controller.down(press(0));
    controller.move(1, { x: 50, y: 170 });
    const shown = log.shown.length;
    controller.cancelIn(['other']);
    controller.cancelIn([]);
    expect(controller.dragging).toBe(true);
    expect(log.shown).toHaveLength(shown);
    expect(log.holds).toEqual(['hold']);
    controller.up(1, { x: 50, y: 170 });
    expect(log.drops).toEqual([['t-0', 1]]);
    expect(log.holds).toEqual(['hold', 'drop t-0', 'release']);
  });

  it('a cancel for a group with no press does nothing', () => {
    const { log, controller } = page();
    controller.cancelIn(['g']);
    expect(log.holds).toEqual([]);
    expect(log.shown).toEqual([]);
  });

  it('cancelling a press that never moved shows nothing', () => {
    const { log, controller } = page();
    controller.down(press(0));
    controller.cancel();
    expect(log.shown).toEqual([]);
    expect(controller.following).toBe(false);
  });

  it('follows one pointer: a second press and another pointer are ignored', () => {
    const { log, controller } = page();
    expect(controller.down(press(0))).toBe(true);
    expect(controller.down({ ...press(1), pointerId: 2 })).toBe(false);
    controller.move(2, { x: 50, y: 300 });
    expect(controller.dragging).toBe(false);
    controller.move(1, { x: 50, y: 170 });
    expect(controller.up(2, { x: 50, y: 170 })).toBe(false);
    expect(controller.dragging).toBe(true);
    controller.up(1, { x: 50, y: 170 });
    expect(log.drops).toEqual([['t-0', 1]]);
  });

  it('ignores moves and releases with no press', () => {
    const { log, controller } = page();
    controller.move(1, { x: 50, y: 170 });
    expect(controller.up(1, { x: 50, y: 170 })).toBe(false);
    expect(log.shown).toEqual([]);
  });

  it('scrolls the page each frame while the pointer is near an edge, and reads the gap again after it', () => {
    const { log, controller } = page();
    controller.down(press(0, 50, 400));
    controller.move(1, { x: 50, y: 790 });
    expect(log.frames).toHaveLength(1);
    const shownBefore = log.shown.length;
    log.frames[0]!();
    expect(log.scrolls).toEqual([20]);
    expect(log.shown.length).toBe(shownBefore + 1);
    expect(log.frames).toHaveLength(1);
    // Away from the edge a frame scrolls nothing and does not read the gap again.
    controller.move(1, { x: 50, y: 300 });
    const scrolled = log.scrolls.length;
    const shown = log.shown.length;
    log.frames[0]!();
    expect(log.scrolls).toHaveLength(scrolled);
    expect(log.shown).toHaveLength(shown);
    // Ending the drag cancels the frame.
    controller.up(1, { x: 50, y: 300 });
    expect(log.frames).toHaveLength(0);
    expect(log.cancelled).toBeGreaterThan(0);
  });

  it('scrolls up near the top edge', () => {
    const { log, controller } = page();
    controller.down(press(0, 50, 100));
    controller.move(1, { x: 50, y: 4 });
    log.frames[0]!();
    expect(log.scrolls[0]).toBeLessThan(0);
  });

  it('a frame that runs after the drag ended does nothing', () => {
    const { log, controller } = page();
    controller.down(press(0));
    controller.move(1, { x: 50, y: 170 });
    const frame = log.frames[0]!;
    controller.cancel();
    frame();
    expect(log.scrolls).toEqual([]);
    expect(log.frames).toHaveLength(0);
  });

  it('works in a grid: a drop to the right of a card in the first row', () => {
    const { log, controller } = page(grid);
    controller.down({ pointerId: 1, point: { x: 50, y: 50 }, ref: 'a', group: 'g', index: 0 });
    controller.move(1, { x: 290, y: 50 });
    controller.up(1, { x: 290, y: 50 });
    expect(log.drops).toEqual([['a', 2]]);
  });
});
