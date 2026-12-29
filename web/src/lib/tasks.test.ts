import { afterEach, describe, expect, it, vi } from 'vitest';
import { InitiativesError, type InitiativeListItem, type TaskListItem } from './initiatives';
import { emptyNewTask } from './newTask';
import { DEFAULT_TASKS_FILTER } from './taskFilters';
import { affectsTasks, NewTaskStore, openInitiatives, showsSkeleton, TasksApi, TasksStore, watchTasks, type NewTaskState, type TasksState } from './tasks';
import { DEBOUNCE_MS, Live, type LiveEnv, type StreamSource } from './live';
import type { Browser } from './session';

const task = (ref: string) => ({ id: 'id-' + ref, ref, title: 'Title ' + ref }) as TaskListItem;
const json = (body: object, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const problem = (status: number, body: object) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/problem+json' } });

function api(respond: (url: string, init?: RequestInit) => Promise<Response>, pathname = '/') {
  const fetchFn = vi.fn((input: string, init?: RequestInit) => respond(input, init));
  const browser: Browser = { fetch: fetchFn, assign: vi.fn(), pathname, setHash: vi.fn() };
  return { api: new TasksApi(browser, () => 'csrf-1'), fetchFn };
}

describe('TasksApi', () => {
  it('lists the tasks of a filter with the API query, following next_after through the pages', async () => {
    const { api: a, fetchFn } = api(async (url) =>
      url.includes('after=') ? json({ items: [task('aa-2')] }) : json({ items: [task('aa-1')], next_after: 'aa-1' }),
    );
    const items = await a.list({ ...DEFAULT_TASKS_FILTER, kind: 'watch', blocked: 'yes', text: 'a b' });
    expect(items.map((t) => t.ref)).toEqual(['aa-1', 'aa-2']);
    expect(fetchFn.mock.calls.map((c) => c[0])).toEqual([
      '/api/v1/tasks?status=not_closed&kind=watch&blocked=true&q=a+b&limit=1000',
      '/api/v1/tasks?status=not_closed&kind=watch&blocked=true&q=a+b&limit=1000&after=aa-1',
    ]);
    expect(fetchFn.mock.calls[0]![1]).toMatchObject({ credentials: 'same-origin', headers: { Accept: 'application/json' } });
  });

  it('reads one refresh of 600 not-closed tasks in one list call at limit=1000', async () => {
    const six = Array.from({ length: 600 }, (_, i) => task(`aa-${i + 1}`));
    const { api: a, fetchFn } = api(async () => json({ items: six }));
    const items = await a.list(DEFAULT_TASKS_FILTER);
    expect(items).toHaveLength(600);
    expect(fetchFn.mock.calls.map((c) => c[0])).toEqual(['/api/v1/tasks?status=not_closed&limit=1000']);
  });

  it('counts the tasks of a query with the count form: one request, the count and no rows', async () => {
    const { api: a, fetchFn } = api(async () => json({ count: 7 }));
    expect(await a.count(new URLSearchParams({ status: 'open', active: 'true' }))).toBe(7);
    expect(fetchFn.mock.calls.map((c) => c[0])).toEqual(['/api/v1/tasks/count?status=open&active=true']);
    expect(fetchFn.mock.calls[0]![1]).toMatchObject({ credentials: 'same-origin', headers: { Accept: 'application/json' } });
  });

  it('reads the open tasks of every initiative', async () => {
    const { api: a, fetchFn } = api(async () => json({ items: [task('aa-1')] }));
    expect((await a.openTasks()).map((t) => t.ref)).toEqual(['aa-1']);
    expect(fetchFn.mock.calls[0]![0]).toBe('/api/v1/tasks?status=open');
  });

  it('reads the sources of ten tags in one request, each in the server\'s spelling and once', async () => {
    const tags = Array.from({ length: 10 }, (_, i) => `tag-${i}`);
    const { api: a, fetchFn } = api(async () => json({ 'tag-0': ['task', 'initiative'], 'tag-3': ['actor'] }));
    expect(await a.tagSources([...tags, ' TAG-0 '])).toEqual({ 'tag-0': ['task', 'initiative'], 'tag-3': ['actor'] });
    expect(fetchFn).toHaveBeenCalledTimes(1);
    expect(fetchFn.mock.calls[0]![0]).toBe(`/api/v1/tasks/tag-sources?status=all&${tags.map((t) => `tag=${t}`).join('&')}`);
    expect(fetchFn.mock.calls[0]![1]).toMatchObject({ credentials: 'same-origin', headers: { Accept: 'application/json' } });
  });

  it('has no entry for a tag nothing carries', async () => {
    const { api: a } = api(async () => json({}));
    expect(await a.tagSources(['none'])).toEqual({});
  });

  it('refuses the tag read when the server does', async () => {
    const { api: a } = api(async () => problem(500, { title: 'boom' }));
    await expect(a.tagSources(['x'])).rejects.toBeInstanceOf(InitiativesError);
  });

  it('honours the mount prefix', async () => {
    const { api: a, fetchFn } = api(async () => json({ items: [] }), '/board/');
    await a.openTasks();
    expect(fetchFn.mock.calls[0]![0]).toBe('/board/api/v1/tasks?status=open');
  });

  it('posts a create with the JSON body and the CSRF token and returns the task', async () => {
    const { api: a, fetchFn } = api(async () => json({ ref: 'aa-1' }, 201));
    const made = await a.create({ initiative: 'aa', title: 'T' });
    expect(made.ref).toBe('aa-1');
    const [url, init] = fetchFn.mock.calls[0]!;
    expect(url).toBe('/api/v1/tasks');
    expect(init).toMatchObject({ method: 'POST', credentials: 'same-origin', body: '{"initiative":"aa","title":"T"}' });
    expect(init!.headers).toMatchObject({ 'Content-Type': 'application/json', 'X-CSRF-Token': 'csrf-1' });
  });

  it('turns a refusal into an error carrying the status and the problem detail', async () => {
    const { api: a } = api(async () => problem(409, { title: 'Conflict', detail: 'initiative is closed' }));
    await expect(a.create({ initiative: 'aa', title: 'T' })).rejects.toMatchObject({ status: 409, message: expect.stringContaining('initiative is closed') });
  });

  it('says the server is not reachable when the request fails', async () => {
    const { api: a } = api(async () => {
      throw new Error('offline');
    });
    await expect(a.openTasks()).rejects.toEqual(new InitiativesError(0, 'The server is not reachable.'));
  });
});

describe('TasksStore', () => {
  function store(list: () => Promise<TaskListItem[]>) {
    const seen: TasksState[] = [];
    return { s: new TasksStore({ list }, (st) => seen.push(st)), seen };
  }

  it('starts loading under the default filter, or the one it is given', () => {
    expect(store(async () => []).s.state).toEqual({ tasks: [], filter: DEFAULT_TASKS_FILTER, loading: true, error: undefined, answersFilter: false });
    const filter = { ...DEFAULT_TASKS_FILTER, kind: 'watch' as const };
    expect(new TasksStore({ list: async () => [] }, () => undefined, filter).state.filter).toBe(filter);
  });

  it('loads the tasks and stops loading', async () => {
    const { s } = store(async () => [task('aa-1')]);
    await s.load();
    expect(s.state).toMatchObject({ loading: false, error: undefined });
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['aa-1']);
  });

  it('shows the error of a failed load and stops loading', async () => {
    const { s } = store(async () => {
      throw new InitiativesError(500, 'boom');
    });
    await s.load();
    expect(s.state).toMatchObject({ loading: false, error: 'boom', tasks: [] });
  });

  it('fetches under the new filter when it is set', async () => {
    const list = vi.fn(async () => [task('aa-1')]);
    const { s } = store(list);
    const filter = { ...DEFAULT_TASKS_FILTER, status: 'done' as const };
    await s.setFilter(filter);
    expect(list).toHaveBeenCalledWith(filter);
    expect(s.state.filter).toBe(filter);
  });

  it('shows the newest fetch when an older one lands after it', async () => {
    const resolvers: ((t: TaskListItem[]) => void)[] = [];
    const { s } = store(() => new Promise((resolve) => resolvers.push(resolve)));
    const first = s.load();
    const second = s.load();
    resolvers[1]!([task('new')]);
    await second;
    resolvers[0]!([task('old')]);
    await first;
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['new']);
    expect(s.state.loading).toBe(false);
  });
});

