import { describe, expect, it } from 'vitest';
import { BatchRunner, type Step } from './batch';
import { Selection } from './selection';
import {
  backlogBulkDisabled,
  blockLabel,
  blockOrder,
  blockStep,
  groupAria,
  groupLabel,
  groupState,
  groupsToOpen,
  MOVE_PROGRESS,
  MOVE_VERB,
  movableCount,
  moveMessage,
  pickGroup,
  pickTile,
  planBlockMove,
  tileLabel,
  WATCH_SKIP,
  type BlockGroup,
  type BlockPlan,
  type BlockTile,
} from './backlogBulk';

const work = (ref: string): BlockTile => ({ ref, kind: 'work' });
const watch = (ref: string): BlockTile => ({ ref, kind: 'watch' });
const group = (initiative: string, ...tasks: BlockTile[]): BlockGroup => ({ initiative, tasks });
const A = group('aa', work('aa-1'), work('aa-2'), work('aa-3'), work('aa-4'), work('aa-5'));
const B = group('bb', work('bb-1'), work('bb-2'), work('bb-3'));
const ticks = (...refs: string[]) => new Set(refs);
const sent = (plan: BlockPlan) => plan.items.filter((i) => plan.moves.has(i.ref)).map((i) => i.ref);

describe('To top of tiles spread through a group', () => {
  it('sends top for the ticked tiles from last to first, each to index 0', () => {
    const plan = planBlockMove('top', [A], ticks('aa-2', 'aa-4', 'aa-5'));
    expect(plan.items.map((i) => i.ref)).toEqual(['aa-5', 'aa-4', 'aa-2']);
    expect([...plan.moves.values()]).toEqual([
      { ref: 'aa-5', to: 0, body: { top: true } },
      { ref: 'aa-4', to: 0, body: { top: true } },
      { ref: 'aa-2', to: 0, body: { top: true } },
    ]);
  });

  it('gives every item its own ref as the key and no skip', () => {
    const plan = planBlockMove('top', [A], ticks('aa-3'));
    expect(plan.items).toEqual([{ key: 'aa-3', ref: 'aa-3' }]);
    expect(plan.action).toBe('top');
  });

  it('leaves the unticked tiles out of the plan', () => {
    const plan = planBlockMove('top', [A], ticks('aa-3', 'aa-5'));
    expect(plan.items.map((i) => i.ref)).not.toContain('aa-1');
    expect(plan.moves.has('aa-4')).toBe(false);
  });
});

describe('To bottom of tiles spread through a group', () => {
  it('sends bottom for the ticked tiles from first to last, each to the last index', () => {
    const plan = planBlockMove('bottom', [A], ticks('aa-1', 'aa-3', 'aa-4'));
    expect(plan.items.map((i) => i.ref)).toEqual(['aa-1', 'aa-3', 'aa-4']);
    expect([...plan.moves.values()]).toEqual([
      { ref: 'aa-1', to: 4, body: { bottom: true } },
      { ref: 'aa-3', to: 4, body: { bottom: true } },
      { ref: 'aa-4', to: 4, body: { bottom: true } },
    ]);
  });

  it('counts the last index over the whole group, watch tiles included', () => {
    const plan = planBlockMove('bottom', [group('aa', work('aa-1'), watch('aa-2'), work('aa-3'))], ticks('aa-1'));
    expect(plan.moves.get('aa-1')).toEqual({ ref: 'aa-1', to: 2, body: { bottom: true } });
  });
});

