import { describe, expect, it, vi } from 'vitest';
import {
  NEEDS_LIMIT,
  NO_NEEDS,
  NeedsStore,
  moreText,
  needsHeading,
  needsQuery,
  readNeeds,
  withoutNeeds,
  type NeedsAttention,
  type NeedsState,
  type TaskList,
} from './needsAttention';
import type { TaskListItem } from './initiatives';

const item = (ref: string, reason: 'stranded' | 'asking' | 'done', at = '2026-01-01T00:00:00Z'): TaskListItem =>
  ({ id: 'id-' + ref, ref, updated_at: at, attention: [{ reason }] }) as unknown as TaskListItem;

describe('needsQuery', () => {
  it('keeps the filters, sets attention=true and the limit, and drops a cursor', () => {
    const q = needsQuery(new URLSearchParams('status=all&initiative=aa&limit=5&after=x&attention=false'));
    expect(q.get('status')).toBe('all');
    expect(q.get('initiative')).toBe('aa');
    expect(q.get('attention')).toBe('true');
    expect(q.get('limit')).toBe('200');
    expect(q.has('after')).toBe(false);
    expect(NEEDS_LIMIT).toBe(200);
  });
  it('does not change the query it is given', () => {
    const base = new URLSearchParams('status=all');
    needsQuery(base);
    expect(base.toString()).toBe('status=all');
  });
});

describe('texts', () => {
  it('words the more line and the heading', () => {
    expect(moreText(7)).toBe('+7 more');
    expect(needsHeading({ items: [item('a-1', 'done')], more: 0 })).toBe('Needs attention (1)');
    expect(needsHeading({ items: [item('a-1', 'done')], more: 4 })).toBe('Needs attention (5)');
  });
});

describe('readNeeds', () => {
  it('orders one page by the attention order and counts nothing more', async () => {
    const read = vi.fn(async (_q: URLSearchParams): Promise<TaskList> => ({ items: [item('a-1', 'done'), item('a-2', 'stranded'), item('a-3', 'asking')] }));
    const got = await readNeeds(read, new URLSearchParams('status=all'));
    expect(got.items.map((t) => t.ref)).toEqual(['a-2', 'a-3', 'a-1']);
    expect(got.more).toBe(0);
    expect(read).toHaveBeenCalledTimes(1);
    expect(read.mock.calls[0]![0].toString()).toBe('status=all&attention=true&limit=200');
  });

  it('counts the tasks past the limit by following the pages', async () => {
    const pages: Record<string, TaskList> = {
      '': { items: Array.from({ length: 200 }, (_, n) => item(`a-${n}`, 'done')), next_after: 'c1' },
      c1: { items: [item('b-1', 'done'), item('b-2', 'done')], next_after: 'c2' },
      c2: { items: [item('b-3', 'done')] },
    };
    const queries: string[] = [];
    const read = async (q: URLSearchParams) => {
      queries.push(q.toString());
      return pages[q.get('after') ?? '']!;
    };
    const got = await readNeeds(read, new URLSearchParams());
    expect(got.items).toHaveLength(200);
    expect(got.more).toBe(3);
    expect(queries[1]).toBe('attention=true&limit=1000&after=c1');
    expect(queries[2]).toBe('attention=true&limit=1000&after=c2');
  });

  it('shows at most 200 even when the API returns a larger page', async () => {
    const read = async (): Promise<TaskList> => ({ items: Array.from({ length: 201 }, (_, n) => item(`a-${n}`, 'done')) });
    expect((await readNeeds(read, new URLSearchParams())).items).toHaveLength(200);
  });

  it('passes a failure on', async () => {
    await expect(readNeeds(async () => Promise.reject(new Error('down')), new URLSearchParams())).rejects.toThrow('down');
  });
});

describe('withoutNeeds', () => {
  it('drops the tasks the section shows and keeps the rest in order', () => {
    const needs: NeedsAttention = { items: [item('a-2', 'done')], more: 0 };
    expect(withoutNeeds([item('a-1', 'done'), item('a-2', 'done'), item('a-3', 'done')], needs).map((t) => t.ref)).toEqual(['a-1', 'a-3']);
    expect(withoutNeeds([item('a-1', 'done')], NO_NEEDS)).toHaveLength(1);
  });
});