describe('TasksStore refresh (a live event)', () => {
  const tick = () => new Promise((r) => setTimeout(r, 0));
  function gated() {
    const gates: { resolve: (t: TaskListItem[]) => void; reject: (e: unknown) => void }[] = [];
    const list = () => new Promise<TaskListItem[]>((resolve, reject) => gates.push({ resolve, reject }));
    return { gates, list };
  }

  it('swaps the rows without making the list loading, and a row that left the filter goes', async () => {
    const { gates, list } = gated();
    const seen: boolean[] = [];
    const s = new TasksStore({ list }, (st) => seen.push(st.loading));
    const first = s.load();
    gates[0]!.resolve([task('aa-1'), task('aa-2')]);
    await first;
    seen.length = 0;
    const again = s.refresh();
    await tick();
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['aa-1', 'aa-2']);
    gates[1]!.resolve([task('aa-1')]);
    await again;
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['aa-1']);
    expect(s.state).toMatchObject({ loading: false, error: undefined });
    expect(seen).not.toContain(true);
  });

  it('keeps the rows it had when the read fails and says why', async () => {
    const { gates, list } = gated();
    const s = new TasksStore({ list }, () => undefined);
    const first = s.load();
    gates[0]!.resolve([task('aa-1')]);
    await first;
    const again = s.refresh();
    gates[1]!.reject(new InitiativesError(503, 'down'));
    await again;
    expect(s.state).toMatchObject({ loading: false, error: 'down' });
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['aa-1']);
  });

  it('drops an older read that lands after a newer one', async () => {
    const { gates, list } = gated();
    const s = new TasksStore({ list }, () => undefined);
    const first = s.refresh();
    const second = s.refresh();
    gates[1]!.resolve([task('new')]);
    await second;
    gates[0]!.resolve([task('old')]);
    await first;
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['new']);
  });

  it('a first load still pending holds no loading once a newer refresh has answered: that load can change nothing', async () => {
    const { gates, list } = gated();
    const s = new TasksStore({ list }, () => undefined);
    const first = s.load();
    await tick();
    const again = s.refresh();
    gates[1]!.resolve([task('x')]);
    await again;
    expect(s.state).toMatchObject({ loading: false, answersFilter: true });
    gates[0]!.resolve([task('old')]);
    await first;
    expect(s.state.loading).toBe(false);
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['x']);
  });

  it('a first load still pending keeps the list loading after a newer refresh failed', async () => {
    const { gates, list } = gated();
    const s = new TasksStore({ list }, () => undefined);
    const first = s.load();
    await tick();
    const again = s.refresh();
    gates[1]!.reject(new InitiativesError(500, 'down'));
    await again;
    expect(s.state).toMatchObject({ loading: true, answersFilter: false, error: 'down' });
    gates[0]!.resolve([task('x')]);
    await first;
    expect(s.state).toMatchObject({ loading: false, answersFilter: true });
  });

  it('refreshes that keep overlapping do not hold the skeleton once the first load has landed', async () => {
    const { gates, list } = gated();
    const s = new TasksStore({ list }, () => undefined);
    const first = s.load();
    await tick();
    const r1 = s.refresh();
    gates[0]!.resolve([task('a')]);
    await first;
    expect(s.state.loading).toBe(false);
    const r2 = s.refresh();
    gates[1]!.resolve([task('b')]);
    await r1;
    expect(s.state).toMatchObject({ loading: false });
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['b']);
    gates[2]!.resolve([task('c')]);
    await r2;
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['c']);
  });
});

