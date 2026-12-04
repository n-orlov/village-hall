import { describe, expect, it } from 'vitest';
import { keyAction, keyTarget, moveControls, moveRequest, moveTarget, MOVE_ACTIONS, planMove, refocusAfterAnswer, reordered, replayMoves, applyMove, slotIndex } from './backlogOrder';

const REFS = ['aa-1', 'aa-2', 'aa-3', 'aa-4'];

function item(ref: string): { ref: string; initiative: string } {
  return { ref, initiative: ref.slice(0, ref.lastIndexOf('-')) };
}

describe('the move request of an index change', () => {
  it('is top for the last task dropped first (last to first), and the order shows it', () => {
    expect(moveRequest(REFS, 3, 0)).toEqual({ ref: 'aa-4', body: { top: true } });
    expect(reordered(REFS, 3, 0)).toEqual(['aa-4', 'aa-1', 'aa-2', 'aa-3']);
  });

  it('is bottom for the first task dropped last (first to last), and the order shows it', () => {
    expect(moveRequest(REFS, 0, 3)).toEqual({ ref: 'aa-1', body: { bottom: true } });
    expect(reordered(REFS, 0, 3)).toEqual(['aa-2', 'aa-3', 'aa-4', 'aa-1']);
  });

  it('is before the task that follows the drop position for a move down in the middle', () => {
    expect(moveRequest(REFS, 0, 2)).toEqual({ ref: 'aa-1', body: { before: 'aa-4' } });
    expect(reordered(REFS, 0, 2)).toEqual(['aa-2', 'aa-3', 'aa-1', 'aa-4']);
  });

  it('is before the task now at that index for a move up in the middle', () => {
    expect(moveRequest(REFS, 3, 1)).toEqual({ ref: 'aa-4', body: { before: 'aa-2' } });
    expect(reordered(REFS, 3, 1)).toEqual(['aa-1', 'aa-4', 'aa-2', 'aa-3']);
  });

  it('is before the following task for an adjacent swap down, and before the swapped one for a swap up', () => {
    expect(moveRequest(REFS, 1, 2)).toEqual({ ref: 'aa-2', body: { before: 'aa-4' } });
    expect(reordered(REFS, 1, 2)).toEqual(['aa-1', 'aa-3', 'aa-2', 'aa-4']);
    expect(moveRequest(REFS, 2, 1)).toEqual({ ref: 'aa-3', body: { before: 'aa-2' } });
    expect(reordered(REFS, 2, 1)).toEqual(['aa-1', 'aa-3', 'aa-2', 'aa-4']);
  });

  it('is top or bottom for an adjacent swap at an end of a group of two', () => {
    expect(moveRequest(['aa-1', 'aa-2'], 0, 1)).toEqual({ ref: 'aa-1', body: { bottom: true } });
    expect(moveRequest(['aa-1', 'aa-2'], 1, 0)).toEqual({ ref: 'aa-2', body: { top: true } });
  });

  it('is none for a drop in place: the same index sends nothing and changes nothing', () => {
    for (let i = 0; i < REFS.length; i++) expect(moveRequest(REFS, i, i)).toBeUndefined();
    expect(reordered(REFS, 2, 2)).toEqual(REFS);
  });

  it('is none for a drop on itself: the gap just above and the gap just below the task both leave it', () => {
    expect(slotIndex(2, 2)).toBe(2);
    expect(slotIndex(2, 3)).toBe(2);
    expect(moveRequest(REFS, 2, slotIndex(2, 2))).toBeUndefined();
    expect(moveRequest(REFS, 2, slotIndex(2, 3))).toBeUndefined();
    expect(moveRequest(REFS, 0, slotIndex(0, 0))).toBeUndefined();
    expect(moveRequest(REFS, 3, slotIndex(3, 4))).toBeUndefined();
  });

  it('turns the gap a drag ends in into the index it ends at: a gap below the task is one less, one above is the same', () => {
    expect(slotIndex(0, 4)).toBe(3);
    expect(slotIndex(3, 0)).toBe(0);
    expect(slotIndex(1, 3)).toBe(2);
    expect(slotIndex(2, 1)).toBe(1);
    expect(moveRequest(REFS, 0, slotIndex(0, 4))).toEqual({ ref: 'aa-1', body: { bottom: true } });
    expect(moveRequest(REFS, 3, slotIndex(3, 0))).toEqual({ ref: 'aa-4', body: { top: true } });
  });

  it('is none for a group of one, and for an index outside the group', () => {
    expect(moveRequest(['aa-1'], 0, 0)).toBeUndefined();
    expect(moveRequest([], 0, 0)).toBeUndefined();
    expect(moveRequest(REFS, 4, 0)).toBeUndefined();
    expect(moveRequest(REFS, -1, 2)).toBeUndefined();
    expect(moveRequest(REFS, 0, 4)).toBeUndefined();
    expect(moveRequest(REFS, 0, -1)).toBeUndefined();
    expect(moveRequest(REFS, 0.5, 2)).toBeUndefined();
    expect(moveRequest(REFS, 0, 1.5)).toBeUndefined();
  });

  it('carries exactly one field in the body', () => {
    for (const [from, to] of [[0, 3], [3, 0], [0, 2], [2, 1]] as const) {
      expect(Object.keys(moveRequest(REFS, from, to)!.body)).toHaveLength(1);
    }
  });
});