describe('two groups', () => {
  it('goes through the groups in display order, each in its own request order (To top)', () => {
    const plan = planBlockMove('top', [A, B], ticks('bb-2', 'bb-3', 'aa-3', 'aa-5'));
    expect(plan.items.map((i) => i.ref)).toEqual(['aa-5', 'aa-3', 'bb-3', 'bb-2']);
    expect(sent(plan)).toEqual(['aa-5', 'aa-3', 'bb-3', 'bb-2']);
  });

  it('goes through the groups in display order, each in its own request order (To bottom)', () => {
    const plan = planBlockMove('bottom', [A, B], ticks('bb-1', 'bb-2', 'aa-1', 'aa-2'));
    expect(plan.items.map((i) => i.ref)).toEqual(['aa-1', 'aa-2', 'bb-1', 'bb-2']);
    expect(plan.moves.get('bb-1')).toEqual({ ref: 'bb-1', to: 2, body: { bottom: true } });
    expect(plan.moves.get('aa-1')).toEqual({ ref: 'aa-1', to: 4, body: { bottom: true } });
  });

  it('follows the order the groups are drawn in, not their names', () => {
    const plan = planBlockMove('top', [B, A], ticks('aa-3', 'bb-3'));
    expect(plan.items.map((i) => i.ref)).toEqual(['bb-3', 'aa-3']);
  });
});

describe('a watch tile in a mixed group', () => {
  const mixed = group('aa', work('aa-1'), watch('aa-2'), work('aa-3'), watch('aa-4'));

  it('is skipped with its reason and sends no request', () => {
    const plan = planBlockMove('top', [mixed], ticks('aa-2', 'aa-3'));
    expect(plan.items).toEqual([
      { key: 'aa-3', ref: 'aa-3' },
      { key: 'aa-2', ref: 'aa-2', skip: WATCH_SKIP },
    ]);
    expect(plan.moves.has('aa-2')).toBe(false);
    expect([...plan.moves.keys()]).toEqual(['aa-3']);
  });

  it('is never part of the block the work tiles must form', () => {
    // the work tiles aa-1 and aa-3 are not the first two tiles of the group (the watch tile sits between them)
    const plan = planBlockMove('top', [mixed], ticks('aa-1', 'aa-3', 'aa-2'));
    expect([...plan.moves.keys()]).toEqual(['aa-3', 'aa-1']);
  });

  it('says why in words an operator reads', () => {
    expect(WATCH_SKIP).toBe('watch task, not reordered');
  });

  it('is skipped on To bottom too, in the order drawn', () => {
    const plan = planBlockMove('bottom', [mixed], ticks('aa-4', 'aa-1'));
    expect(plan.items).toEqual([
      { key: 'aa-1', ref: 'aa-1' },
      { key: 'aa-4', ref: 'aa-4', skip: WATCH_SKIP },
    ]);
  });

  it('is not counted by the bar button of the move', () => {
    expect(movableCount([mixed, B], ticks('aa-1', 'aa-2', 'aa-4', 'bb-1'))).toBe(2);
  });
});

