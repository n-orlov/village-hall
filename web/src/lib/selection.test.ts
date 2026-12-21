import { describe, expect, it, vi } from 'vitest';
import { Selection } from './selection';

function make(keys: string[] = ['a', 'b', 'c', 'd', 'e']): Selection {
  const s = new Selection();
  s.setVisible(keys);
  return s;
}

describe('toggle', () => {
  it('ticks an unticked key and unticks a ticked one', () => {
    const s = make();
    s.toggle('b');
    expect(s.has('b')).toBe(true);
    expect(s.count).toBe(1);
    s.toggle('b');
    expect(s.has('b')).toBe(false);
    expect(s.count).toBe(0);
  });

  it('ignores a key that is not visible', () => {
    const s = make();
    s.toggle('zz');
    expect(s.count).toBe(0);
  });

  it('lists the ticked keys in visible order, not tick order', () => {
    const s = make();
    s.toggle('d');
    s.toggle('b');
    expect(s.keys).toEqual(['b', 'd']);
  });
});

describe('shift range', () => {
  it('ticks every key from the anchor forward to the key, both ends included', () => {
    const s = make();
    s.toggle('b');
    s.toggle('d', { shift: true });
    expect(s.keys).toEqual(['b', 'c', 'd']);
  });

  it('ticks every key from the anchor backward to the key, both ends included', () => {
    const s = make();
    s.toggle('d');
    s.toggle('b', { shift: true });
    expect(s.keys).toEqual(['b', 'c', 'd']);
  });

  it('unticks a range when the key it ends on is ticked', () => {
    const s = make();
    s.selectAll();
    s.toggle('b'); // unticked, the anchor
    s.toggle('e', { shift: true }); // e is ticked, so the range takes e's new state: unticked
    expect(s.keys).toEqual(['a']);
  });

  it('gives the range the state the key takes, not the anchor state', () => {
    const s = make();
    s.toggle('a');
    s.toggle('c');
    s.toggle('a'); // anchor a, now unticked
    s.toggle('c', { shift: true }); // c was ticked: the range unticks
    expect(s.keys).toEqual([]);
  });

  it('is a plain toggle with no anchor', () => {
    const s = make();
    s.toggle('d', { shift: true });
    expect(s.keys).toEqual(['d']);
  });

  it('keeps the anchor at the last key toggled without shift', () => {
    const s = make();
    s.toggle('b');
    s.toggle('c', { shift: true });
    s.toggle('e', { shift: true });
    expect(s.keys).toEqual(['b', 'c', 'd', 'e']);
  });

  it('makes the key the anchor of the next range after a plain click', () => {
    const s = make();
    s.toggle('a');
    s.toggle('c');
    s.toggle('e', { shift: true });
    expect(s.keys).toEqual(['a', 'c', 'd', 'e']);
  });

  it('is a plain toggle when the shifted key is not visible', () => {
    const s = make();
    s.toggle('a');
    s.toggle('zz', { shift: true });
    expect(s.keys).toEqual(['a']);
  });

  it('drops the reasons of the keys a range unticks', () => {
    const s = make();
    s.toggle('a');
    s.fail('b', 'nope');
    s.fail('c', 'nope too');
    s.toggle('c', { shift: true }); // c was ticked: range a..c takes unticked
    expect(s.reason('b')).toBeUndefined();
  });
});

describe('header click', () => {
  it('ticks all from none', () => {
    const s = make();
    s.headerClick();
    expect(s.keys).toEqual(['a', 'b', 'c', 'd', 'e']);
  });

  it('ticks all from some', () => {
    const s = make();
    s.toggle('b');
    s.headerClick();
    expect(s.keys).toEqual(['a', 'b', 'c', 'd', 'e']);
  });

  it('clears from all', () => {
    const s = make();
    s.selectAll();
    s.headerClick();
    expect(s.keys).toEqual([]);
    expect(s.state).toBe('none');
  });
});