describe('the optimistic reorder', () => {
  const items = [item('aa-1'), item('bb-1'), item('aa-2'), item('bb-2'), item('aa-3')];

  it('shows the new order at once with the request to send, the other groups keeping their slots', () => {
    const move = planMove(items, 'aa-3', 0)!;
    expect(move.request).toEqual({ ref: 'aa-3', body: { top: true } });
    expect(move.next.map((t) => t.ref)).toEqual(['aa-3', 'bb-1', 'aa-1', 'bb-2', 'aa-2']);
  });

  it('does not change the list it was given', () => {
    const before = items.map((t) => t.ref);
    planMove(items, 'aa-1', 2);
    expect(items.map((t) => t.ref)).toEqual(before);
  });

  it('is first to last inside the group of the task, as bottom', () => {
    const move = planMove(items, 'bb-1', 1)!;
    expect(move.request).toEqual({ ref: 'bb-1', body: { bottom: true } });
    expect(move.next.map((t) => t.ref)).toEqual(['aa-1', 'bb-2', 'aa-2', 'bb-1', 'aa-3']);
  });

  it('is before the following task of the same group, never of another', () => {
    const move = planMove(items, 'aa-1', 1)!;
    expect(move.request).toEqual({ ref: 'aa-1', body: { before: 'aa-3' } });
    expect(move.next.map((t) => t.ref)).toEqual(['aa-2', 'bb-1', 'aa-1', 'bb-2', 'aa-3']);
  });

  it('is none for a drop in place, a group of one, and a task the list does not hold', () => {
    expect(planMove(items, 'aa-2', 1)).toBeUndefined();
    expect(planMove([item('aa-1'), item('bb-1')], 'aa-1', 0)).toBeUndefined();
    expect(planMove(items, 'cc-9', 0)).toBeUndefined();
  });

  it('applies its own request to the list it was planned on, giving the list it shows', () => {
    for (const [ref, to] of [['aa-3', 0], ['aa-1', 2], ['aa-1', 1], ['bb-1', 1], ['aa-3', 1]] as const) {
      const move = planMove(items, ref, to)!;
      expect(applyMove(items, move.request)).toEqual(move.next);
    }
  });

  it('keeps the same tasks, none lost and none doubled', () => {
    const move = planMove(items, 'aa-1', 2)!;
    expect(move.next.map((t) => t.ref).sort()).toEqual(items.map((t) => t.ref).sort());
  });

  it('leaves a list unchanged for an index outside the group', () => {
    expect(reordered(REFS, 9, 0)).toEqual(REFS);
    expect(reordered(REFS, 0, 9)).toEqual(REFS);
    expect(reordered(REFS, -1, 0)).toEqual(REFS);
  });
});