describe('showsSkeleton', () => {
  it('draws the skeleton while a load is out and no row is drawn', () => {
    expect(showsSkeleton(true, 0)).toBe(true);
  });
  it('keeps the rows drawn while a load is out once there is one', () => {
    expect(showsSkeleton(true, 1)).toBe(false);
    expect(showsSkeleton(true, 3)).toBe(false);
  });
  it('never draws it once the load landed', () => {
    expect(showsSkeleton(false, 0)).toBe(false);
    expect(showsSkeleton(false, 2)).toBe(false);
  });
});

describe('affectsTasks', () => {
  it('is true for an event that names a task and for an initiative event, false for the rest', () => {
    expect(affectsTasks({ type: 'task_done', task: 'aa-1' })).toBe(true);
    expect(affectsTasks({ type: 'ask_raised', task: 'aa-1' })).toBe(true);
    expect(affectsTasks({ type: 'initiative_closed' })).toBe(true);
    expect(affectsTasks({ type: 'note_posted' })).toBe(false);
    expect(affectsTasks({ type: 'key_created' })).toBe(false);
  });

  it('is false for a note, a milestone and a recorded check, which change no row; true for a lease start', () => {
    expect(affectsTasks({ type: 'note_added', task: 'aa-1' })).toBe(false);
    expect(affectsTasks({ type: 'milestone', task: 'aa-1' })).toBe(false);
    expect(affectsTasks({ type: 'check_recorded', task: 'aa-1' })).toBe(false);
    expect(affectsTasks({ type: 'lease_started', task: 'aa-1' })).toBe(true);
  });
});

class FakeStream implements StreamSource {
  readyState = 1;
  onopen: ((e: unknown) => void) | null = null;
  onerror: ((e: unknown) => void) | null = null;
  private listeners = new Map<string, (e: { data: string }) => void>();
  addEventListener(type: string, listener: (e: { data: string }) => void): void {
    this.listeners.set(type, listener);
  }
  close(): void {}
  send(type: string, data: unknown): void {
    this.listeners.get(type)?.({ data: JSON.stringify(data) });
  }
}

describe('watchTasks on a live stream', () => {
  afterEach(() => vi.useRealTimers());

  const event = (type: string) => ({ id: 'X' + type, ref: 'E1', at: '', type, actor: 'a', principal: 'p', task: 'aa-1', summary: '', data: {} });

  // The Tasks view's own wiring: a real Live on a fake stream, a real TasksStore reading through TasksApi; every list call counted.
  function rig() {
    vi.useFakeTimers();
    const stream = new FakeStream();
    const env: LiveEnv = { open: () => stream, setTimer: (fn, ms) => setTimeout(fn, ms), clearTimer: (h) => clearTimeout(h as ReturnType<typeof setTimeout>) };
    const live = new Live('/api/v1/stream', env);
    live.start();
    const six = Array.from({ length: 600 }, (_, i) => task(`aa-${i + 1}`));
    const { api: a, fetchFn } = api(async () => json({ items: six }));
    const store = new TasksStore(a, () => undefined);
    const stop = watchTasks(live, () => store.refresh());
    return { stream, fetchFn, store, stop };
  }

  for (const type of ['note_added', 'milestone', 'check_recorded']) {
    it(`makes no Tasks refresh for a ${type} on a task`, async () => {
      const { stream, fetchFn } = rig();
      stream.send('board', event(type));
      await vi.advanceTimersByTimeAsync(DEBOUNCE_MS * 2);
      expect(fetchFn).toHaveBeenCalledTimes(0);
    });
  }

  it('makes one Tasks refresh, one list call at limit=1000 for 600 not-closed tasks, for a lease_started', async () => {
    const { stream, fetchFn, store } = rig();
    stream.send('board', event('lease_started'));
    await vi.advanceTimersByTimeAsync(DEBOUNCE_MS * 2);
    expect(fetchFn.mock.calls.map((c) => c[0])).toEqual(['/api/v1/tasks?status=not_closed&limit=1000']);
    expect(store.state.tasks).toHaveLength(600);
  });

  it('counts 0, 0, 0 then 1 refresh for the four events in a row, and none once stopped', async () => {
    const { stream, fetchFn, stop } = rig();
    const calls: number[] = [];
    for (const type of ['note_added', 'milestone', 'check_recorded', 'lease_started']) {
      const before = fetchFn.mock.calls.length;
      stream.send('board', event(type));
      await vi.advanceTimersByTimeAsync(DEBOUNCE_MS * 2);
      calls.push(fetchFn.mock.calls.length - before);
    }
    expect(calls).toEqual([0, 0, 0, 1]);
    stop();
    stream.send('board', event('lease_started'));
    await vi.advanceTimersByTimeAsync(DEBOUNCE_MS * 2);
    expect(fetchFn).toHaveBeenCalledTimes(1);
  });
});