describe('the three header states', () => {
  it('is none with nothing ticked, with the unchecked ARIA value', () => {
    const s = make();
    expect(s.state).toBe('none');
    expect(s.checked).toBe(false);
    expect(s.indeterminate).toBe(false);
    expect(s.ariaChecked).toBe('false');
  });

  it('is some with part of the keys ticked, mixed', () => {
    const s = make();
    s.toggle('a');
    expect(s.state).toBe('some');
    expect(s.checked).toBe(false);
    expect(s.indeterminate).toBe(true);
    expect(s.ariaChecked).toBe('mixed');
  });

  it('is all with every visible key ticked, checked', () => {
    const s = make();
    s.selectAll();
    expect(s.state).toBe('all');
    expect(s.checked).toBe(true);
    expect(s.indeterminate).toBe(false);
    expect(s.ariaChecked).toBe('true');
  });

  it('is none for an empty list', () => {
    const s = make([]);
    expect(s.state).toBe('none');
    s.headerClick();
    expect(s.state).toBe('none');
  });
});

describe('select all and clear', () => {
  it('ticks only the visible keys', () => {
    const s = make(['a', 'b']);
    s.selectAll();
    expect(s.count).toBe(2);
  });

  it('clear unticks everything, drops the reasons and the anchor', () => {
    const s = make();
    s.toggle('b');
    s.fail('c', 'why');
    s.clear();
    expect(s.count).toBe(0);
    expect(s.reason('c')).toBeUndefined();
    s.toggle('d', { shift: true }); // no anchor any more: plain toggle
    expect(s.keys).toEqual(['d']);
  });
});

describe('the anchor key', () => {
  it('is undefined with nothing toggled, the last key toggled on its own after, and unchanged by a range', () => {
    const s = make();
    expect(s.anchorKey).toBeUndefined();
    s.toggle('b');
    expect(s.anchorKey).toBe('b');
    s.toggle('d', { shift: true });
    expect(s.anchorKey).toBe('b');
    s.toggle('c');
    expect(s.anchorKey).toBe('c');
  });

  it('goes with its key when the key leaves, and with a clear', () => {
    const s = make();
    s.toggle('b');
    s.setVisible(['a', 'c']);
    expect(s.anchorKey).toBeUndefined();
    s.toggle('a');
    s.clear();
    expect(s.anchorKey).toBeUndefined();
  });
});

describe('pruning on refresh', () => {
  it('drops a ticked key that left and keeps the rest', () => {
    const s = make();
    s.toggle('b');
    s.toggle('c');
    s.setVisible(['a', 'c', 'd']);
    expect(s.keys).toEqual(['c']);
    expect(s.count).toBe(1);
  });

  it('drops the anchor with its key, so a shift click is a plain toggle', () => {
    const s = make();
    s.toggle('b');
    s.setVisible(['a', 'c', 'd', 'e']);
    s.toggle('d', { shift: true });
    expect(s.keys).toEqual(['d']);
  });

  it('keeps the anchor while its key stays', () => {
    const s = make();
    s.toggle('b');
    s.setVisible(['a', 'b', 'c', 'd', 'e', 'f']);
    s.toggle('d', { shift: true });
    expect(s.keys).toEqual(['b', 'c', 'd']);
  });

  it('lets a new key arrive unticked', () => {
    const s = make();
    s.selectAll();
    s.setVisible(['a', 'b', 'c', 'd', 'e', 'f']);
    expect(s.has('f')).toBe(false);
    expect(s.state).toBe('some');
  });

  it('follows the new visible order', () => {
    const s = make();
    s.toggle('a');
    s.toggle('e');
    s.setVisible(['e', 'a']);
    expect(s.keys).toEqual(['e', 'a']);
    expect(s.shown).toEqual(['e', 'a']);
  });

  it('drops the reason of a key that left', () => {
    const s = make();
    s.fail('b', 'gone soon');
    s.setVisible(['a']);
    s.setVisible(['a', 'b']);
    expect(s.reason('b')).toBeUndefined();
    expect(s.has('b')).toBe(false);
  });
});