describe('a block already in place', () => {
  it('at the top sends nothing for To top and counts every tile ok', async () => {
    const plan = planBlockMove('top', [A], ticks('aa-1', 'aa-2'));
    expect(plan.moves.size).toBe(0);
    expect(plan.items.map((i) => i.ref)).toEqual(['aa-2', 'aa-1']);
    const calls: string[] = [];
    const selection = new Selection();
    selection.setVisible(['aa-1', 'aa-2', 'aa-3']);
    selection.toggle('aa-1');
    selection.toggle('aa-2');
    const result = await new BatchRunner().run(plan.items, blockStep(plan, async (ref) => void calls.push(ref)), { selection, verb: MOVE_VERB });
    expect(calls).toEqual([]);
    expect(result?.outcomes).toEqual([
      { key: 'aa-2', ref: 'aa-2', status: 'ok' },
      { key: 'aa-1', ref: 'aa-1', status: 'ok' },
    ]);
    expect(result?.summary).toBe('Moved 2');
    expect(selection.count).toBe(0);
  });

  it('at the bottom sends nothing for To bottom and counts every tile ok', async () => {
    const plan = planBlockMove('bottom', [A], ticks('aa-4', 'aa-5'));
    expect(plan.moves.size).toBe(0);
    expect(plan.items).toEqual([
      { key: 'aa-4', ref: 'aa-4' },
      { key: 'aa-5', ref: 'aa-5' },
    ]);
    const calls: string[] = [];
    const selection = new Selection();
    selection.setVisible(['aa-1', 'aa-2', 'aa-3', 'aa-4', 'aa-5']);
    selection.toggle('aa-4');
    selection.toggle('aa-5');
    const result = await new BatchRunner().run(plan.items, blockStep(plan, async (ref) => void calls.push(ref)), { selection, verb: MOVE_VERB });
    expect(calls).toEqual([]);
    expect(result?.outcomes).toEqual([
      { key: 'aa-4', ref: 'aa-4', status: 'ok' },
      { key: 'aa-5', ref: 'aa-5', status: 'ok' },
    ]);
    expect(result?.summary).toBe('Moved 2');
    expect(selection.count).toBe(0);
  });

  it('a single tile that is first (To top) or last (To bottom) sends nothing', () => {
    expect(planBlockMove('top', [A], ticks('aa-1')).moves.size).toBe(0);
    expect(planBlockMove('bottom', [A], ticks('aa-5')).moves.size).toBe(0);
  });

  it('is not in place at the other edge', () => {
    expect(planBlockMove('bottom', [A], ticks('aa-1', 'aa-2')).moves.size).toBe(2);
    expect(planBlockMove('top', [A], ticks('aa-4', 'aa-5')).moves.size).toBe(2);
  });

  it('is not in place when a gap or another tile sits inside the edge', () => {
    expect(planBlockMove('top', [A], ticks('aa-1', 'aa-3')).moves.size).toBe(2);
    expect(planBlockMove('bottom', [A], ticks('aa-3', 'aa-5')).moves.size).toBe(2);
  });

  it('is a group of one tile at both edges', () => {
    const one = group('cc', work('cc-1'));
    expect(planBlockMove('top', [one], ticks('cc-1')).moves.size).toBe(0);
    expect(planBlockMove('bottom', [one], ticks('cc-1')).moves.size).toBe(0);
  });

  it('a group with nothing ticked adds nothing', () => {
    const plan = planBlockMove('top', [A, B], ticks('bb-3'));
    expect(plan.items.map((i) => i.ref)).toEqual(['bb-3']);
  });
});

describe('a stationary group with a moving group', () => {
  it('sends only the moving group, toasts both as moved and unticks every tile', async () => {
    const plan = planBlockMove('top', [A, B], ticks('aa-1', 'aa-2', 'bb-2', 'bb-3'));
    expect(sent(plan)).toEqual(['bb-3', 'bb-2']);
    const calls: Array<[string, number]> = [];
    const selection = new Selection();
    selection.setVisible([...A.tasks, ...B.tasks].map((t) => t.ref));
    for (const ref of ['aa-1', 'aa-2', 'bb-2', 'bb-3']) selection.toggle(ref);
    selection.toggle('bb-1');
    const runner = new BatchRunner();
    const result = await runner.run(plan.items, blockStep(plan, async (ref, to) => void calls.push([ref, to])), { selection, verb: MOVE_VERB });
    expect(calls).toEqual([
      ['bb-3', 0],
      ['bb-2', 0],
    ]);
    expect(result?.outcomes).toEqual([
      { key: 'aa-2', ref: 'aa-2', status: 'ok' },
      { key: 'aa-1', ref: 'aa-1', status: 'ok' },
      { key: 'bb-3', ref: 'bb-3', status: 'ok' },
      { key: 'bb-2', ref: 'bb-2', status: 'ok' },
    ]);
    expect(result?.summary).toBe('Moved 4');
    expect(selection.keys).toEqual(['bb-1']);
  });
});

describe('the request order', () => {
  it('is last to first for To top and first to last for To bottom, within each group', async () => {
    for (const [action, expected] of [
      ['top', ['aa-5', 'aa-3', 'aa-2', 'bb-3', 'bb-1']],
      ['bottom', ['aa-2', 'aa-3', 'aa-5', 'bb-1', 'bb-3']],
    ] as const) {
      const plan = planBlockMove(action, [A, B], ticks('aa-2', 'aa-3', 'aa-5', 'bb-1', 'bb-3'));
      const order: string[] = [];
      const selection = new Selection();
      await new BatchRunner().run(plan.items, blockStep(plan, async (ref) => void order.push(ref)), { selection, verb: MOVE_VERB });
      expect(order).toEqual(expected);
    }
  });
});