describe('NeedsStore', () => {
  const some = (ref: string): NeedsAttention => ({ items: [item(ref, 'done')], more: 0 });

  it('starts empty and holds what a load reads', async () => {
    const seen: NeedsState[] = [];
    const fetch = vi.fn(async () => some('a-1'));
    const s = new NeedsStore(fetch, (st) => seen.push(st));
    expect(s.state).toEqual({ needs: NO_NEEDS, error: undefined, loading: false, answersFilter: false });
    await s.load(new URLSearchParams('initiative=aa'));
    expect(s.state.needs.items.map((t) => t.ref)).toEqual(['a-1']);
    expect(fetch).toHaveBeenCalledWith(new URLSearchParams('initiative=aa'));
    expect(seen.map((st) => st.loading)).toEqual([true, false]);
  });

  it('shows an empty section without a fetch for a filter that cannot hold one', async () => {
    const fetch = vi.fn(async () => some('a-1'));
    const s = new NeedsStore(fetch, () => undefined);
    await s.load(new URLSearchParams());
    await s.load(null);
    expect(s.state).toEqual({ needs: NO_NEEDS, error: undefined, loading: false, answersFilter: true });
    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it('keeps the section it had on a failure and says why', async () => {
    let fail = false;
    const s = new NeedsStore(async () => (fail ? Promise.reject(new Error('The server is not reachable.')) : some('a-1')), () => undefined);
    await s.load(new URLSearchParams());
    fail = true;
    await s.load(new URLSearchParams());
    expect(s.state.needs.items.map((t) => t.ref)).toEqual(['a-1']);
    expect(s.state.error).toBe('The server is not reachable.');
    fail = false;
    await s.load(new URLSearchParams());
    expect(s.state.error).toBeUndefined();
  });

  it('drops a fetch that lands after a newer one', async () => {
    const gates: ((n: NeedsAttention) => void)[] = [];
    const s = new NeedsStore(() => new Promise<NeedsAttention>((resolve) => gates.push(resolve)), () => undefined);
    const first = s.load(new URLSearchParams('a=1'));
    const second = s.load(new URLSearchParams('a=2'));
    gates[1]!(some('new-1'));
    await second;
    gates[0]!(some('old-1'));
    await first;
    expect(s.state.needs.items.map((t) => t.ref)).toEqual(['new-1']);
  });

  it('is loading while a read that is not quiet is out, and a quiet refresh never holds it', async () => {
    const gates: ((n: NeedsAttention) => void)[] = [];
    const s = new NeedsStore(() => new Promise<NeedsAttention>((resolve) => gates.push(resolve)), () => undefined);
    const quiet = s.load(new URLSearchParams('a=1'), true);
    expect(s.state.loading).toBe(false);
    gates[0]!(some('a-1'));
    await quiet;
    expect(s.state.loading).toBe(false);
    const loud = s.load(new URLSearchParams('a=2'));
    expect(s.state.loading).toBe(true);
    gates[1]!(some('a-2'));
    await loud;
    expect(s.state.loading).toBe(false);
    expect(s.state.needs.items.map((t) => t.ref)).toEqual(['a-2']);
  });

  it('is not held loading by a loud read older than a newer quiet answer, which that read then changes nothing of', async () => {
    const gates: ((n: NeedsAttention) => void)[] = [];
    const s = new NeedsStore(() => new Promise<NeedsAttention>((resolve) => gates.push(resolve)), () => undefined);
    const loud = s.load(new URLSearchParams('a=1'));
    expect(s.state.loading).toBe(true);
    const quiet = s.load(new URLSearchParams('a=1'), true);
    gates[1]!(some('quiet-1'));
    await quiet;
    expect(s.state).toMatchObject({ loading: false, answersFilter: true });
    gates[0]!(some('old-1'));
    await loud;
    expect(s.state).toMatchObject({ loading: false, answersFilter: true });
    expect(s.state.needs.items.map((t) => t.ref)).toEqual(['quiet-1']);
  });

  it('stays loading while its loud read is out when the newer quiet read failed', async () => {
    const gates: { settle: (n: NeedsAttention | Error) => void }[] = [];
    const s = new NeedsStore(
      () => new Promise<NeedsAttention>((resolve, reject) => gates.push({ settle: (n) => (n instanceof Error ? reject(n) : resolve(n)) })),
      () => undefined,
    );
    const loud = s.load(new URLSearchParams('a=1'));
    const quiet = s.load(new URLSearchParams('a=1'), true);
    gates[1]!.settle(new Error('boom'));
    await quiet;
    expect(s.state).toMatchObject({ loading: true, answersFilter: false, error: 'boom' });
    gates[0]!.settle(some('loud-1'));
    await loud;
    expect(s.state).toMatchObject({ loading: false, answersFilter: true, error: 'boom' });
  });

  it('is not loading after a failed read, which keeps the error', async () => {
    const s = new NeedsStore(() => Promise.reject(new Error('boom')), () => undefined);
    await s.load(new URLSearchParams());
    expect(s.state.loading).toBe(false);
    expect(s.state.error).toBe('boom');
  });
});

describe('NeedsStore answersFilter (the section was read under the filters now set)', () => {
  const some = (ref: string): NeedsAttention => ({ items: [item(ref, 'done')], more: 0 });
  const tick = () => new Promise((r) => setTimeout(r, 0));

  it('is set by a read that lands, and cleared while the next loading read is out or after it fails', async () => {
    let answer: () => Promise<NeedsAttention> = async () => some('a-1');
    const s = new NeedsStore(() => answer(), () => undefined);
    await s.load(new URLSearchParams());
    expect(s.state.answersFilter).toBe(true);
    let release: (n: NeedsAttention) => void = () => undefined;
    answer = () => new Promise((resolve) => (release = resolve));
    const next = s.load(new URLSearchParams('initiative=b'));
    await tick();
    expect(s.state).toMatchObject({ answersFilter: false, loading: true });
    expect(s.state.needs.items.map((t) => t.ref)).toEqual(['a-1']);
    release(some('b-1'));
    await next;
    expect(s.state).toMatchObject({ answersFilter: true, loading: false });
    answer = () => Promise.reject(new Error('boom'));
    await s.load(new URLSearchParams('initiative=c'));
    expect(s.state).toMatchObject({ answersFilter: false, loading: false, error: 'boom' });
    expect(s.state.needs.items.map((t) => t.ref)).toEqual(['b-1']);
  });

  it('a quiet refresh that fails leaves a section that answers the filters answering them, and one that does not unanswered', async () => {
    let answer: () => Promise<NeedsAttention> = async () => some('a-1');
    const s = new NeedsStore(() => answer(), () => undefined);
    await s.load(new URLSearchParams());
    answer = () => Promise.reject(new Error('boom'));
    await s.load(new URLSearchParams(), true);
    expect(s.state).toMatchObject({ answersFilter: true, error: 'boom', loading: false });
    await s.load(new URLSearchParams('initiative=b'));
    await s.load(new URLSearchParams('initiative=b'), true);
    expect(s.state.answersFilter).toBe(false);
  });

  it('drops a live refresh sent under the previous filters that lands after a filter change began, worked or failed', async () => {
    const gates: { query: string; settle: (n: NeedsAttention | Error) => void }[] = [];
    const s = new NeedsStore(
      (query) => new Promise<NeedsAttention>((resolve, reject) => gates.push({ query: query.toString(), settle: (n) => (n instanceof Error ? reject(n) : resolve(n)) })),
      () => undefined,
    );
    const first = s.load(new URLSearchParams('initiative=a'));
    gates[0]!.settle(some('a-1'));
    await first;
    const stale = s.load(new URLSearchParams('initiative=a'), true);
    const changing = s.load(new URLSearchParams('initiative=b'));
    expect(gates.map((g) => g.query)).toEqual(['initiative=a', 'initiative=a', 'initiative=b']);
    gates[1]!.settle(some('a-stale'));
    await stale;
    expect(s.state).toEqual({ needs: some('a-1'), error: undefined, loading: true, answersFilter: false });
    gates[2]!.settle(new Error('boom'));
    await changing;
    expect(s.state).toEqual({ needs: some('a-1'), error: 'boom', loading: false, answersFilter: false });
    const failedStale = s.load(new URLSearchParams('initiative=b'), true);
    const again = s.load(new URLSearchParams('initiative=c'));
    gates[3]!.settle(new Error('late'));
    await failedStale;
    expect(s.state).toMatchObject({ error: 'boom', loading: true, answersFilter: false });
    gates[4]!.settle(some('c-1'));
    await again;
    expect(s.state).toEqual({ needs: some('c-1'), error: undefined, loading: false, answersFilter: true });
  });

  it('drops the read of a filter since replaced that lands before the read of the newer one', async () => {
    const gates: ((n: NeedsAttention) => void)[] = [];
    const s = new NeedsStore(() => new Promise<NeedsAttention>((resolve) => gates.push(resolve)), () => undefined);
    const older = s.load(new URLSearchParams('initiative=a'));
    const newer = s.load(new URLSearchParams('initiative=b'));
    gates[0]!(some('a-1'));
    await older;
    expect(s.state).toEqual({ needs: NO_NEEDS, error: undefined, loading: true, answersFilter: false });
    gates[1]!(some('b-1'));
    await newer;
    expect(s.state).toEqual({ needs: some('b-1'), error: undefined, loading: false, answersFilter: true });
  });

  describe('a failed read never supersedes a successful answer for the current filters', () => {
    const gate = () => {
      const gates: { settle: (n: NeedsAttention | Error) => void }[] = [];
      const s = new NeedsStore(
        () => new Promise<NeedsAttention>((resolve, reject) => gates.push({ settle: (n) => (n instanceof Error ? reject(n) : resolve(n)) })),
        () => undefined,
      );
      return { gates, s };
    };
    const refs = (s: NeedsStore) => s.state.needs.items.map((t) => t.ref);
    const q = new URLSearchParams('initiative=b');

    it('a quiet refresh that fails first does not discard the filter change read that lands after it', async () => {
      const { gates, s } = gate();
      const first = s.load(new URLSearchParams('initiative=a'));
      gates[0]!.settle(some('a-1'));
      await first;
      const changing = s.load(q);
      const quiet = s.load(q, true);
      gates[2]!.settle(new Error('boom'));
      await quiet;
      expect(s.state).toEqual({ needs: some('a-1'), error: 'boom', loading: true, answersFilter: false });
      gates[1]!.settle(some('b-1'));
      await changing;
      expect(s.state).toEqual({ needs: some('b-1'), error: 'boom', loading: false, answersFilter: true });
    });

    it('an older success never overwrites a newer one, with a failure between them', async () => {
      const { gates, s } = gate();
      const a = s.load(q);
      const b = s.load(q, true);
      const c = s.load(q, true);
      gates[2]!.settle(some('newest'));
      await c;
      gates[1]!.settle(new Error('mid'));
      await b;
      gates[0]!.settle(some('oldest'));
      await a;
      expect(s.state).toEqual({ needs: some('newest'), error: undefined, loading: false, answersFilter: true });
    });

    it('a success newer than the failure clears its error; one older than it leaves the error', async () => {
      const { gates, s } = gate();
      const a = s.load(q);
      const b = s.load(q, true);
      const c = s.load(q, true);
      gates[1]!.settle(new Error('mid'));
      await b;
      gates[0]!.settle(some('old'));
      await a;
      expect(s.state).toMatchObject({ answersFilter: true, error: 'mid' });
      gates[2]!.settle(some('new'));
      await c;
      expect(s.state).toMatchObject({ answersFilter: true, error: undefined });
      expect(refs(s)).toEqual(['new']);
    });

    it('a quiet failure on a current snapshot reports its error and leaves it answering', async () => {
      const { gates, s } = gate();
      const first = s.load(q);
      gates[0]!.settle(some('b-1'));
      await first;
      const quiet = s.load(q, true);
      gates[1]!.settle(new Error('down'));
      await quiet;
      expect(s.state).toEqual({ needs: some('b-1'), error: 'down', loading: false, answersFilter: true });
    });
  });
});
