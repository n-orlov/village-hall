import { describe, expect, it, vi } from 'vitest';
import {
  ACTORS_VIEW,
  ACTOR_COLUMNS,
  ACTOR_SORT_COLUMNS,
  ACTOR_SORT_LABELS,
  actorRows,
  actorsHash,
  sortOfQuery,
  ActorsApi,
  ActorsStore,
  affectsActors,
  copyToast,
  copyWayBackLabel,
  orderActors,
  type ActorsState,
  type ActorView,
  type LeasedTask,
  actorMatches,
  actorTagChoices,
  filterActors,
  leaseTagsByTask,
  viewFromQuery,
  viewToQuery,
} from './actorsView';
import type { Browser } from './session';
import { sortRows } from './tableSort';
import { chooseSort, headerStates, restoreSort, selectChoices, selectValue, sortSurface, sortedHash } from './columnSort';
import { openView, saveViewQuery, viewKey, type ViewStorage } from './viewState';

const NOW = new Date('2026-03-10T12:00:00Z');
const json = (body: object, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

function actor(handle: string, lastSeen: string, over: Partial<ActorView> = {}): ActorView {
  return { handle, kind: 'agent', last_seen: lastSeen, leases: [], asks: [], ...over };
}

const LEASE = { ref: 'L7', task: 'aa-3', intent: 'edit the parser', expires_at: '2026-03-10T12:41:00Z', resources: ['repo:x'] };

describe('orderActors', () => {
  it('puts the actors with a live lease first, each group newest last_seen first, ties by handle', () => {
    const list = [
      actor('idle-new', '2026-03-10T11:59:00Z'),
      actor('busy-old', '2026-03-01T00:00:00Z', { leases: [LEASE] }),
      actor('idle-b', '2026-03-09T00:00:00Z'),
      actor('idle-a', '2026-03-09T00:00:00Z'),
      actor('busy-new', '2026-03-10T11:00:00Z', { leases: [LEASE] }),
    ];
    expect(orderActors(list).map((a) => a.handle)).toEqual(['busy-new', 'busy-old', 'idle-new', 'idle-a', 'idle-b']);
  });

  it('leaves its input alone', () => {
    const list = [actor('b', '2026-03-09T00:00:00Z'), actor('a', '2026-03-09T00:00:00Z', { leases: [LEASE] })];
    orderActors(list);
    expect(list.map((a) => a.handle)).toEqual(['b', 'a']);
  });

});

describe('actorRows', () => {
  it('draws a live lease as its ref, the task it links to, the intent and when it runs out', () => {
    const [row] = actorRows([actor('ann', '2026-03-10T11:57:00Z', { leases: [LEASE], way_back: 'tmux attach -t ann', asks: [{ ref: 'A1', question: 'q', created_at: '2026-03-10T00:00:00Z' } as never] })], NOW);
    expect(row).toMatchObject({
      handle: 'ann',
      kind: 'agent',
      alive: true,
      wayBack: 'tmux attach -t ann',
      lastSeen: '3 minutes ago',
      openAsks: 1,
      leases: [{ ref: 'L7', task: 'aa-3', href: '#/t/aa-3', intent: 'edit the parser', expires: 'expires in 41m', resources: ['repo:x'] }],
    });
    expect(row!.lastSeenTitle).toMatch(/^\d{4}-\d\d-\d\d \d\d:\d\d$/);
  });

  it('draws an idle actor as not alive, with no leases', () => {
    const [row] = actorRows([actor('bob', '2026-03-10T11:00:00Z')], NOW);
    expect(row).toMatchObject({ alive: false, leases: [], openAsks: 0, lastSeen: '1 hour ago' });
  });

  it('has no way back for an actor that has none, an empty one included', () => {
    expect(actorRows([actor('a', '2026-03-10T11:00:00Z')], NOW)[0]!.wayBack).toBeUndefined();
    expect(actorRows([actor('a', '2026-03-10T11:00:00Z', { way_back: '' })], NOW)[0]!.wayBack).toBeUndefined();
  });

  it('is empty for no actors', () => {
    expect(actorRows([], NOW)).toEqual([]);
  });
});

describe('the copy words', () => {
  it('names the actor on the button and in the toast, and tells how to copy by hand when it failed', () => {
    expect(copyWayBackLabel('ann')).toBe('Copy way back of ann');
    expect(copyToast('ann', true)).toBe('Copied the way back of ann');
    expect(copyToast('ann', false)).toBe('Copying failed. Select the way back and copy it by hand.');
  });
});

describe('affectsActors', () => {
  it('refetches on any board write but an API key event', () => {
    expect(affectsActors({ type: 'lease_started' })).toBe(true);
    expect(affectsActors({ type: 'note_posted' })).toBe(true);
    expect(affectsActors({ type: 'key_created' })).toBe(false);
  });
});

describe('ActorsApi', () => {
  it('lists GET /actors, same origin, under the mount prefix', async () => {
    const fetchFn = vi.fn(async (_input: string, _init?: RequestInit) => json({ items: [actor('ann', '2026-03-10T11:00:00Z')] }));
    const browser: Browser = { fetch: fetchFn, assign: vi.fn(), pathname: '/board/', setHash: vi.fn() };
    expect((await new ActorsApi(browser, () => 't').list()).map((a) => a.handle)).toEqual(['ann']);
    expect(fetchFn.mock.calls[0]![0]).toBe('/board/api/v1/actors');
    expect(fetchFn.mock.calls[0]![1]?.credentials).toBe('same-origin');
    expect(fetchFn.mock.calls[0]![1]?.headers).toEqual({ Accept: 'application/json' });
  });

  it('names what it was doing when the read is refused', async () => {
    const browser: Browser = { fetch: vi.fn(async () => new Response('', { status: 500 })), assign: vi.fn(), pathname: '/', setHash: vi.fn() };
    await expect(new ActorsApi(browser, () => 't').list()).rejects.toThrow(/Listing the actors/);
  });
});

describe('ActorsStore', () => {
  function setup(list: () => Promise<ActorView[]>, leasedTasks: () => Promise<LeasedTask[]> = async () => []) {
    const states: ActorsState[] = [];
    const store = new ActorsStore({ list, leasedTasks }, (s) => states.push(s));
    return { store, states };
  }

  it('starts loading, with nothing loaded', () => {
    expect(setup(async () => []).store.state).toEqual({ actors: [], leased: [], loaded: false, loading: true, error: '' });
  });

  it('shows the actors once the read lands', async () => {
    const { store, states } = setup(async () => [actor('ann', '2026-03-10T11:00:00Z')]);
    await store.load();
    expect(states.at(-1)).toMatchObject({ loaded: true, loading: false, error: '' });
    expect(states.at(-1)!.actors.map((a) => a.handle)).toEqual(['ann']);
    expect(store.state).toBe(states.at(-1));
  });

  it('keeps what it shows and says why when a refresh fails', async () => {
    let fail = false;
    const { store } = setup(async () => {
      if (fail) throw new Error('The server is not reachable.');
      return [actor('ann', '2026-03-10T11:00:00Z')];
    });
    await store.load();
    fail = true;
    await store.load();
    expect(store.state).toMatchObject({ loaded: true, loading: false, error: 'The server is not reachable.' });
    expect(store.state.actors).toHaveLength(1);
  });

  it('drops an answer that lands after a newer one', async () => {
    const resolvers: ((a: ActorView[]) => void)[] = [];
    const { store } = setup(() => new Promise((resolve) => resolvers.push(resolve)));
    const first = store.load();
    const second = store.load();
    resolvers[1]!([actor('new', '2026-03-10T11:00:00Z')]);
    await second;
    resolvers[0]!([actor('stale', '2026-03-09T11:00:00Z')]);
    await first;
    expect(store.state.actors.map((a) => a.handle)).toEqual(['new']);
    expect(store.state.loading).toBe(false);
  });
});

function memory(initial: Record<string, string> = {}): ViewStorage & { data: Map<string, string> } {
  const data = new Map(Object.entries(initial));
  return {
    data,
    getItem: (k) => data.get(k) ?? null,
    setItem: (k, v) => void data.set(k, v),
    removeItem: (k) => void data.delete(k),
    key: (i) => [...data.keys()][i] ?? null,
    get length() {
      return data.size;
    },
  };
}

describe('sort <-> query encoding', () => {
  it('writes the sort as sort= and dir=, and nothing for the default order', () => {
    expect(actorsHash({ tags: [], sort: { column: 'seen', dir: 'desc' } })).toBe('#/actors?sort=seen&dir=desc');
    expect(actorsHash({ tags: [], sort: { column: 'actor', dir: 'asc' } })).toBe('#/actors?sort=actor&dir=asc');
    expect(actorsHash({ tags: [], sort: null })).toBe('#/actors');
  });

  it('reads the sort back, with dir defaulting to ascending', () => {
    expect(sortOfQuery('sort=leases&dir=desc')).toEqual({ column: 'leases', dir: 'desc' });
    expect(sortOfQuery('sort=seen')).toEqual({ column: 'seen', dir: 'asc' });
    expect(sortOfQuery('')).toBeNull();
  });

  it('takes the default order for an unknown column and a bad direction', () => {
    expect(sortOfQuery('sort=way_back&dir=asc')).toBeNull();
    expect(sortOfQuery('sort=actor&dir=sideways')).toBeNull();
    expect(sortOfQuery('dir=desc')).toBeNull();
  });

  it('round-trips every sortable column in both directions', () => {
    for (const column of ACTOR_SORT_COLUMNS) {
      for (const dir of ['asc', 'desc'] as const) {
        expect(sortOfQuery(actorsHash({ tags: [], sort: { column, dir } }).split('?')[1] ?? '')).toEqual({ column, dir });
      }
    }
  });
});

describe('columns', () => {
  it('names a label for every sortable column, in the table order', () => {
    expect(ACTOR_SORT_COLUMNS).toEqual(['actor', 'leases', 'seen', 'wayBack']);
    expect(ACTOR_SORT_LABELS.map((l) => l.column)).toEqual(ACTOR_SORT_COLUMNS);
    expect(ACTOR_SORT_LABELS.map((l) => l.label)).toEqual(['Actor', 'Live leases', 'Last seen', 'Way back']);
    expect(ACTORS_VIEW).toBe('actors');
  });

  it('sorts handles ignoring case, first lease refs by number and last seen chronologically, the empty last', () => {
    const rows = actorRows(
      [
        actor('Bob', '2026-03-01T00:00:00Z', { leases: [{ ...LEASE, ref: 'L10' }] }),
        actor('alice', '2026-03-05T00:00:00Z', { leases: [{ ...LEASE, ref: 'L9' }] }),
        actor('carol', '2026-03-03T00:00:00Z'),
      ],
      NOW,
    );
    const handles = (column: string, dir: 'asc' | 'desc') => sortRows(rows, { column, dir }, ACTOR_COLUMNS).map((r) => r.handle);
    expect(handles('actor', 'asc')).toEqual(['alice', 'Bob', 'carol']);
    expect(handles('actor', 'desc')).toEqual(['carol', 'Bob', 'alice']);
    expect(handles('leases', 'asc')).toEqual(['alice', 'Bob', 'carol']);
    expect(handles('leases', 'desc')).toEqual(['Bob', 'alice', 'carol']);
    expect(handles('seen', 'asc')).toEqual(['Bob', 'carol', 'alice']);
    expect(handles('seen', 'desc')).toEqual(['alice', 'carol', 'Bob']);
  });

  it('compares each column by its own type: text, ref and time', () => {
    expect(Object.fromEntries(Object.entries(ACTOR_COLUMNS).map(([name, column]) => [name, column.type]))).toEqual({ actor: 'text', leases: 'ref', seen: 'time', wayBack: 'text' });
    // 23:00Z is later than 00:00+02:00 of the same date, though it sorts first as text.
    const rows = actorRows([actor('a', '2026-03-05T00:00:00+02:00'), actor('b', '2026-03-04T23:00:00Z')], NOW);
    expect(sortRows(rows, { column: 'seen', dir: 'asc' }, ACTOR_COLUMNS).map((r) => r.handle)).toEqual(['a', 'b']);
  });

  it('sorts Way back as text with the actors that have none last in both directions', () => {
    const rows = actorRows(
      [
        actor('none-a', '2026-03-01T00:00:00Z'),
        actor('zed', '2026-03-02T00:00:00Z', { way_back: 'board attach zed' }),
        actor('amy', '2026-03-03T00:00:00Z', { way_back: 'Board attach amy' }),
        actor('none-b', '2026-03-04T00:00:00Z', { way_back: '' }),
      ],
      NOW,
    );
    const handles = (dir: 'asc' | 'desc') => sortRows(rows, { column: 'wayBack', dir }, ACTOR_COLUMNS).map((r) => r.handle);
    expect(handles('asc').slice(0, 2)).toEqual(['amy', 'zed']);
    expect(handles('desc').slice(0, 2)).toEqual(['zed', 'amy']);
    expect(handles('asc').slice(2).sort()).toEqual(['none-a', 'none-b']);
    expect(handles('desc').slice(2).sort()).toEqual(['none-a', 'none-b']);
  });

  it('keeps the default order when nothing is sorted', () => {
    const rows = actorRows([actor('b', '2026-03-01T00:00:00Z'), actor('a', '2026-03-09T00:00:00Z')], NOW);
    expect(sortRows(rows, null, ACTOR_COLUMNS).map((r) => r.handle)).toEqual(['a', 'b']);
  });
});

describe('columns, more cases of the same rule', () => {
  const rows = () =>
    actorRows(
      [
        actor('Bob', '2026-03-01T00:00:00Z', { leases: [{ ...LEASE, ref: 'L10' }, { ...LEASE, ref: 'L2' }] }),
        actor('alice', '2026-03-05T00:00:00Z', { leases: [{ ...LEASE, ref: 'L9' }] }),
        actor('carol', '2026-03-03T00:00:00Z'),
        actor('dave', '2026-03-04T00:00:00Z'),
      ],
      NOW,
    );
  const handles = (column: string, dir: 'asc' | 'desc') => sortRows(rows(), { column, dir }, ACTOR_COLUMNS).map((r) => r.handle);

  it('sorts Live leases by the first lease only and keeps the actors without one last in both directions', () => {
    expect(handles('leases', 'asc').slice(0, 2)).toEqual(['alice', 'Bob']);
    expect(handles('leases', 'desc').slice(0, 2)).toEqual(['Bob', 'alice']);
    expect(handles('leases', 'asc').slice(2).sort()).toEqual(['carol', 'dave']);
    expect(handles('leases', 'desc').slice(2).sort()).toEqual(['carol', 'dave']);
  });

  it('keeps actors that tie on a column in the order the view draws them', () => {
    const tied = actorRows([actor('b', '2026-03-05T00:00:00Z'), actor('a', '2026-03-05T00:00:00Z'), actor('c', '2026-03-05T00:00:00Z')], NOW);
    const order = (dir: 'asc' | 'desc') => sortRows(tied, { column: 'seen', dir }, ACTOR_COLUMNS).map((r) => r.handle);
    expect(order('asc')).toEqual(['a', 'b', 'c']);
    expect(order('desc')).toEqual(['a', 'b', 'c']);
  });

  it('sorts a single actor and no actors without failing', () => {
    expect(sortRows(actorRows([], NOW), { column: 'actor', dir: 'desc' }, ACTOR_COLUMNS)).toEqual([]);
    expect(sortRows(actorRows([actor('solo', '2026-03-05T00:00:00Z')], NOW), { column: 'wayBack', dir: 'asc' }, ACTOR_COLUMNS)).toHaveLength(1);
  });

  it('leaves the rows it was given in their order', () => {
    const input = rows();
    const before = input.map((r) => r.handle);
    sortRows(input, { column: 'actor', dir: 'asc' }, ACTOR_COLUMNS);
    expect(input.map((r) => r.handle)).toEqual(before);
  });
});

describe('every column is sortable and survives a reload', () => {
  it('has a phone label, a query encoding and a saved-state restore for each column', () => {
    for (const column of ACTOR_SORT_COLUMNS) {
      expect(ACTOR_SORT_LABELS.some((l) => l.column === column)).toBe(true);
      expect(actorsHash({ tags: [], sort: { column, dir: 'desc' } })).toBe(`#/actors?sort=${column}&dir=desc`);
      const storage = memory();
      saveViewQuery(storage, ACTORS_VIEW, actorsHash({ tags: [], sort: { column, dir: 'desc' } }).split('?')[1] ?? '');
      const query = openView({ storage, replaceHash: () => undefined }, ACTORS_VIEW, '#/actors', '');
      expect(sortOfQuery(query)).toEqual({ column, dir: 'desc' });
    }
  });
});

describe('saved state', () => {
  it('opens a bare route with the saved query, in place', () => {
    const storage = memory();
    saveViewQuery(storage, ACTORS_VIEW, 'sort=seen&dir=desc');
    expect(viewKey(ACTORS_VIEW)).toBe('vh.view.v1.actors');
    const replaced: string[] = [];
    const query = openView({ storage, replaceHash: (h) => replaced.push(h) }, ACTORS_VIEW, '#/actors', '');
    expect(replaced).toEqual(['#/actors?sort=seen&dir=desc']);
    expect(sortOfQuery(query)).toEqual({ column: 'seen', dir: 'desc' });
  });

  it('lets a fragment with a query win and saves it', () => {
    const storage = memory();
    saveViewQuery(storage, ACTORS_VIEW, 'sort=actor&dir=asc');
    const query = openView({ storage, replaceHash: () => undefined }, ACTORS_VIEW, '#/actors', 'sort=leases&dir=desc');
    expect(sortOfQuery(query)).toEqual({ column: 'leases', dir: 'desc' });
    expect(JSON.parse(storage.data.get('vh.view.v1.actors')!)).toEqual({ v: 1, query: 'sort=leases&dir=desc' });
  });
});

const TASK_A: LeasedTask = {
  ref: 'aa-3',
  tag_marks: [
    { tag: 'infra', source: 'task' },
    { tag: 'web', source: 'initiative' },
  ],
};
const TASK_B: LeasedTask = { ref: 'bb-1', tag_marks: [{ tag: 'claude', source: 'actor' }] };
const leaseOn = (task: string) => ({ ...LEASE, task });

describe('the tag filter over the tasks an actor holds leases on', () => {
  const byTask = leaseTagsByTask([TASK_A, TASK_B]);

  it('keeps an actor whose leased tasks carry every chosen tag, whatever the source of the tag', () => {
    const row = { leases: [leaseOn('aa-3'), leaseOn('bb-1')] } as never;
    expect(actorMatches(row, ['infra'], byTask)).toBe(true);
    expect(actorMatches(row, ['web', 'claude'], byTask)).toBe(true);
    expect(actorMatches(row, [], byTask)).toBe(true);
  });

  it('drops an actor when one chosen tag is carried by none of its leased tasks', () => {
    const row = { leases: [leaseOn('aa-3')] } as never;
    expect(actorMatches(row, ['infra', 'claude'], byTask)).toBe(false);
    expect(actorMatches({ leases: [leaseOn('unknown-9')] } as never, ['infra'], byTask)).toBe(false);
  });

  it('drops an actor with no lease as soon as a tag is chosen, and keeps it when none is', () => {
    expect(actorMatches({ leases: [] }, ['infra'], byTask)).toBe(false);
    expect(actorMatches({ leases: [] }, [], byTask)).toBe(true);
  });

  it('filters the rows in the order given', () => {
    const rows = actorRows(
      [actor('idle', '2026-03-10T11:00:00Z'), actor('ann', '2026-03-10T11:00:00Z', { leases: [leaseOn('aa-3')] }), actor('bob', '2026-03-10T10:00:00Z', { leases: [leaseOn('bb-1')] })],
      NOW,
    );
    expect(filterActors(rows, ['web'], [TASK_A, TASK_B]).map((r) => r.handle)).toEqual(['ann']);
    expect(filterActors(rows, [], [TASK_A, TASK_B]).map((r) => r.handle)).toEqual(['ann', 'bob', 'idle']);
  });

  it('offers every tag of the leased tasks and the chosen ones, sorted, with their sources', () => {
    expect(actorTagChoices([TASK_A, TASK_B], ['zzz']).map((c) => c.tag)).toEqual(['claude', 'infra', 'web', 'zzz']);
    expect(actorTagChoices([TASK_A], []).find((c) => c.tag === 'web')!.sources).toEqual(['initiative']);
    expect(actorTagChoices([], [])).toEqual([]);
  });

  it('round-trips two chosen tags and the sort through the fragment', () => {
    const state = { tags: ['infra', 'web'], sort: { column: 'seen', dir: 'desc' } as const };
    expect(viewToQuery(state)).toBe('tag=infra&tag=web&sort=seen&dir=desc');
    expect(actorsHash(state)).toBe('#/actors?tag=infra&tag=web&sort=seen&dir=desc');
    expect(viewFromQuery(actorsHash(state).split('?')[1] ?? '')).toEqual(state);
    expect(actorsHash({ tags: [], sort: null })).toBe('#/actors');
  });

  it('restores the saved filter when the fragment is empty, and lets a fragment with tags win', () => {
    const storage = memory();
    saveViewQuery(storage, ACTORS_VIEW, 'tag=infra&tag=web&sort=actor&dir=asc');
    const replaced: string[] = [];
    const query = openView({ storage, replaceHash: (h) => replaced.push(h) }, ACTORS_VIEW, '#/actors', '');
    expect(replaced).toEqual(['#/actors?tag=infra&tag=web&sort=actor&dir=asc']);
    expect(viewFromQuery(query)).toEqual({ tags: ['infra', 'web'], sort: { column: 'actor', dir: 'asc' } });
    const won = openView({ storage, replaceHash: () => undefined }, ACTORS_VIEW, '#/actors', 'tag=claude');
    expect(viewFromQuery(won).tags).toEqual(['claude']);
    expect(JSON.parse(storage.data.get('vh.view.v1.actors')!)).toEqual({ v: 1, query: 'tag=claude' });
  });
});

describe('ActorsApi.leasedTasks', () => {
  it('reads the tasks with a live lease, page by page, same origin', async () => {
    const urls: string[] = [];
    const fetchFn = vi.fn(async (input: string) => {
      urls.push(input);
      return json(urls.length === 1 ? { items: [TASK_A], next_after: 'aa-3' } : { items: [TASK_B] });
    });
    const browser: Browser = { fetch: fetchFn, assign: vi.fn(), pathname: '/board/', setHash: vi.fn() };
    expect((await new ActorsApi(browser, () => 't').leasedTasks()).map((t) => t.ref)).toEqual(['aa-3', 'bb-1']);
    expect(urls[0]).toBe('/board/api/v1/tasks?active=true&status=all&limit=1000');
    expect(urls[1]).toBe('/board/api/v1/tasks?active=true&status=all&limit=1000&after=aa-3');
  });
});

describe('the headers and the Sort select', () => {
  it('gives the four columns a sortable header from 768 px and a Sort choice below it, in the table order', () => {
    const states = headerStates({ column: 'seen', dir: 'desc' }, ACTOR_SORT_LABELS);
    expect(states.map((h) => h.column)).toEqual(['actor', 'leases', 'seen', 'wayBack']);
    expect(states.map((h) => h.label)).toEqual(['Actor', 'Live leases', 'Last seen', 'Way back']);
    expect(states.map((h) => h.ariaSort)).toEqual(['none', 'none', 'descending', 'none']);
    expect(states.find((h) => h.column === 'seen')).toMatchObject({ mark: '▼', next: null });
    expect(states.find((h) => h.column === 'leases')?.next).toEqual({ column: 'leases', dir: 'asc' });
    expect(sortSurface(767)).toBe('select');
    expect(sortSurface(768)).toBe('headers');
    for (const { column } of ACTOR_SORT_LABELS) {
      for (const dir of ['asc', 'desc'] as const) {
        expect(chooseSort(`${column}:${dir}`, ACTOR_SORT_LABELS)).toEqual({ column, dir });
        expect(selectValue({ column, dir })).toBe(`${column}:${dir}`);
      }
    }
    expect(selectChoices(ACTOR_SORT_LABELS)).toHaveLength(1 + 2 * ACTOR_SORT_LABELS.length);
    expect(chooseSort('', ACTOR_SORT_LABELS)).toBeNull();
    expect(chooseSort('status:asc', ACTOR_SORT_LABELS)).toBeNull();
  });

  it('writes the header sort into the fragment next to the tag chips and reads it back', () => {
    expect(sortedHash('#/actors', 'tag=a', { column: 'wayBack', dir: 'desc' })).toBe('#/actors?tag=a&sort=wayBack&dir=desc');
    expect(sortedHash('#/actors', 'tag=a&sort=actor&dir=asc', null)).toBe('#/actors?tag=a');
    expect(restoreSort('sort=seen&dir=desc', ACTOR_SORT_LABELS)).toEqual({ column: 'seen', dir: 'desc' });
    expect(restoreSort('sort=status&dir=desc', ACTOR_SORT_LABELS)).toBeNull();
  });
});