describe('the controls of a tile', () => {
  it('are all disabled in a group of one: no target, so no request', () => {
    const controls = moveControls(0, 1);
    for (const action of MOVE_ACTIONS) expect(controls[action]).toEqual({ disabled: true, target: undefined });
  });

  it('disable To top and Move up on the first tile, and enable To bottom and Move down', () => {
    const controls = moveControls(0, 4);
    expect(controls.top).toEqual({ disabled: true, target: undefined });
    expect(controls.up).toEqual({ disabled: true, target: undefined });
    expect(controls.down).toEqual({ disabled: false, target: 1 });
    expect(controls.bottom).toEqual({ disabled: false, target: 3 });
  });

  it('disable To bottom and Move down on the last tile, and enable To top and Move up', () => {
    const controls = moveControls(3, 4);
    expect(controls.bottom).toEqual({ disabled: true, target: undefined });
    expect(controls.down).toEqual({ disabled: true, target: undefined });
    expect(controls.top).toEqual({ disabled: false, target: 0 });
    expect(controls.up).toEqual({ disabled: false, target: 2 });
  });

  it('enable all four in the middle, up and down by one', () => {
    const controls = moveControls(1, 4);
    expect([controls.top.target, controls.up.target, controls.down.target, controls.bottom.target]).toEqual([0, 0, 2, 3]);
    expect(MOVE_ACTIONS.every((a) => !controls[a].disabled)).toBe(true);
  });

  it('enable the second tile of a group of two: To top and Move up are the same move, the first tile has none', () => {
    expect(moveControls(1, 2).top.target).toBe(0);
    expect(moveControls(1, 2).up.target).toBe(0);
    expect(moveControls(1, 2).down.disabled).toBe(true);
    expect(moveControls(0, 2).bottom.target).toBe(1);
  });

  it('have no target for a position outside the group', () => {
    expect(moveTarget('down', 4, 4)).toBeUndefined();
    expect(moveTarget('up', -1, 4)).toBeUndefined();
    expect(moveTarget('top', 1.5, 4)).toBeUndefined();
  });

  it('send, from a target, the request of the control: To top is top, To bottom is bottom, Move down is before the one after', () => {
    expect(moveRequest(REFS, 2, moveTarget('top', 2, 4)!)).toEqual({ ref: 'aa-3', body: { top: true } });
    expect(moveRequest(REFS, 1, moveTarget('bottom', 1, 4)!)).toEqual({ ref: 'aa-2', body: { bottom: true } });
    expect(moveRequest(REFS, 0, moveTarget('down', 0, 4)!)).toEqual({ ref: 'aa-1', body: { before: 'aa-3' } });
    expect(moveRequest(REFS, 3, moveTarget('up', 3, 4)!)).toEqual({ ref: 'aa-4', body: { before: 'aa-3' } });
  });
});

describe('the keys of the handle', () => {
  it('map ArrowUp, ArrowDown, Home and End to up, down, top and bottom, and nothing else', () => {
    expect(keyAction('ArrowUp')).toBe('up');
    expect(keyAction('ArrowDown')).toBe('down');
    expect(keyAction('Home')).toBe('top');
    expect(keyAction('End')).toBe('bottom');
    for (const key of ['Enter', ' ', 'ArrowLeft', 'a', 'toString', 'constructor', '']) expect(keyAction(key)).toBeUndefined();
  });

  it('target one place up or down, the first place for Home and the last for End', () => {
    expect(keyTarget('ArrowUp', 2, 4)).toBe(1);
    expect(keyTarget('ArrowDown', 2, 4)).toBe(3);
    expect(keyTarget('Home', 2, 4)).toBe(0);
    expect(keyTarget('End', 2, 4)).toBe(3);
  });

  it('target nothing where the control is disabled: ArrowUp and Home on the first, ArrowDown and End on the last, any key in a group of one', () => {
    expect(keyTarget('ArrowUp', 0, 4)).toBeUndefined();
    expect(keyTarget('Home', 0, 4)).toBeUndefined();
    expect(keyTarget('ArrowDown', 3, 4)).toBeUndefined();
    expect(keyTarget('End', 3, 4)).toBeUndefined();
    for (const key of ['ArrowUp', 'ArrowDown', 'Home', 'End']) expect(keyTarget(key, 0, 1)).toBeUndefined();
    expect(keyTarget('Tab', 1, 4)).toBeUndefined();
  });
});

describe('the focus once a key move has answered', () => {
  const body = { name: 'body' };
  const handle = { name: 'the moved handle' };
  const other = { name: "another tile's handle" };

  it('goes back to the handle when the redraw left it nowhere', () => {
    expect(refocusAfterAnswer(body, body, handle)).toBe(true);
    expect(refocusAfterAnswer(null, body, handle)).toBe(true);
  });

  it('stays on the handle when it is still there', () => {
    expect(refocusAfterAnswer(handle, body, handle)).toBe(true);
  });

  it('is not taken from where the user put it while the request was out', () => {
    expect(refocusAfterAnswer(other, body, handle)).toBe(false);
  });

  it('goes nowhere when the handle is gone', () => {
    expect(refocusAfterAnswer(body, body, null)).toBe(false);
    expect(refocusAfterAnswer(null, body, null)).toBe(false);
  });
});

