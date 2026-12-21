import { describe, expect, it } from 'vitest';
import { clear, quiet, say } from './toastSignal';

describe('toast signal', () => {
  it('starts quiet', () => {
    expect(quiet).toEqual({ message: '', seq: 0 });
  });

  it('counts every saying, also of the same text', () => {
    const first = say(quiet, 'Closed 1');
    const second = say(first, 'Closed 1');
    expect(first).toEqual({ message: 'Closed 1', seq: 1 });
    expect(second).toEqual({ message: 'Closed 1', seq: 2 });
    expect(say(second, 'Acknowledged 2')).toEqual({ message: 'Acknowledged 2', seq: 3 });
  });

  it('clearing empties the text and keeps the count, so the next saying still differs', () => {
    const cleared = clear(say(say(quiet, 'a'), 'a'));
    expect(cleared).toEqual({ message: '', seq: 2 });
    expect(say(cleared, 'a').seq).toBe(3);
  });

  it('never mutates what it was given', () => {
    const before = say(quiet, 'x');
    say(before, 'y');
    clear(before);
    expect(before).toEqual({ message: 'x', seq: 1 });
  });
});
