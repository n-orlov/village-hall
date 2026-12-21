import { describe, expect, it } from 'vitest';
import { errorText, Fetches } from './fetches';

describe('Fetches', () => {
  it('is not busy before any fetch', () => {
    expect(new Fetches().busy).toBe(false);
  });

  it('is busy while one fetch is pending and not after it lands, and shows its outcome', () => {
    const f = new Fetches();
    const t = f.begin();
    expect(f.busy).toBe(true);
    expect(f.end(t)).toBe(true);
    expect(f.busy).toBe(false);
  });

  it('stays busy until every overlapping fetch has landed, in either order', () => {
    const f = new Fetches();
    const first = f.begin();
    const second = f.begin();
    expect(f.end(second)).toBe(true);
    expect(f.busy).toBe(true);
    expect(f.end(first)).toBe(false);
    expect(f.busy).toBe(false);

    const third = f.begin();
    const fourth = f.begin();
    expect(f.end(third)).toBe(true);
    expect(f.busy).toBe(true);
    expect(f.end(fourth)).toBe(true);
    expect(f.busy).toBe(false);
  });

  it('gives each fetch a new ticket', () => {
    const f = new Fetches();
    expect([f.begin(), f.begin(), f.begin()]).toEqual([1, 2, 3]);
  });

  it('drops an outcome older than the newest one shown, and shows every newer one', () => {
    const f = new Fetches();
    const a = f.begin();
    const b = f.begin();
    const c = f.begin();
    expect(f.end(b)).toBe(true);
    expect(f.end(a)).toBe(false);
    expect(f.end(c)).toBe(true);
    expect(f.busy).toBe(false);
  });

  it('an older outcome landing after the newest does not let a middle one through later', () => {
    const f = new Fetches();
    const a = f.begin();
    const b = f.begin();
    const c = f.begin();
    expect(f.end(c)).toBe(true);
    expect(f.end(a)).toBe(false);
    expect(f.end(b)).toBe(false);
    expect(f.busy).toBe(false);
  });
});

describe('errorText', () => {
  it('is an Error message, or the thrown value as text', () => {
    expect(errorText(new Error('boom'))).toBe('boom');
    expect(errorText('plain')).toBe('plain');
    expect(errorText(42)).toBe('42');
  });
});

describe('Fetches quiet (live refresh) fetches', () => {
  it('a quiet fetch takes part in newest-wins but is never busy', () => {
    const f = new Fetches();
    const q = f.begin(true);
    expect(f.busy).toBe(false);
    expect(f.end(q)).toBe(true);
    expect(f.busy).toBe(false);
  });

  it('overlapping quiet fetches do not hold a landed load busy', () => {
    const f = new Fetches();
    const load = f.begin();
    const r1 = f.begin(true);
    expect(f.end(load)).toBe(true);
    expect(f.busy).toBe(false);
    const r2 = f.begin(true);
    expect(f.end(r1)).toBe(true);
    expect(f.busy).toBe(false);
    expect(f.end(r2)).toBe(true);
  });

  it('a load stays busy until it lands even while quiet fetches land around it', () => {
    const f = new Fetches();
    const r = f.begin(true);
    const load = f.begin();
    expect(f.end(r)).toBe(true);
    expect(f.busy).toBe(true);
    expect(f.end(load)).toBe(true);
    expect(f.busy).toBe(false);
  });
});

describe('Fetches.settle (answers and failures kept apart)', () => {
  it('shows a success unless a newer success landed, and a failure only when no newer outcome of either kind landed', () => {
    const f = new Fetches();
    const [a, b, c, d] = [f.begin(), f.begin(true), f.begin(true), f.begin(true)];
    expect(f.settle(c, false)).toEqual({ data: false, clearsError: false, error: true });
    expect(f.settle(b, false)).toEqual({ data: false, clearsError: false, error: false });
    expect(f.settle(a, true)).toEqual({ data: true, clearsError: false, error: false });
    expect(f.settle(d, true)).toEqual({ data: true, clearsError: true, error: false });
    expect(f.busy).toBe(false);
  });

  it('drops a success older than a newer success and a failure older than a newer success', () => {
    const f = new Fetches();
    const [a, b, c] = [f.begin(), f.begin(), f.begin()];
    expect(f.settle(c, true)).toEqual({ data: true, clearsError: true, error: false });
    expect(f.settle(b, false)).toEqual({ data: false, clearsError: false, error: false });
    expect(f.settle(a, true)).toEqual({ data: false, clearsError: false, error: false });
    expect(f.busy).toBe(false);
  });

  it('a fetch that is not current stops being pending and moves no mark', () => {
    const f = new Fetches();
    const [a, b] = [f.begin(), f.begin()];
    expect(f.settle(b, true, false)).toEqual({ data: false, clearsError: false, error: false });
    expect(f.busy).toBe(true);
    expect(f.settle(a, true)).toEqual({ data: true, clearsError: true, error: false });
    expect(f.busy).toBe(false);
  });
});

describe('Fetches.awaiting (a loading fetch that can still be shown is out)', () => {
  it('is false before any fetch and true while a loading fetch is out, false once it settles, worked or failed', () => {
    const f = new Fetches();
    expect(f.awaiting).toBe(false);
    const a = f.begin();
    expect(f.awaiting).toBe(true);
    f.settle(a, false);
    expect(f.awaiting).toBe(false);
    const b = f.begin();
    f.settle(b, true);
    expect(f.awaiting).toBe(false);
  });

  it('a quiet fetch alone never makes it true', () => {
    const f = new Fetches();
    f.begin(true);
    expect(f.awaiting).toBe(false);
  });

  it('turns false when a newer fetch, quiet or not, answers while an older loading fetch is still out', () => {
    for (const quiet of [true, false]) {
      const f = new Fetches();
      const old = f.begin();
      const newer = f.begin(quiet);
      expect(f.settle(newer, true).data).toBe(true);
      expect(f.awaiting).toBe(false);
      expect(f.busy).toBe(true);
      expect(f.settle(old, true)).toEqual({ data: false, clearsError: false, error: false });
      expect(f.awaiting).toBe(false);
    }
  });

  it('stays true when the newer fetch failed, or answered under a replaced filter, until the older loading fetch lands', () => {
    const f = new Fetches();
    const old = f.begin();
    const failed = f.begin(true);
    f.settle(failed, false);
    expect(f.awaiting).toBe(true);
    const stale = f.begin(true);
    f.settle(stale, true, false);
    expect(f.awaiting).toBe(true);
    f.settle(old, true);
    expect(f.awaiting).toBe(false);
  });

  it('stays true for a loading fetch newer than the answer shown', () => {
    const f = new Fetches();
    const quiet = f.begin(true);
    const load = f.begin();
    f.settle(quiet, true);
    expect(f.awaiting).toBe(true);
    f.settle(load, true);
    expect(f.awaiting).toBe(false);
  });
});