describe('a failure in the middle of the batch', () => {
  it('sends the moves before and after it and leaves the failed tile ticked with its error', async () => {
    const plan = planBlockMove('top', [A], ticks('aa-2', 'aa-3', 'aa-5'));
    const order: string[] = [];
    const selection = new Selection();
    selection.setVisible(A.tasks.map((t) => t.ref));
    for (const ref of ['aa-2', 'aa-3', 'aa-5']) selection.toggle(ref);
    const move = async (ref: string): Promise<string | undefined> => {
      order.push(ref);
      return ref === 'aa-3' ? 'task is not movable' : undefined;
    };
    const result = await new BatchRunner().run(plan.items, blockStep(plan, move), { selection, verb: MOVE_VERB });
    expect(order).toEqual(['aa-5', 'aa-3', 'aa-2']);
    expect(selection.keys).toEqual(['aa-3']);
    expect(selection.reason('aa-3')).toBe('task is not movable');
    expect(result?.summary).toBe('Moved 2, 1 failed: aa-3 task is not movable');
  });

  it('fails the item when the store answers a message, and not when it answers nothing', async () => {
    const plan = planBlockMove('bottom', [A], ticks('aa-1'));
    await expect(blockStep(plan, async () => 'boom')({ key: 'aa-1', ref: 'aa-1' })).rejects.toThrow('boom');
    await expect(blockStep(plan, async () => undefined)({ key: 'aa-1', ref: 'aa-1' })).resolves.toBeUndefined();
  });

  it('sends nothing for an item the plan holds no move for', async () => {
    const plan = planBlockMove('bottom', [A], ticks('aa-1'));
    let calls = 0;
    await blockStep(plan, async () => (calls++, undefined))({ key: 'aa-9', ref: 'aa-9' });
    expect(calls).toBe(0);
  });
});

describe('the words', () => {
  it('labels the bar buttons with the count', () => {
    expect(blockLabel('top', 3)).toBe('To top (3)');
    expect(blockLabel('bottom', 0)).toBe('To bottom (0)');
  });

  it('names the summary and the progress verbs', () => {
    expect(MOVE_VERB).toBe('Moved');
    expect(MOVE_PROGRESS).toBe('Moving');
  });
});

describe('the bulk-disabled flag', () => {
  it('is off when the tiles answer the filters and no read is out', () => {
    expect(backlogBulkDisabled({ loading: false, answersFilter: true })).toBe(false);
  });

  it('is on while a read is pending', () => {
    expect(backlogBulkDisabled({ loading: true, answersFilter: false })).toBe(true);
  });

  it('is on when the read for the filters now set has not been drawn and none is out (failed, or set aside)', () => {
    expect(backlogBulkDisabled({ loading: false, answersFilter: false })).toBe(true);
  });

  it('is on while a read is pending even when the tiles answered the filters before it', () => {
    expect(backlogBulkDisabled({ loading: true, answersFilter: true })).toBe(true);
  });
});

describe('the checkbox names', () => {
  it('name the tile by its title and the group by its initiative', () => {
    expect(tileLabel('Fix the door')).toBe('Select Fix the door');
    expect(groupLabel('home')).toBe('Select all tasks of home');
  });
});

describe('a group select-all state', () => {
  const has = (...ticked: string[]) => (ref: string) => ticked.includes(ref);
  it('is none with no tile ticked, some with part, all with every one; an empty group is none', () => {
    expect(groupState(['a', 'b'], has())).toBe('none');
    expect(groupState(['a', 'b'], has('b'))).toBe('some');
    expect(groupState(['a', 'b'], has('a', 'b', 'z'))).toBe('all');
    expect(groupState([], has('a'))).toBe('none');
  });

  it('is announced as false, mixed or true', () => {
    expect(groupAria('none')).toBe('false');
    expect(groupAria('some')).toBe('mixed');
    expect(groupAria('all')).toBe('true');
  });
});