describe('NewTaskStore', () => {
  const initiatives = [{ slug: 'aa' }] as InitiativeListItem[];
  function store(over: Partial<ConstructorParameters<typeof NewTaskStore>[0]> = {}) {
    const seen: NewTaskState[] = [];
    const create = vi.fn(async () => ({ ref: 'aa-7' }) as never);
    const s = new NewTaskStore({ initiatives: async () => initiatives, openTasks: async () => [task('aa-1')], create, ...over }, (st) => seen.push(st));
    return { s, seen, create };
  }

  it('starts loading with nothing to pick from', () => {
    expect(store().s.state).toEqual({ initiatives: [], openTasks: [], loading: true, error: undefined });
  });

  it('loads the open initiatives and the open tasks', async () => {
    const { s } = store();
    await s.load();
    expect(s.state).toMatchObject({ loading: false, error: undefined, initiatives });
    expect(s.state.openTasks.map((t) => t.ref)).toEqual(['aa-1']);
  });

  it('shows why the pickers could not be read', async () => {
    const { s } = store({
      openTasks: async () => {
        throw new InitiativesError(500, 'no tasks');
      },
    });
    await s.load();
    expect(s.state).toMatchObject({ loading: false, error: 'no tasks', initiatives: [], openTasks: [] });
  });

  it('creates the task from the form and gives back its ref', async () => {
    const { s, create } = store();
    const ref = await s.create({ ...emptyNewTask('aa'), title: ' T ' });
    expect(ref).toBe('aa-7');
    expect(create).toHaveBeenCalledWith({ initiative: 'aa', title: 'T', kind: 'work' });
    expect(s.state.error).toBeUndefined();
  });

  it('refuses a form the body cannot be built from without calling the API', async () => {
    const { s, create } = store();
    expect(await s.create({ ...emptyNewTask('aa'), kind: 'watch' })).toBeUndefined();
    expect(create).not.toHaveBeenCalled();
    expect(s.state.error).toContain('Cadence');
  });

  it('keeps the refusal of the server for the form and forgets it when asked', async () => {
    const { s } = store({
      create: async () => {
        throw new InitiativesError(409, 'initiative is closed');
      },
    });
    expect(await s.create(emptyNewTask('aa'))).toBeUndefined();
    expect(s.state.error).toBe('initiative is closed');
    s.clearError();
    expect(s.state.error).toBeUndefined();
  });

  it('clears an earlier refusal when a create works', async () => {
    const { s } = store();
    await s.create({ ...emptyNewTask('aa'), kind: 'watch' });
    expect(s.state.error).toBeDefined();
    await s.create(emptyNewTask('aa'));
    expect(s.state.error).toBeUndefined();
  });
});

describe('openInitiatives', () => {
  it('lists the open initiatives', async () => {
    const list = vi.fn(async () => initiativesOf(['aa']));
    expect(await openInitiatives({ list })()).toEqual(initiativesOf(['aa']));
    expect(list).toHaveBeenCalledWith('open');
  });
});

function initiativesOf(slugs: string[]) {
  return slugs.map((slug) => ({ slug }) as InitiativeListItem);
}