describe('reason text', () => {
  it('ticks a failed key with its reason', () => {
    const s = make();
    s.fail('c', 'already closed');
    expect(s.has('c')).toBe(true);
    expect(s.reason('c')).toBe('already closed');
  });

  it('does not tick a failed key that is no longer visible', () => {
    const s = make();
    s.fail('zz', 'late');
    expect(s.count).toBe(0);
    expect(s.reason('zz')).toBeUndefined();
  });

  it('is cleared when the key is unticked', () => {
    const s = make();
    s.fail('c', 'r');
    s.toggle('c');
    expect(s.has('c')).toBe(false);
    expect(s.reason('c')).toBeUndefined();
  });

  it('is cleared on a later success', () => {
    const s = make();
    s.fail('c', 'r');
    s.succeed('c');
    expect(s.has('c')).toBe(false);
    expect(s.reason('c')).toBeUndefined();
  });

  it('is replaced by a later failure', () => {
    const s = make();
    s.fail('c', 'first');
    s.fail('c', 'second');
    expect(s.reason('c')).toBe('second');
    expect(s.count).toBe(1);
  });
});

describe('the stale-read hold', () => {
  it('turns the actions flag off while a read is pending and back on when it lands', () => {
    const s = make();
    expect(s.actionsEnabled).toBe(true);
    s.setStale(true);
    expect(s.actionsEnabled).toBe(false);
    expect(s.isStale).toBe(true);
    s.setStale(false);
    expect(s.actionsEnabled).toBe(true);
  });

  it('refuses select all and clear while a read is pending and keeps the ticks', () => {
    const s = make();
    s.toggle('b');
    s.setStale(true);
    s.selectAll();
    expect(s.keys).toEqual(['b']);
    s.clear();
    expect(s.keys).toEqual(['b']);
  });

  it('refuses the header click from none, some and all', () => {
    const s = make();
    s.setStale(true);
    s.headerClick();
    expect(s.count).toBe(0);
    s.setStale(false);
    s.toggle('a');
    s.setStale(true);
    s.headerClick();
    expect(s.keys).toEqual(['a']);
    s.setStale(false);
    s.selectAll();
    s.setStale(true);
    s.headerClick();
    expect(s.count).toBe(5);
  });

  it('keeps the ticks and the actions off after the read failed, with the previous rows drawn', () => {
    const s = make();
    s.toggle('a');
    s.toggle('c');
    s.setStale(true); // the read failed: the hold stays on
    s.selectAll();
    s.clear();
    expect(s.actionsEnabled).toBe(false);
    expect(s.keys).toEqual(['a', 'c']);
  });

  it('does not prune while the hold is on and prunes when the read lands', () => {
    const s = make();
    s.toggle('a');
    s.toggle('c');
    s.setStale(true);
    s.setVisible(['a', 'b']); // the read's rows arrive
    expect(s.keys).toEqual(['a', 'c']);
    expect(s.shown).toEqual(['a', 'b', 'c', 'd', 'e']);
    s.setStale(false);
    expect(s.keys).toEqual(['a']);
    expect(s.shown).toEqual(['a', 'b']);
  });

  it('prunes at once when the rows arrive after the hold was lifted', () => {
    const s = make();
    s.toggle('c');
    s.setStale(true);
    s.setStale(false);
    expect(s.keys).toEqual(['c']);
    s.setVisible(['a']);
    expect(s.count).toBe(0);
  });

  it('refuses a row toggle while a read is pending and keeps the ticks', () => {
    const s = make();
    s.toggle('b');
    s.setStale(true);
    s.toggle('c');
    expect(s.keys).toEqual(['b']);
    s.toggle('b');
    expect(s.keys).toEqual(['b']);
    s.setStale(false);
    s.toggle('c');
    expect(s.keys).toEqual(['b', 'c']);
  });

  it('refuses a shift range while a read is pending and keeps the anchor for after it lands', () => {
    const s = make();
    s.toggle('b');
    s.setStale(true);
    s.toggle('d', { shift: true });
    expect(s.keys).toEqual(['b']);
    s.setStale(false);
    s.toggle('d', { shift: true });
    expect(s.keys).toEqual(['b', 'c', 'd']);
  });

  it('refuses row toggles after the read failed, with the previous rows drawn', () => {
    const s = make();
    s.toggle('a');
    s.setStale(true); // the read failed: the hold stays on
    s.toggle('a');
    s.toggle('e');
    s.toggle('c', { shift: true });
    expect(s.actionsEnabled).toBe(false);
    expect(s.keys).toEqual(['a']);
  });

  it('parks batch outcomes while a read is pending and applies them against the rows the read brought', () => {
    const s = make();
    s.toggle('a');
    s.toggle('b');
    s.toggle('c');
    s.setStale(true);
    s.succeed('a');
    s.fail('b', 'refused');
    s.fail('c', 'gone');
    s.setVisible(['a', 'b', 'd']); // c left with the read
    expect(s.keys).toEqual(['a', 'b', 'c']);
    expect(s.reason('b')).toBeUndefined();
    s.setStale(false);
    expect(s.keys).toEqual(['b']);
    expect(s.reason('b')).toBe('refused');
    expect(s.reason('c')).toBeUndefined();
  });

  it('applies parked outcomes in order when the hold lifts with no new rows', () => {
    const s = make();
    s.toggle('a');
    s.setStale(true);
    s.fail('a', 'first');
    s.succeed('a');
    s.fail('d', 'second');
    expect(s.keys).toEqual(['a']);
    s.setStale(false);
    expect(s.keys).toEqual(['d']);
    expect(s.reason('a')).toBeUndefined();
    expect(s.reason('d')).toBe('second');
  });

  it('never ticks a key that was absent when its failure landed, even if the read brings it back', () => {
    const s = make(['a', 'b']);
    s.toggle('a');
    s.setStale(true);
    s.fail('z', 'refused'); // z is not drawn now
    s.setVisible(['a', 'b', 'z']); // the read brings z back
    s.setStale(false);
    expect(s.keys).toEqual(['a']);
    expect(s.has('z')).toBe(false);
    expect(s.reason('z')).toBeUndefined();
  });

  it('never ticks an absent key outside the hold either, when a later read brings it back', () => {
    const s = make(['a', 'b']);
    s.fail('z', 'refused');
    s.setVisible(['a', 'b', 'z']);
    expect(s.keys).toEqual([]);
    expect(s.reason('z')).toBeUndefined();
  });

  it('ticks a parked failure only when the key is still visible after the hold lifts', () => {
    const s = make(['a', 'b', 'c']);
    s.setStale(true);
    s.fail('a', 'gone'); // visible when it landed, left with the read
    s.fail('b', 'refused'); // visible when it landed, stays
    s.setVisible(['b', 'c']);
    s.setStale(false);
    expect(s.keys).toEqual(['b']);
    expect(s.reason('a')).toBeUndefined();
    expect(s.reason('b')).toBe('refused');
  });

  it('drops an absent failure but keeps the later ones in order, with the key back in the read', () => {
    const s = make(['a', 'b']);
    s.setStale(true);
    s.fail('z', 'first');
    s.fail('a', 'second');
    s.fail('z', 'third'); // z is still absent when this one lands
    s.setVisible(['z', 'a', 'b']);
    s.setStale(false);
    expect(s.keys).toEqual(['a']);
    expect(s.has('z')).toBe(false);
  });

  it('lifts the hold without rows leaving the selection as it was', () => {
    const s = make();
    s.toggle('b');
    s.setStale(true);
    s.setStale(false);
    expect(s.keys).toEqual(['b']);
  });
});

describe('subscribe', () => {
  it('calls at once and after each change, until unsubscribed', () => {
    const s = make();
    const run = vi.fn();
    const stop = s.subscribe(run);
    expect(run).toHaveBeenCalledTimes(1);
    s.toggle('a');
    expect(run).toHaveBeenCalledTimes(2);
    s.setStale(true);
    expect(run).toHaveBeenCalledTimes(3);
    stop();
    s.toggle('b');
    expect(run).toHaveBeenCalledTimes(3);
  });

  it('does not call for a refused select all, clear, toggle or parked outcome', () => {
    const s = make();
    s.setStale(true);
    const run = vi.fn();
    s.subscribe(run);
    s.selectAll();
    s.clear();
    s.toggle('a');
    s.fail('b', 'x');
    s.succeed('b');
    expect(run).toHaveBeenCalledTimes(1);
  });
});