describe('ticking in groups', () => {
  const a = ['a1', 'a2', 'a3', 'a4'];
  const b = ['b1', 'b2', 'b3'];
  const make = () => {
    const s = new Selection();
    s.setVisible([...a, ...b]);
    return s;
  };

  it('a shift click ticks the range from the anchor inside the same group', () => {
    const s = make();
    pickTile(s, a, 'a1', false);
    pickTile(s, a, 'a3', true);
    expect(s.keys).toEqual(['a1', 'a2', 'a3']);
  });

  it('a shift click in another group than the anchor is a plain click and never ranges across groups', () => {
    const s = make();
    pickTile(s, a, 'a2', false);
    pickTile(s, b, 'b3', true);
    expect(s.keys).toEqual(['a2', 'b3']);
    pickTile(s, b, 'b1', true); // the anchor is now b3, in the group
    expect(s.keys).toEqual(['a2', 'b1', 'b2', 'b3']);
  });

  it('a shift click with no anchor is a plain click', () => {
    const s = make();
    pickTile(s, a, 'a3', true);
    expect(s.keys).toEqual(['a3']);
  });

  it('a plain click toggles one tile', () => {
    const s = make();
    pickTile(s, a, 'a2', false);
    pickTile(s, a, 'a2', false);
    expect(s.count).toBe(0);
  });

  it('the group select-all ticks the whole group and leaves the other groups, then unticks only its own', () => {
    const s = make();
    pickTile(s, b, 'b2', false);
    pickGroup(s, a);
    expect(s.keys).toEqual(['a1', 'a2', 'a3', 'a4', 'b2']);
    pickGroup(s, a);
    expect(s.keys).toEqual(['b2']);
  });

  it('the group select-all from some ticks the rest of the group', () => {
    const s = make();
    pickTile(s, a, 'a2', false);
    pickGroup(s, a);
    expect(s.keys).toEqual(a);
  });

  it('changes nothing while the read shown is stale', () => {
    const s = make();
    pickTile(s, a, 'a2', false);
    s.setStale(true);
    pickGroup(s, a);
    pickTile(s, a, 'a4', true);
    expect(s.keys).toEqual(['a2']);
  });
});

describe('the order drawn when a block move starts', () => {
  const tile = (ref: string, kind = 'work') => ({ ref, kind, initiative: ref.slice(0, ref.indexOf('-')) });
  const tiles = [...['aa-1', 'aa-2', 'aa-3', 'aa-4', 'aa-5', 'aa-6'].map((r) => tile(r)), tile('bb-1'), tile('bb-2', 'watch'), tile('bb-3')];
  const groups = [group('aa', ...tiles.slice(0, 6)), group('bb', ...tiles.slice(6))];
  const order = (action: 'top' | 'bottom', ...refs: string[]) => blockOrder(tiles, planBlockMove(action, groups, ticks(...refs))).map((t) => t.ref);

  it('puts three non-adjacent ticked tiles first, in their order, before any request is sent', () => {
    expect(order('top', 'aa-2', 'aa-4', 'aa-6')).toEqual(['aa-2', 'aa-4', 'aa-6', 'aa-1', 'aa-3', 'aa-5', 'bb-1', 'bb-2', 'bb-3']);
  });

  it('puts them last, in their order, for To bottom', () => {
    expect(order('bottom', 'aa-1', 'aa-3', 'aa-5')).toEqual(['aa-2', 'aa-4', 'aa-6', 'aa-1', 'aa-3', 'aa-5', 'bb-1', 'bb-2', 'bb-3']);
  });

  it('moves the blocks of two groups at once and leaves a ticked watch tile where it is', () => {
    expect(order('top', 'aa-3', 'aa-5', 'bb-2', 'bb-3')).toEqual(['aa-3', 'aa-5', 'aa-1', 'aa-2', 'aa-4', 'aa-6', 'bb-3', 'bb-1', 'bb-2']);
    expect(order('bottom', 'aa-1', 'bb-1', 'bb-2')).toEqual(['aa-2', 'aa-3', 'aa-4', 'aa-5', 'aa-6', 'aa-1', 'bb-2', 'bb-3', 'bb-1']);
  });

  it('changes nothing for a block already in place, and leaves the list it is given as it was', () => {
    const before = tiles.map((t) => t.ref);
    expect(order('top', 'aa-1', 'aa-2')).toEqual(before);
    expect(order('bottom', 'aa-5', 'aa-6')).toEqual(before);
    expect(order('top', 'aa-6')).not.toEqual(before);
    expect(tiles.map((t) => t.ref)).toEqual(before);
  });

  it('is the order the server ends with once each request is applied in turn', async () => {
    const plan = planBlockMove('top', groups, ticks('aa-2', 'aa-4', 'aa-6'));
    const bodies: Array<[string, number, unknown]> = [];
    await new BatchRunner().run(plan.items, blockStep(plan, async (ref, to, body) => void bodies.push([ref, to, body])), { selection: new Selection(), verb: MOVE_VERB });
    expect(bodies).toEqual([
      ['aa-6', 0, { top: true }],
      ['aa-4', 0, { top: true }],
      ['aa-2', 0, { top: true }],
    ]);
  });
});