describe('TasksApi task page calls', () => {
  it('reads a task by its encoded ref', async () => {
    const { api: a, fetchFn } = api(async () => json({ ref: 'aa-1' }));
    expect((await a.get('aa-1')).ref).toBe('aa-1');
    expect(fetchFn.mock.calls[0]![0]).toBe('/api/v1/tasks/aa-1');
    expect(fetchFn.mock.calls[0]![1]).toMatchObject({ credentials: 'same-origin', headers: { Accept: 'application/json' } });
    await a.get('a/b');
    expect(fetchFn.mock.calls[1]![0]).toBe('/api/v1/tasks/a%2Fb');
  });

  it('reads every event, following next_after through the pages', async () => {
    const { api: a, fetchFn } = api(async (url) =>
      url.includes('after=') ? json({ items: [{ ref: 'E2' }] }) : json({ items: [{ ref: 'E1' }], next_after: 'E1' }),
    );
    expect((await a.events('aa-1')).map((e) => e.ref)).toEqual(['E1', 'E2']);
    expect(fetchFn.mock.calls.map((c) => c[0])).toEqual(['/api/v1/tasks/aa-1/events?limit=1000', '/api/v1/tasks/aa-1/events?limit=1000&after=E1']);
  });

  it('patches with the JSON body and the CSRF token', async () => {
    const { api: a, fetchFn } = api(async () => json({ ref: 'aa-1' }));
    await a.patch('aa-1', { title: 'N', planned_end: null });
    const [url, init] = fetchFn.mock.calls[0]!;
    expect(url).toBe('/api/v1/tasks/aa-1');
    expect(init).toMatchObject({ method: 'PATCH', credentials: 'same-origin', body: '{"title":"N","planned_end":null}' });
    expect(init!.headers).toMatchObject({ 'Content-Type': 'application/json', 'X-CSRF-Token': 'csrf-1' });
  });

  it('sends If-Match with a patch only when given one', async () => {
    const { api: a, fetchFn } = api(async () => json({ ref: 'aa-1' }));
    await a.patch('aa-1', { title: 'N' });
    await a.patch('aa-1', { title: 'N' }, '"2026-01-02T03:04:05.123Z"');
    await a.patch('aa-1', { title: 'N' }, '*');
    const sent = fetchFn.mock.calls.map((c) => (c[1] as RequestInit).headers as Record<string, string>);
    expect(sent[0]).not.toHaveProperty('If-Match');
    expect(sent[1]).toMatchObject({ 'If-Match': '"2026-01-02T03:04:05.123Z"', 'X-CSRF-Token': 'csrf-1', 'Content-Type': 'application/json' });
    expect(sent[2]).toMatchObject({ 'If-Match': '*' });
  });

  it('posts done and reopen without a body, and close with its resolution', async () => {
    const { api: a, fetchFn } = api(async () => json({ ref: 'aa-1' }));
    await a.done('aa-1');
    await a.reopen('aa-1');
    await a.close('aa-1', 'superseded');
    const calls = fetchFn.mock.calls.map((c) => [c[0], (c[1] as RequestInit).method, (c[1] as RequestInit).body]);
    expect(calls).toEqual([
      ['/api/v1/tasks/aa-1/done', 'POST', undefined],
      ['/api/v1/tasks/aa-1/reopen', 'POST', undefined],
      ['/api/v1/tasks/aa-1/close', 'POST', '{"resolution":"superseded"}'],
    ]);
    expect(fetchFn.mock.calls[0]![1]!.headers).toEqual({ Accept: 'application/json', 'X-CSRF-Token': 'csrf-1' });
    expect(fetchFn.mock.calls[2]![1]!.headers).toMatchObject({ 'Content-Type': 'application/json' });
  });

  it('posts done with force true when asked to force it', async () => {
    const { api: a, fetchFn } = api(async () => json({ ref: 'aa-1' }));
    await a.done('aa-1', true);
    const init = fetchFn.mock.calls[0]![1] as RequestInit;
    expect(fetchFn.mock.calls[0]![0]).toBe('/api/v1/tasks/aa-1/done');
    expect(init).toMatchObject({ method: 'POST', body: '{"force":true}' });
    expect(init.headers).toMatchObject({ 'Content-Type': 'application/json' });
  });

  it('names the failed action when a write is refused without a detail', async () => {
    const { api: a } = api(async () => new Response('', { status: 500 }));
    await expect(a.done('aa-1')).rejects.toMatchObject({ status: 500, message: 'Marking the task done failed (HTTP 500).' });
  });
});