describe('a move request applied as the server reads it', () => {
  const list = [item('aa-1'), item('bb-1'), item('aa-2'), item('bb-2'), item('aa-3'), item('aa-4')];
  const refs = (tasks: readonly { ref: string }[]) => tasks.map((t) => t.ref);

  it('puts the task first for top and last for bottom, in the slots its group holds', () => {
    expect(refs(applyMove(list, { ref: 'aa-3', body: { top: true } }))).toEqual(['aa-3', 'bb-1', 'aa-1', 'bb-2', 'aa-2', 'aa-4']);
    expect(refs(applyMove(list, { ref: 'aa-2', body: { bottom: true } }))).toEqual(['aa-1', 'bb-1', 'aa-3', 'bb-2', 'aa-4', 'aa-2']);
    expect(refs(applyMove(list, { ref: 'bb-1', body: { bottom: true } }))).toEqual(['aa-1', 'bb-2', 'aa-2', 'bb-1', 'aa-3', 'aa-4']);
  });

  it('puts the task just before its anchor, moving up or down', () => {
    expect(refs(applyMove(list, { ref: 'aa-4', body: { before: 'aa-2' } }))).toEqual(['aa-1', 'bb-1', 'aa-4', 'bb-2', 'aa-2', 'aa-3']);
    expect(refs(applyMove(list, { ref: 'aa-1', body: { before: 'aa-4' } }))).toEqual(['aa-2', 'bb-1', 'aa-3', 'bb-2', 'aa-1', 'aa-4']);
  });

  it('changes nothing for a task the list does not hold, an anchor it does not hold, or an anchor of another group', () => {
    for (const request of [
      { ref: 'cc-1', body: { top: true } },
      { ref: 'aa-1', body: { before: 'aa-9' } },
      { ref: 'aa-1', body: { before: 'bb-2' } },
      { ref: 'aa-1', body: { before: 'aa-1' } },
    ] as const) {
      expect(refs(applyMove(list, request))).toEqual(refs(list));
    }
  });

  it('returns a copy and leaves the list it was given as it was', () => {
    const before = refs(list);
    const out = applyMove(list, { ref: 'aa-1', body: { bottom: true } });
    out.reverse();
    expect(refs(list)).toEqual(before);
    expect(applyMove(list, { ref: 'zz-1', body: { top: true } })).not.toBe(list);
  });
});

describe('the moves still out drawn again on the order the server holds', () => {
  const settled = [item('aa-1'), item('aa-2'), item('aa-3'), item('bb-1'), item('bb-2')];
  const refs = (tasks: readonly { ref: string }[]) => tasks.map((t) => t.ref);

  it('is the settled order itself, as a copy, with no move out', () => {
    const shown = replayMoves(settled, []);
    expect(shown).toEqual(settled);
    expect(shown).not.toBe(settled);
  });

  it('applies the moves in the order they were sent, each on the list the one before it left', () => {
    const first = planMove(settled, 'aa-1', 2)!;
    const second = planMove(first.next, 'aa-2', 2)!;
    expect(refs(replayMoves(settled, [first.request, second.request]))).toEqual(refs(second.next));
  });

  it('drops a refused first move without the second keeping it: the moved tiles regain their order relative to each other', () => {
    const first = planMove(settled, 'aa-1', 2)!;
    const second = planMove(first.next, 'aa-3', 0)!;
    expect(refs(second.next)).toEqual(['aa-3', 'aa-2', 'aa-1', 'bb-1', 'bb-2']);
    // The first was refused: only the second is out. aa-1 and aa-2 are back in their prior order; aa-3 is still first.
    expect(refs(replayMoves(settled, [second.request]))).toEqual(['aa-3', 'aa-1', 'aa-2', 'bb-1', 'bb-2']);
  });

  it('keeps another group\'s move out while one group\'s move is dropped', () => {
    const mine = planMove(settled, 'aa-3', 0)!;
    const theirs = planMove(mine.next, 'bb-2', 0)!;
    expect(refs(replayMoves(settled, [theirs.request]))).toEqual(['aa-1', 'aa-2', 'aa-3', 'bb-2', 'bb-1']);
  });
});