describe('the message of one block request', () => {
  it('is nothing when the request goes through and the error text when it is refused', async () => {
    expect(await moveMessage(async () => ({ ref: 'aa-1' }))).toBeUndefined();
    expect(await moveMessage(async () => Promise.reject(new Error('task is not movable')))).toBe('task is not movable');
    expect(await moveMessage(async () => Promise.reject('offline'))).toBe('offline');
  });
});

describe('the collapsed groups a batch opens when it has ended', () => {
  const folded = new Set(['aa', 'bb']);
  // A batch over the two groups, run as the view runs it: what fails or is skipped stays ticked with its reason.
  const batch = async (refs: string[], step: Step = async () => undefined, skip: Record<string, string> = {}) => {
    const selection = new Selection();
    selection.setVisible([...A.tasks, ...B.tasks].map((t) => t.ref));
    for (const ref of refs) selection.toggle(ref);
    const items = refs.map((ref) => ({ key: ref, ref, skip: skip[ref] }));
    const { outcomes } = (await new BatchRunner().run(items, step, { selection, verb: MOVE_VERB }))!;
    const open = (groups: BlockGroup[], collapsed = folded) => groupsToOpen(outcomes, groups, collapsed, (ref) => selection.reason(ref));
    return { open, selection };
  };
  const refuse =
    (...refs: string[]): Step =>
    async (item) => {
      if (refs.includes(item.ref)) throw new Error('moved elsewhere');
    };

  it('opens the group of a failed tile, and no other', async () => {
    const { open } = await batch(['aa-1', 'bb-2'], refuse('bb-2'));
    expect(open([A, B])).toEqual(['bb']);
  });

  it('opens the group of a skipped tile', async () => {
    const { open } = await batch(['aa-1', 'bb-2'], undefined, { 'aa-1': WATCH_SKIP });
    expect(open([A, B])).toEqual(['aa']);
  });

  it('opens every group with such a tile, each once, in the order drawn', async () => {
    const { open } = await batch(['aa-1', 'aa-2', 'bb-2'], refuse('aa-1', 'aa-2', 'bb-2'));
    expect(open([A, B])).toEqual(['aa', 'bb']);
  });

  it('opens nothing for a tile that has left the result, though others of its group remain', async () => {
    const { open, selection } = await batch(['aa-2'], refuse('aa-2'));
    const left = group('aa', ...A.tasks.filter((t) => t.ref !== 'aa-2'));
    selection.setVisible([...left.tasks, ...B.tasks].map((t) => t.ref));
    expect(open([left, B])).toEqual([]);
  });

  it('opens nothing when nothing failed or was skipped', async () => {
    const { open } = await batch(['aa-1', 'bb-2']);
    expect(open([A, B])).toEqual([]);
  });

  it('opens nothing once the reason has been cleared, and leaves an expanded group alone', async () => {
    const { open, selection } = await batch(['aa-1'], refuse('aa-1'));
    expect(open([A, B], new Set(['bb']))).toEqual([]);
    selection.clear();
    expect(open([A, B])).toEqual([]);
  });
});