describe('TasksApi dependency, note and lease calls', () => {
  const calls = (fetchFn: { mock: { calls: unknown[][] } }) => fetchFn.mock.calls.map((c) => [c[0], (c[1] as RequestInit).method, (c[1] as RequestInit).body]);

  it('adds and removes a dependency on the encoded refs, without a body', async () => {
    const { api: a, fetchFn } = api(async () => json({ ref: 'aa-1' }));
    await a.addDep('aa-1', 'bb-2');
    await a.removeDep('aa-1', 'b/b');
    expect(calls(fetchFn)).toEqual([
      ['/api/v1/tasks/aa-1/deps/bb-2', 'POST', undefined],
      ['/api/v1/tasks/aa-1/deps/b%2Fb', 'DELETE', undefined],
    ]);
    expect(fetchFn.mock.calls[1]![1]!.headers).toEqual({ Accept: 'application/json', 'X-CSRF-Token': 'csrf-1' });
  });

  it('posts a milestone and a check with their summary', async () => {
    const { api: a, fetchFn } = api(async () => json({ ref: 'aa-1' }));
    await a.milestone('aa-1', 'shipped');
    await a.recordCheck('aa-1', 'green');
    expect(calls(fetchFn)).toEqual([
      ['/api/v1/tasks/aa-1/milestones', 'POST', '{"summary":"shipped"}'],
      ['/api/v1/tasks/aa-1/checks', 'POST', '{"summary":"green"}'],
    ]);
  });

  it('reads the expired leases of a task, following next_after through the pages', async () => {
    const { api: a, fetchFn } = api(async (url) => (url.includes('after=') ? json({ items: [{ ref: 'L2' }] }) : json({ items: [{ ref: 'L1' }], next_after: 'L1' })));
    expect((await a.expiredLeases('aa-1')).map((l) => l.ref)).toEqual(['L1', 'L2']);
    expect(fetchFn.mock.calls.map((c) => c[0])).toEqual([
      '/api/v1/leases?task=aa-1&state=expired&limit=1000',
      '/api/v1/leases?task=aa-1&state=expired&limit=1000&after=L1',
    ]);
  });

  it('reads every live lease of the board, following next_after through the pages', async () => {
    const { api: a, fetchFn } = api(async (url) => (url.includes('after=') ? json({ items: [{ ref: 'L2' }] }) : json({ items: [{ ref: 'L1' }], next_after: 'L1' })));
    expect((await a.liveLeases()).map((l) => l.ref)).toEqual(['L1', 'L2']);
    expect(fetchFn.mock.calls.map((c) => c[0])).toEqual(['/api/v1/leases?state=live&limit=1000', '/api/v1/leases?state=live&limit=1000&after=L1']);
  });

  it('ends a lease with its outcome only when there is one, and acknowledges an expired lease', async () => {
    const { api: a, fetchFn } = api(async () => json({ ref: 'L1' }));
    expect((await a.endLease('L1', 'done')).ref).toBe('L1');
    await a.endLease('L1', '');
    await a.ackLease('L1');
    expect(calls(fetchFn)).toEqual([
      ['/api/v1/leases/L1/end', 'POST', '{"outcome":"done"}'],
      ['/api/v1/leases/L1/end', 'POST', undefined],
      ['/api/v1/leases/L1/ack', 'POST', undefined],
    ]);
  });

  it('reads every ask and every note of a task, following next_after through the pages', async () => {
    const pages = async (url: string) => (url.includes('after=') ? json({ items: [{ ref: 'X2' }] }) : json({ items: [{ ref: 'X1' }], next_after: 'X1' }));
    const { api: a, fetchFn } = api(pages);
    expect((await a.asksOf('aa-1')).map((x) => x.ref)).toEqual(['X1', 'X2']);
    expect((await a.notesOf('aa-1')).map((x) => x.ref)).toEqual(['X1', 'X2']);
    expect(fetchFn.mock.calls.map((c) => c[0])).toEqual([
      '/api/v1/asks?task=aa-1&state=all&limit=1000',
      '/api/v1/asks?task=aa-1&state=all&limit=1000&after=X1',
      '/api/v1/notes?task=aa-1&fields=summary&limit=1000',
      '/api/v1/notes?task=aa-1&fields=summary&limit=1000&after=X1',
    ]);
  });

  it('reads one note, answers and withdraws an ask and posts a note', async () => {
    const { api: a, fetchFn } = api(async () => json({ ref: 'N1', body: 'b' }));
    expect((await a.note('N1')).body).toBe('b');
    await a.answerAsk('A1', { picks: ['yes'], note: 'why' });
    await a.withdrawAsk('A1', 'why');
    await a.withdrawAsk('A1', '');
    await a.postNote({ summary: 's', task: 'aa-1' });
    expect(calls(fetchFn)).toEqual([
      ['/api/v1/notes/N1', undefined, undefined],
      ['/api/v1/asks/A1/answer', 'POST', '{"picks":["yes"],"note":"why"}'],
      ['/api/v1/asks/A1/withdraw', 'POST', '{"reason":"why"}'],
      ['/api/v1/asks/A1/withdraw', 'POST', '{}'],
      ['/api/v1/notes', 'POST', '{"summary":"s","task":"aa-1"}'],
    ]);
  });

  it('names the failed action when an ask or note call is refused without a detail', async () => {
    const { api: a } = api(async () => new Response('', { status: 500 }));
    await expect(a.asksOf('aa-1')).rejects.toMatchObject({ message: 'Reading the asks failed (HTTP 500).' });
    await expect(a.notesOf('aa-1')).rejects.toMatchObject({ message: 'Reading the notes failed (HTTP 500).' });
    await expect(a.note('N1')).rejects.toMatchObject({ message: 'Reading the note failed (HTTP 500).' });
    await expect(a.answerAsk('A1', { picks: [], note: 'x' })).rejects.toMatchObject({ message: 'Answering the ask failed (HTTP 500).' });
    await expect(a.withdrawAsk('A1', '')).rejects.toMatchObject({ message: 'Withdrawing the ask failed (HTTP 500).' });
    await expect(a.postNote({ summary: 's' })).rejects.toMatchObject({ message: 'Posting the note failed (HTTP 500).' });
  });

  it('names the failed action when a lease write is refused without a detail', async () => {
    const { api: a } = api(async () => new Response('', { status: 500 }));
    await expect(a.endLease('L1', '')).rejects.toMatchObject({ message: 'Ending the lease failed (HTTP 500).' });
    await expect(a.ackLease('L1')).rejects.toMatchObject({ message: 'Acknowledging the lease failed (HTTP 500).' });
    await expect(a.addDep('aa-1', 'bb-1')).rejects.toMatchObject({ message: 'Adding the dependency failed (HTTP 500).' });
    await expect(a.removeDep('aa-1', 'bb-1')).rejects.toMatchObject({ message: 'Removing the dependency failed (HTTP 500).' });
    await expect(a.milestone('aa-1', 's')).rejects.toMatchObject({ message: 'Recording the milestone failed (HTTP 500).' });
    await expect(a.recordCheck('aa-1', 's')).rejects.toMatchObject({ message: 'Recording the check failed (HTTP 500).' });
    await expect(a.expiredLeases('aa-1')).rejects.toMatchObject({ message: 'Reading the expired leases failed (HTTP 500).' });
    await expect(a.liveLeases()).rejects.toMatchObject({ message: 'Reading the live leases failed (HTTP 500).' });
  });
});

