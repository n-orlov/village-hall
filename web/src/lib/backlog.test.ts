import { describe, expect, it } from 'vitest';
import { affectsBacklog, BacklogStore, backlogQuery, chipOf, groupByInitiative, watchBacklog, type BacklogState } from './backlog';
import type { TaskListItem } from './initiatives';
import type { BoardEvent } from './live';

function task(ref: string, extra: Partial<TaskListItem> = {}): TaskListItem {
  const initiative = ref.slice(0, ref.lastIndexOf('-'));
  return {
    id: ref,
    ref,
    initiative,
    seq: 1,
    backlog_rank: 1024,
    title: ref,
    kind: 'work',
    status: 'open',
    live_leases: [],
    attention: [],
    ...extra,
  } as TaskListItem;
}

describe('the groups of a backlog', () => {
  it('follow the server order across two initiatives, each holding its tasks in list order', () => {
    const groups = groupByInitiative([task('bb-1'), task('aa-1'), task('bb-2'), task('aa-2'), task('bb-3')]);
    expect(groups.map((group) => group.initiative)).toEqual(['bb', 'aa']);
    expect(groups[0]!.tasks.map((t) => t.ref)).toEqual(['bb-1', 'bb-2', 'bb-3']);
    expect(groups[1]!.tasks.map((t) => t.ref)).toEqual(['aa-1', 'aa-2']);
  });

  it('are none for no tasks, so an initiative without a task is not drawn', () => {
    expect(groupByInitiative([])).toEqual([]);
    expect(groupByInitiative([task('aa-1')]).map((group) => group.initiative)).toEqual(['aa']);
  });
});

describe('the chip of a tile', () => {
  it('is none for a ready task', () => {
    expect(chipOf(task('aa-1', { ready: true, active: false, blocked: false }))).toBeUndefined();
  });

  it('is active for a live lease alone', () => {
    expect(chipOf(task('aa-1', { active: true }))).toBe('active');
  });

  it('is asking for an open ask alone', () => {
    expect(chipOf(task('aa-1', { attention: [{ reason: 'asking' }] }))).toBe('asking');
  });

  it('is stranded for an unacknowledged expired lease alone', () => {
    expect(chipOf(task('aa-1', { attention: [{ reason: 'stranded' }] }))).toBe('stranded');
  });

  it('is blocked for an open dependency alone', () => {
    expect(chipOf(task('aa-1', { blocked: true }))).toBe('blocked');
  });

  it('is watch for a watch task', () => {
    expect(chipOf(task('aa-1', { kind: 'watch' }))).toBe('watch');
    expect(chipOf(task('aa-1', { kind: 'watch', active: true, blocked: true }))).toBe('watch');
  });

  it('is none for a done reason alone, which is not a reason to be not ready', () => {
    expect(chipOf(task('aa-1', { attention: [{ reason: 'done' }] }))).toBeUndefined();
  });

  it('puts active before asking before stranded before blocked', () => {
    const asking = { reason: 'asking' as const };
    const stranded = { reason: 'stranded' as const };
    expect(chipOf(task('aa-1', { active: true, attention: [asking], blocked: true }))).toBe('active');
    expect(chipOf(task('aa-1', { attention: [asking], blocked: true }))).toBe('asking');
    expect(chipOf(task('aa-1', { attention: [stranded, asking], blocked: true }))).toBe('asking');
    expect(chipOf(task('aa-1', { attention: [stranded], blocked: true }))).toBe('stranded');
  });
});

describe('the backlog read', () => {
  it('asks for the open ready tasks in rank order, a page as large as the API allows', () => {
    const query = backlogQuery();
    expect(query.get('ready')).toBe('true');
    expect(query.get('sort')).toBe('rank');
    expect(query.get('status')).toBe('open');
    expect(query.get('limit')).toBe('1000');
    expect(query.has('kind')).toBe(false);
  });
});