describe('TasksApi tag calls', () => {
  it('puts one tag on a task with the CSRF token and no body, the tag and the ref encoded', async () => {
    const { api: a, fetchFn } = api(async () => json({ ref: 'aa-1' }));
    await a.addTag('aa-1', 'a:b');
    const [url, init] = fetchFn.mock.calls[0]!;
    expect(url).toBe('/api/v1/tasks/aa-1/tags/a%3Ab');
    expect(init).toMatchObject({ method: 'PUT', credentials: 'same-origin' });
    expect(init!.headers).toMatchObject({ 'X-CSRF-Token': 'csrf-1' });
    expect(init!.body).toBeUndefined();
  });

  it('takes one tag off a task with DELETE', async () => {
    const { api: a, fetchFn } = api(async () => json({ ref: 'aa-1' }));
    await a.removeTag('aa-1', 'urgent');
    expect(fetchFn.mock.calls[0]![0]).toBe('/api/v1/tasks/aa-1/tags/urgent');
    expect(fetchFn.mock.calls[0]![1]).toMatchObject({ method: 'DELETE' });
  });

  it('turns a refused tag change into its problem text', async () => {
    const { api: a } = api(async () => problem(409, { detail: 'task aa-1 is closed' }));
    await expect(a.addTag('aa-1', 'x')).rejects.toThrow(/task aa-1 is closed/);
  });

  it('reads the marks of some refs, whatever their status', async () => {
    const { api: a, fetchFn } = api(async () => json({ items: [{ ref: 'aa-1', tag_marks: [{ tag: 'x', source: 'task' }] }] }));
    expect(await a.marks(['aa-1'])).toEqual({ 'aa-1': [{ tag: 'x', source: 'task' }] });
    expect(fetchFn.mock.calls[0]![0]).toBe('/api/v1/tasks?status=all&limit=100&ref=aa-1');
  });

  it('lists the tags in use from one page of up to 1000 tasks', async () => {
    const { api: a, fetchFn } = api(async () =>
      json({ items: [{ ref: 'aa-1', tag_marks: [{ tag: 'b', source: 'task' }, { tag: 'a', source: 'initiative' }] }, { ref: 'aa-2', tag_marks: [{ tag: 'b', source: 'actor' }] }] }),
    );
    expect(await a.tagsInUse()).toEqual(['a', 'b']);
    expect(fetchFn.mock.calls[0]![0]).toBe('/api/v1/tasks?status=all&limit=1000');
  });
});

describe('TasksStore answersFilter (the rows held were read under the filter now set)', () => {
  const tick = () => new Promise((r) => setTimeout(r, 0));
  const rejecting = () => Promise.reject(new InitiativesError(500, 'down'));

  it('is set by a load that lands and cleared when a filter change starts, whether it lands, is out or fails', async () => {
    let answer: () => Promise<TaskListItem[]> = async () => [task('aa-1')];
    const s = new TasksStore({ list: () => answer() }, () => undefined);
    expect(s.state.answersFilter).toBe(false);
    await s.load();
    expect(s.state.answersFilter).toBe(true);
    let release: (t: TaskListItem[]) => void = () => undefined;
    answer = () => new Promise((resolve) => (release = resolve));
    const changing = s.setFilter({ ...DEFAULT_TASKS_FILTER, status: 'done' });
    await tick();
    expect(s.state).toMatchObject({ answersFilter: false, loading: true });
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['aa-1']);
    release([]);
    await changing;
    expect(s.state).toMatchObject({ answersFilter: true, loading: false, tasks: [] });
    answer = rejecting;
    await s.setFilter({ ...DEFAULT_TASKS_FILTER, status: 'closed' });
    expect(s.state).toMatchObject({ answersFilter: false, loading: false, error: 'down' });
    expect(s.state.tasks).toEqual([]);
  });

  it('a live refresh that fails leaves a list that answers the filter answering it', async () => {
    let answer: () => Promise<TaskListItem[]> = async () => [task('aa-1')];
    const s = new TasksStore({ list: () => answer() }, () => undefined);
    await s.load();
    answer = rejecting;
    await s.refresh();
    expect(s.state).toMatchObject({ answersFilter: true, error: 'down', loading: false });
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['aa-1']);
  });

  it('a live refresh that fails does not make a list read under another filter answer the filter', async () => {
    let answer: () => Promise<TaskListItem[]> = async () => [task('aa-1')];
    const s = new TasksStore({ list: () => answer() }, () => undefined);
    await s.load();
    answer = rejecting;
    await s.setFilter({ ...DEFAULT_TASKS_FILTER, status: 'done' });
    await s.refresh();
    expect(s.state.answersFilter).toBe(false);
  });

  it('a live refresh that lands under the filter now set answers it even when the filter change read is still out', async () => {
    const gates: ((t: TaskListItem[]) => void)[] = [];
    const s = new TasksStore({ list: () => new Promise<TaskListItem[]>((resolve) => gates.push(resolve)) }, () => undefined);
    const first = s.load();
    await tick();
    const again = s.refresh();
    gates[1]!([task('x')]);
    await again;
    expect(s.state).toMatchObject({ answersFilter: true, loading: false });
    gates[0]!([task('old')]);
    await first;
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['x']);
  });

  it('drops a live refresh sent under the previous filter that lands after a filter change began, worked or failed', async () => {
    const gates: { status: string; settle: (t: TaskListItem[] | Error) => void }[] = [];
    const s = new TasksStore(
      { list: (filter) => new Promise<TaskListItem[]>((resolve, reject) => gates.push({ status: filter.status, settle: (t) => (t instanceof Error ? reject(t) : resolve(t)) })) },
      () => undefined,
    );
    const first = s.load();
    gates[0]!.settle([task('aa-1')]);
    await first;
    const stale = s.refresh();
    const changing = s.setFilter({ ...DEFAULT_TASKS_FILTER, status: 'done' });
    await tick();
    expect(gates.map((g) => g.status)).toEqual([DEFAULT_TASKS_FILTER.status, DEFAULT_TASKS_FILTER.status, 'done']);
    gates[1]!.settle([task('stale')]);
    await stale;
    expect(s.state).toMatchObject({ answersFilter: false, loading: true, error: undefined });
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['aa-1']);
    gates[2]!.settle(new InitiativesError(500, 'down'));
    await changing;
    expect(s.state).toMatchObject({ answersFilter: false, loading: false, error: 'down' });
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['aa-1']);
    const failedStale = s.refresh();
    const again = s.setFilter({ ...DEFAULT_TASKS_FILTER, status: 'closed' });
    await tick();
    gates[3]!.settle(new InitiativesError(500, 'late'));
    await failedStale;
    expect(s.state).toMatchObject({ answersFilter: false, loading: true, error: 'down' });
    gates[4]!.settle([task('cc-1')]);
    await again;
    expect(s.state).toMatchObject({ answersFilter: true, loading: false, error: undefined });
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['cc-1']);
  });

  it('drops the read of a filter since replaced that lands before the read of the newer one', async () => {
    const gates: ((t: TaskListItem[]) => void)[] = [];
    const s = new TasksStore({ list: () => new Promise<TaskListItem[]>((resolve) => gates.push(resolve)) }, () => undefined);
    const older = s.setFilter({ ...DEFAULT_TASKS_FILTER, status: 'done' });
    const newer = s.setFilter({ ...DEFAULT_TASKS_FILTER, status: 'closed' });
    await tick();
    gates[0]!([task('done-1')]);
    await older;
    expect(s.state).toMatchObject({ answersFilter: false, loading: true, tasks: [] });
    gates[1]!([task('closed-1')]);
    await newer;
    expect(s.state).toMatchObject({ answersFilter: true, loading: false });
    expect(s.state.tasks.map((t) => t.ref)).toEqual(['closed-1']);
  });

  describe('a failed read never supersedes a successful answer for the current filter', () => {
    const gate = () => {
      const gates: { settle: (t: TaskListItem[] | Error) => void }[] = [];
      const s = new TasksStore(
        { list: () => new Promise<TaskListItem[]>((resolve, reject) => gates.push({ settle: (t) => (t instanceof Error ? reject(t) : resolve(t)) })) },
        () => undefined,
      );
      return { gates, s };
    };
    const refs = (s: TasksStore) => s.state.tasks.map((t) => t.ref);

    it('a quiet refresh that fails first does not discard the filter change read that lands after it: rows publish, controls answer, the error stays', async () => {
      const { gates, s } = gate();
      const first = s.load();
      gates[0]!.settle([task('aa-1')]);
      await first;
      const changing = s.setFilter({ ...DEFAULT_TASKS_FILTER, status: 'done' });
      await tick();
      const quiet = s.refresh();
      await tick();
      gates[2]!.settle(new InitiativesError(500, 'down'));
      await quiet;
      expect(s.state).toMatchObject({ answersFilter: false, loading: true, error: 'down' });
      expect(refs(s)).toEqual(['aa-1']);
      gates[1]!.settle([task('done-1')]);
      await changing;
      expect(s.state).toMatchObject({ answersFilter: true, loading: false, error: 'down' });
      expect(refs(s)).toEqual(['done-1']);
    });

    it('a failed filter change read does not hide the quiet refresh that landed under the same filter, and keeps the failure out of the way', async () => {
      const { gates, s } = gate();
      const changing = s.setFilter({ ...DEFAULT_TASKS_FILTER, status: 'done' });
      await tick();
      const quiet = s.refresh();
      await tick();
      gates[1]!.settle([task('done-2')]);
      await quiet;
      expect(s.state).toMatchObject({ answersFilter: true, loading: false, error: undefined });
      gates[0]!.settle(new InitiativesError(500, 'late'));
      await changing;
      expect(s.state).toMatchObject({ answersFilter: true, loading: false, error: undefined });
      expect(refs(s)).toEqual(['done-2']);
    });

    it('an older success never overwrites a newer one, with a failure between them or not', async () => {
      const { gates, s } = gate();
      const a = s.load();
      const b = s.refresh();
      const c = s.refresh();
      await tick();
      gates[2]!.settle([task('newest')]);
      await c;
      gates[1]!.settle(new InitiativesError(500, 'mid'));
      await b;
      gates[0]!.settle([task('oldest')]);
      await a;
      expect(s.state).toMatchObject({ answersFilter: true, loading: false, error: undefined });
      expect(refs(s)).toEqual(['newest']);
    });

    it('a success newer than the failure clears its error; one older than it leaves the error', async () => {
      const { gates, s } = gate();
      const a = s.load();
      const b = s.refresh();
      const c = s.refresh();
      await tick();
      gates[1]!.settle(new InitiativesError(500, 'mid'));
      await b;
      gates[0]!.settle([task('old')]);
      await a;
      expect(s.state).toMatchObject({ answersFilter: true, error: 'mid' });
      gates[2]!.settle([task('new')]);
      await c;
      expect(s.state).toMatchObject({ answersFilter: true, error: undefined, loading: false });
      expect(refs(s)).toEqual(['new']);
    });

    it('a quiet failure on a current snapshot reports its error and leaves the snapshot answering the filter', async () => {
      const { gates, s } = gate();
      const first = s.load();
      gates[0]!.settle([task('aa-1')]);
      await first;
      const quiet = s.refresh();
      gates[1]!.settle(new InitiativesError(500, 'down'));
      await quiet;
      expect(s.state).toMatchObject({ answersFilter: true, loading: false, error: 'down' });
      expect(refs(s)).toEqual(['aa-1']);
    });
  });
});