function rig(reads: (() => Promise<TaskListItem[]>)[]) {
  const states: BacklogState[] = [];
  const queries: URLSearchParams[] = [];
  let n = 0;
  const store = new BacklogStore(
    {
      listQuery: (query) => {
        queries.push(query);
        return reads[n++]!();
      },
    },
    (s) => states.push(s),
  );
  return { store, states, queries };
}

describe('BacklogStore', () => {
  it('loads with the skeleton, then holds the tasks it read', async () => {
    const { store, states, queries } = rig([async () => [task('aa-1')]]);
    await store.load();
    expect(states[0]!.loading).toBe(true);
    expect(store.state).toMatchObject({ loading: false, error: undefined });
    expect(store.state.tasks.map((t) => t.ref)).toEqual(['aa-1']);
    expect(queries[0]!.get('sort')).toBe('rank');
  });

  it('refreshes in place: never loading, the task that left goes, and the new one comes', async () => {
    const { store, states } = rig([async () => [task('aa-1'), task('aa-2')], async () => [task('aa-2'), task('aa-3')]]);
    await store.load();
    states.length = 0;
    await store.refresh();
    expect(states.every((s) => !s.loading)).toBe(true);
    expect(store.state.tasks.map((t) => t.ref)).toEqual(['aa-2', 'aa-3']);
  });

  it('keeps the tiles and says why when a refresh fails, and a load that fails shows the error', async () => {
    const { store } = rig([
      async () => [task('aa-1')],
      async () => {
        throw new Error('The server is not reachable.');
      },
      async () => {
        throw new Error('down');
      },
    ]);
    await store.load();
    await store.refresh();
    expect(store.state.tasks.map((t) => t.ref)).toEqual(['aa-1']);
    expect(store.state.error).toBe('The server is not reachable.');
    await store.load();
    expect(store.state).toMatchObject({ loading: false, error: 'down' });
  });

  it('drops an older read that lands after a newer one', async () => {
    let release: (tasks: TaskListItem[]) => void = () => undefined;
    const slow = new Promise<TaskListItem[]>((resolve) => (release = resolve));
    const { store } = rig([() => slow, async () => [task('aa-2')]]);
    const first = store.load();
    await store.refresh();
    release([task('aa-1')]);
    await first;
    expect(store.state.tasks.map((t) => t.ref)).toEqual(['aa-2']);
    expect(store.state.loading).toBe(false);
  });
});

describe('what refreshes the backlog', () => {
  it('is a task, lease, ask or initiative event, not a note, a milestone or a recorded check', () => {
    expect(affectsBacklog({ type: 'lease_started', task: 'aa-1' })).toBe(true);
    expect(affectsBacklog({ type: 'task_created', task: 'aa-1' })).toBe(true);
    expect(affectsBacklog({ type: 'initiative_closed' })).toBe(true);
    expect(affectsBacklog({ type: 'milestone', task: 'aa-1' })).toBe(false);
    expect(affectsBacklog({ type: 'note_added', task: 'aa-1' })).toBe(false);
  });

  it('subscribes the refresh with that predicate and returns the unsubscribe', () => {
    const calls: { matches: (e: BoardEvent) => boolean; refetch: () => unknown }[] = [];
    let unsubscribed = false;
    const stop = watchBacklog(
      {
        subscribe: (matches, refetch) => {
          calls.push({ matches, refetch });
          return () => (unsubscribed = true);
        },
      },
      () => 'refreshed',
    );
    expect(calls).toHaveLength(1);
    expect(calls[0]!.matches({ type: 'task_done', task: 'aa-1' } as BoardEvent)).toBe(true);
    expect(calls[0]!.matches({ type: 'milestone', task: 'aa-1' } as BoardEvent)).toBe(false);
    expect(calls[0]!.refetch()).toBe('refreshed');
    stop();
    expect(unsubscribed).toBe(true);
  });
});
