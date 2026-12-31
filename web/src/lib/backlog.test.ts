import { describe, expect, it, vi } from 'vitest';
import { affectsBacklog, BacklogStore, backlogQuery, chipOf, committedBefore, chipTone, groupByInitiative, initiativeSlugOf, shownInBacklog, watchBacklog, withAdded, type BacklogState, type InitiativeKey } from './backlog';
import { DEFAULT_BACKLOG_VIEW, type BacklogViewState } from './backlogView';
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
    tags: [],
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

describe('the backlog read under the toggles', () => {
  const view = (notReady: boolean, watch: boolean, chips = DEFAULT_BACKLOG_VIEW.chips) => ({ notReady, watch, chips });

  it('Show not ready asks for the open work tasks in rank order with no ready limit', () => {
    const query = backlogQuery(view(true, false));
    expect(query.get('status')).toBe('open');
    expect(query.get('kind')).toBe('work');
    expect(query.get('sort')).toBe('rank');
    expect(query.has('ready')).toBe(false);
  });

  it('Show watch with Show not ready drops the kind=work limit', () => {
    const query = backlogQuery(view(true, true));
    expect(query.get('status')).toBe('open');
    expect(query.get('sort')).toBe('rank');
    expect(query.has('kind')).toBe(false);
    expect(query.has('ready')).toBe(false);
  });

  it('Show watch alone reads the open tasks, as no watch task is ever ready', () => {
    const query = backlogQuery(view(false, true));
    expect(query.has('kind')).toBe(false);
    expect(query.has('ready')).toBe(false);
    expect(query.get('status')).toBe('open');
  });

  it('sends the chips as repeated initiative and tag parameters', () => {
    const query = backlogQuery(view(false, false, { tags: ['a', 'b'], initiatives: ['x'] }));
    expect(query.getAll('tag')).toEqual(['a', 'b']);
    expect(query.getAll('initiative')).toEqual(['x']);
    expect(query.get('ready')).toBe('true');
  });

  it('draws every task the server returned, but with Show watch alone only the ready and the watch ones', () => {
    const held = task('aa-1', { ready: false, active: true });
    const free = task('aa-2', { ready: true });
    const watch = task('aa-3', { kind: 'watch', ready: false });
    expect([held, free, watch].filter((t) => shownInBacklog(t, view(true, true))).map((t) => t.ref)).toEqual(['aa-1', 'aa-2', 'aa-3']);
    expect([held, free, watch].filter((t) => shownInBacklog(t, view(true, false))).map((t) => t.ref)).toEqual(['aa-1', 'aa-2', 'aa-3']);
    expect([held, free, watch].filter((t) => shownInBacklog(t, view(false, true))).map((t) => t.ref)).toEqual(['aa-2', 'aa-3']);
    // With neither toggle the server's ready=true already limited the read.
    expect(shownInBacklog(held, view(false, false))).toBe(true);
  });

  it('has a tone for every chip', () => {
    expect(chipTone('active')).toBe('success');
    expect(chipTone('asking')).toBe('warning');
    expect(chipTone('stranded')).toBe('danger');
    expect(chipTone('blocked')).toBe('neutral');
    expect(chipTone('watch')).toBe('neutral');
  });

  it('the store reads under its view, and navigate reads under another', async () => {
    const queries: URLSearchParams[] = [];
    const store = new BacklogStore(
      { listQuery: async (q) => (queries.push(q), [task('aa-1', { ready: false }), task('aa-2', { ready: true })]) },
      () => undefined,
      view(false, true),
    );
    await store.load();
    expect(store.state.tasks.map((t) => t.ref)).toEqual(['aa-2']);
    await store.navigate(view(true, true));
    expect(store.view.notReady).toBe(true);
    expect(store.state.tasks.map((t) => t.ref)).toEqual(['aa-1', 'aa-2']);
    expect(queries).toHaveLength(2);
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

describe('a task just created', () => {
  const under = (chips: { tags: string[]; initiatives: string[] }, flags: Partial<BacklogViewState> = {}): BacklogViewState => ({ ...DEFAULT_BACKLOG_VIEW, ...flags, chips });
  const none = under({ tags: [], initiatives: [] });
  const refs = (tasks: TaskListItem[]) => tasks.map((t) => t.ref);

  it('goes to the bottom of its initiative group, whatever follows it', () => {
    const list = [task('aa-1'), task('aa-2'), task('bb-1')];
    expect(refs(withAdded(list, task('aa-3'), none))).toEqual(['aa-1', 'aa-2', 'aa-3', 'bb-1']);
    expect(refs(withAdded(list, task('bb-2'), none))).toEqual(['aa-1', 'aa-2', 'bb-1', 'bb-2']);
  });

  it('goes to the end when its initiative has no group, and to an empty list', () => {
    expect(refs(withAdded([task('aa-1')], task('cc-1'), none))).toEqual(['aa-1', 'cc-1']);
    expect(refs(withAdded([], task('cc-1'), none))).toEqual(['cc-1']);
  });

  it('is not added twice when the stream already brought it, and the list given is not changed', () => {
    const list = [task('aa-1'), task('aa-2')];
    const out = withAdded(list, task('aa-2'), none);
    expect(refs(out)).toEqual(['aa-1', 'aa-2']);
    expect(out).not.toBe(list);
    withAdded(list, task('aa-3'), none);
    expect(list).toHaveLength(2);
  });

  it('stays out when the chips leave it out: another initiative, or a tag it lacks', () => {
    const list = [task('aa-1')];
    expect(refs(withAdded(list, task('bb-1'), under({ tags: [], initiatives: ['aa'] })))).toEqual(['aa-1']);
    expect(refs(withAdded(list, task('aa-2'), under({ tags: [], initiatives: ['aa'] })))).toEqual(['aa-1', 'aa-2']);
    expect(refs(withAdded(list, task('aa-2'), under({ tags: ['x'], initiatives: [] })))).toEqual(['aa-1']);
    expect(refs(withAdded(list, task('aa-2', { tags: ['x', 'y'] }), under({ tags: ['x', 'y'], initiatives: [] })))).toEqual(['aa-1', 'aa-2']);
    expect(refs(withAdded(list, task('aa-2', { tags: ['x'] }), under({ tags: ['x', 'y'], initiatives: [] })))).toEqual(['aa-1']);
  });

  it('is put in the store at the bottom of its group, under the chips the store reads under', async () => {
    const states: BacklogState[] = [];
    const store = new BacklogStore({ listQuery: async () => [task('aa-1'), task('bb-1')] }, (s) => states.push(s), { ...DEFAULT_BACKLOG_VIEW, chips: { tags: [], initiatives: ['aa'] } });
    await store.load();
    store.add(task('aa-2'));
    store.add(task('bb-2'));
    expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-2', 'bb-1']);
    expect(store.state.loading).toBe(false);
  });

  it('is drawn from the create response only while the stream is down: live leaves it to the stream refresh', async () => {
    const store = new BacklogStore({ listQuery: async () => [task('aa-1')] }, () => undefined);
    await store.load();
    store.created(task('aa-2'), 'live');
    expect(refs(store.state.tasks)).toEqual(['aa-1']);
    store.created(task('aa-3'), 'reconnecting');
    expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-3']);
    store.created(task('aa-4'), 'offline');
    expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-3', 'aa-4']);
  });

  it('created while the first load is out survives that older list landing, and stays after the skeleton', async () => {
    let release: (tasks: TaskListItem[]) => void = () => undefined;
    const store = new BacklogStore({ listQuery: () => new Promise<TaskListItem[]>((resolve) => (release = resolve)) }, () => undefined);
    const loading = store.load();
    store.created(task('aa-2'), 'reconnecting');
    expect(store.state.loading).toBe(true);
    release([task('aa-1'), task('bb-1')]);
    await loading;
    expect(store.state.loading).toBe(false);
    expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-2', 'bb-1']);
  });

  it('is replaced by the first read begun after it: that read is the server list, with the task once or without it', async () => {
    let next: TaskListItem[] = [task('aa-1')];
    const store = new BacklogStore({ listQuery: async () => next }, () => undefined);
    await store.load();
    store.created(task('aa-2'), 'offline');
    next = [task('aa-1'), task('aa-2')];
    await store.refresh();
    expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-2']);
    // Gone from the server (deleted, or no longer ready): the next read does not bring it back.
    next = [task('aa-1')];
    await store.refresh();
    expect(refs(store.state.tasks)).toEqual(['aa-1']);
  });

  it('keeps a task created after a read began when that read lands, while the newer read began after the create drops it', async () => {
    const releases: ((tasks: TaskListItem[]) => void)[] = [];
    const store = new BacklogStore({ listQuery: () => new Promise<TaskListItem[]>((resolve) => releases.push(resolve)) }, () => undefined);
    const first = store.load();
    store.created(task('aa-2'), 'offline');
    const second = store.refresh();
    // The newer read lands first, without the task (deleted behind the page): the older one landing late changes nothing.
    releases[1]!([task('aa-1')]);
    await second;
    expect(refs(store.state.tasks)).toEqual(['aa-1']);
    releases[0]!([task('aa-1'), task('bb-1')]);
    await first;
    expect(refs(store.state.tasks)).toEqual(['aa-1']);
  });

  it('a failed read keeps the task the create response put in', async () => {
    let fail = false;
    const store = new BacklogStore({ listQuery: async () => { if (fail) throw new Error('down'); return [task('aa-1')]; } }, () => undefined);
    await store.load();
    store.created(task('aa-2'), 'offline');
    fail = true;
    await store.refresh();
    expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-2']);
    expect(store.state.error).toBe('down');
  });
});

describe('moving a tile', () => {
  const list = [task('aa-1'), task('aa-2'), task('bb-1'), task('aa-3')];
  const refs = (tasks: TaskListItem[]) => tasks.map((t) => t.ref);

  it('shows the new order at once, sends one request, and returns no message when it goes through', async () => {
    const sent: unknown[] = [];
    const store = new BacklogStore({ listQuery: async () => list }, () => undefined);
    await store.load();
    const pending = store.move('aa-3', 0, async (request) => void sent.push(request));
    expect(refs(store.state.tasks)).toEqual(['aa-3', 'aa-1', 'bb-1', 'aa-2']);
    expect(await pending).toBeUndefined();
    expect(sent).toEqual([{ ref: 'aa-3', body: { top: true } }]);
  });

  it('puts the exact prior order back and returns the message when the request fails', async () => {
    const store = new BacklogStore({ listQuery: async () => list }, () => undefined);
    await store.load();
    const message = await store.move('aa-1', 2, async () => {
      throw new Error('That task is done');
    });
    expect(message).toBe('That task is done');
    expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-2', 'bb-1', 'aa-3']);
  });

  describe('when the request fails after other tiles changed', () => {
    const ranked = (ref: string, rank: number, extra: Partial<TaskListItem> = {}) => task(ref, { backlog_rank: rank, ...extra });
    const base = [ranked('aa-1', 1024), ranked('aa-2', 2048), ranked('bb-1', 1024), ranked('aa-3', 3072)];
    const failing = async () => {
      throw new Error('conflict');
    };

    /**
     * The server's backlog read: the first read (the load) answers `first` at once; each later read (the one a refusal or overlapping
     * answers make once no move is out) is held in `later` until a test answers it with the order the server holds.
     */
    function server(first: TaskListItem[]) {
      const later: ((tasks: TaskListItem[]) => void)[] = [];
      let reads = 0;
      const listQuery = () => (reads++ === 0 ? Promise.resolve(first) : new Promise<TaskListItem[]>((answer) => later.push(answer)));
      return { later, listQuery };
    }

    it('keeps a create drawn while the move was out, and restores the moved group to its prior relative order', async () => {
      const srv = server(base);
      const store = new BacklogStore(srv, () => undefined);
      await store.load();
      let fail: (e: Error) => void = () => undefined;
      const pending = store.move('aa-1', 2, () => new Promise<void>((_, reject) => (fail = reject)));
      store.add(ranked('aa-4', 4096));
      store.add(ranked('bb-2', 2048));
      expect(refs(store.state.tasks)).toEqual(['aa-2', 'aa-3', 'bb-1', 'bb-2', 'aa-1', 'aa-4']);
      fail(new Error('conflict'));
      expect(await pending).toBe('conflict');
      expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-2', 'bb-1', 'bb-2', 'aa-3', 'aa-4']);
      expect(srv.later).toHaveLength(1);
    });

    it('keeps a create that opened a new group, in creation order, and one drawn in the moved group in rank order', async () => {
      const store = new BacklogStore(server(base), () => undefined);
      store.setCatalog([{ id: '1', slug: 'cc' }, { id: '2', slug: 'aa' }, { id: '3', slug: 'bb' }]);
      await store.load();
      let fail: (e: Error) => void = () => undefined;
      const pending = store.move('aa-3', 0, () => new Promise<void>((_, reject) => (fail = reject)));
      store.add(ranked('cc-1', 1024));
      store.add(ranked('aa-5', 5120));
      store.add(ranked('aa-4', 4096));
      fail(new Error('x'));
      await pending;
      expect(refs(store.state.tasks)).toEqual(['cc-1', 'aa-1', 'aa-2', 'bb-1', 'aa-3', 'aa-4', 'aa-5']);
    });

    it('leaves another group\'s own optimistic move in place when this one is refused', async () => {
      const wide = [...base, ranked('bb-2', 2048), ranked('bb-3', 3072)];
      const store = new BacklogStore(server(wide), () => undefined);
      await store.load();
      let fail: (e: Error) => void = () => undefined;
      const first = store.move('aa-1', 2, () => new Promise<void>((_, reject) => (fail = reject)));
      const second = store.move('bb-3', 0, async () => undefined);
      expect(await second).toBeUndefined();
      fail(new Error('x'));
      await first;
      expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-2', 'bb-3', 'aa-3', 'bb-1', 'bb-2']);
    });

    /** A send held open: `answer` resolves it with the task after the move, `refuse` rejects it. */
    function held() {
      const sends: { answer: (task?: unknown) => void; refuse: (e: Error) => void }[] = [];
      const send = () =>
        new Promise<unknown>((answer, refuse) => {
          sends.push({ answer, refuse });
        });
      return { sends, send };
    }

    // The order the server reads under sort=rank after both moves were refused: the old tasks and the creates by stored rank.
    const groupsOf = (tasks: TaskListItem[]) => groupByInitiative(tasks).map((g) => [g.initiative, refs(g.tasks)]);

    it('puts back the prior order of the moved group when two moves of it were out and both are refused, first answer first', async () => {
      const five = [ranked('aa-1', 1024), ranked('aa-2', 2048), ranked('aa-3', 3072), ranked('bb-1', 1024)];
      const store = new BacklogStore(server(five), () => undefined);
      store.setCatalog([{ id: '1', slug: 'cc' }, { id: '2', slug: 'aa' }, { id: '3', slug: 'bb' }]);
      await store.load();
      const { sends, send } = held();
      const first = store.move('aa-1', 2, send);
      const second = store.move('aa-2', 2, send);
      expect(refs(store.state.tasks)).toEqual(['aa-3', 'aa-1', 'aa-2', 'bb-1']);
      store.add(ranked('aa-4', 4096));
      store.add(ranked('cc-1', 1024));
      store.add(ranked('aa-5', 5120));
      sends[0]!.refuse(new Error('first'));
      expect(await first).toBe('first');
      // Only the second is out: it is drawn on the order the server holds, so aa-1 is back before aa-3.
      expect(groupsOf(store.state.tasks)).toEqual([
        ['cc', ['cc-1']],
        ['aa', ['aa-1', 'aa-3', 'aa-4', 'aa-5', 'aa-2']],
        ['bb', ['bb-1']],
      ]);
      sends[1]!.refuse(new Error('second'));
      expect(await second).toBe('second');
      expect(groupsOf(store.state.tasks)).toEqual([
        ['cc', ['cc-1']],
        ['aa', ['aa-1', 'aa-2', 'aa-3', 'aa-4', 'aa-5']],
        ['bb', ['bb-1']],
      ]);
    });

    it('puts back the prior order when the later of two moves of one group is refused first, then the earlier', async () => {
      const store = new BacklogStore(server([ranked('aa-1', 1024), ranked('aa-2', 2048), ranked('aa-3', 3072)]), () => undefined);
      await store.load();
      const { sends, send } = held();
      const first = store.move('aa-3', 0, send);
      const second = store.move('aa-2', 0, send);
      store.add(ranked('aa-4', 4096));
      sends[1]!.refuse(new Error('x'));
      await second;
      expect(refs(store.state.tasks)).toEqual(['aa-3', 'aa-1', 'aa-2', 'aa-4']);
      sends[0]!.refuse(new Error('x'));
      await first;
      expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-2', 'aa-3', 'aa-4']);
    });

    it('keeps the later move of the group that went through when the earlier one is refused, as the server applied it', async () => {
      const store = new BacklogStore(server([ranked('aa-1', 1024), ranked('aa-2', 2048), ranked('aa-3', 3072), ranked('aa-4', 4096)]), () => undefined);
      await store.load();
      const { sends, send } = held();
      const first = store.move('aa-1', 3, send);
      const second = store.move('aa-3', 0, send);
      expect(refs(store.state.tasks)).toEqual(['aa-3', 'aa-2', 'aa-4', 'aa-1']);
      sends[1]!.answer({ backlog_rank: 512 });
      expect(await second).toBeUndefined();
      sends[0]!.refuse(new Error('x'));
      expect(await first).toBe('x');
      expect(refs(store.state.tasks)).toEqual(['aa-3', 'aa-1', 'aa-2', 'aa-4']);
      expect(store.state.tasks[0]!.backlog_rank).toBe(512);
    });

    it('draws three moves of one group again without the refused middle one, the other two kept in the order sent', async () => {
      const store = new BacklogStore(server([ranked('aa-1', 1024), ranked('aa-2', 2048), ranked('aa-3', 3072), ranked('aa-4', 4096)]), () => undefined);
      await store.load();
      const { sends, send } = held();
      const moves = [store.move('aa-4', 0, send), store.move('aa-1', 3, send), store.move('aa-2', 0, send)];
      expect(refs(store.state.tasks)).toEqual(['aa-2', 'aa-4', 'aa-3', 'aa-1']);
      sends[1]!.refuse(new Error('x'));
      await moves[1];
      expect(refs(store.state.tasks)).toEqual(['aa-2', 'aa-4', 'aa-1', 'aa-3']);
      sends[0]!.answer();
      sends[2]!.answer();
      await Promise.all(moves);
      expect(refs(store.state.tasks)).toEqual(['aa-2', 'aa-4', 'aa-1', 'aa-3']);
    });

    it('does not compare a create drawn while a move was out with the ranks held once the move goes through, and reads the server order', async () => {
      for (const [created, moved, serverOrder] of [
        // Created before the move committed: the move to the bottom ranked the task after it.
        [4096, 5120, ['aa-2', 'aa-3', 'aa-4', 'aa-1']],
        // Created after it: the create is last.
        [5120, 4096, ['aa-2', 'aa-3', 'aa-1', 'aa-4']],
        // The move renumbered the group: every rank is now on another scale, so the create's rank says nothing about the ranks held.
        [200, 300, ['aa-2', 'aa-3', 'aa-4', 'aa-1']],
      ] as const) {
        const srv = server([ranked('aa-1', 1024), ranked('aa-2', 2048), ranked('aa-3', 3072)]);
        const store = new BacklogStore(srv, () => undefined);
        await store.load();
        const { sends, send } = held();
        const pending = store.move('aa-1', 2, send);
        store.add(ranked('aa-4', created));
        sends[0]!.answer({ backlog_rank: moved });
        await pending;
        // Placed last in its group, whatever its rank says against the held (possibly renumbered) ranks.
        expect(refs(store.state.tasks)).toEqual(['aa-2', 'aa-3', 'aa-1', 'aa-4']);
        expect(srv.later).toHaveLength(1);
        srv.later[0]!(serverOrder.map((ref, i) => ranked(ref, (i + 1) * 100)));
        await vi.waitFor(() => expect(refs(store.state.tasks)).toEqual(serverOrder));
      }
    });

    it('puts a create last in its group and reads the server order when one comes after a move went through, then compares by rank again once a read landed', async () => {
      const srv = server([ranked('aa-1', 1024), ranked('aa-2', 2048), ranked('aa-3', 3072)]);
      const store = new BacklogStore(srv, () => undefined);
      await store.load();
      expect(await store.move('aa-1', 2, async () => ({ backlog_rank: 4096 }))).toBeUndefined();
      expect(srv.later).toHaveLength(0);
      store.add(ranked('aa-4', 50));
      expect(refs(store.state.tasks)).toEqual(['aa-2', 'aa-3', 'aa-1', 'aa-4']);
      expect(srv.later).toHaveLength(1);
      srv.later[0]!([ranked('aa-4', 50), ranked('aa-2', 100), ranked('aa-3', 200), ranked('aa-1', 300)]);
      await vi.waitFor(() => expect(refs(store.state.tasks)).toEqual(['aa-4', 'aa-2', 'aa-3', 'aa-1']));
      store.add(ranked('aa-5', 400));
      expect(refs(store.state.tasks)).toEqual(['aa-4', 'aa-2', 'aa-3', 'aa-1', 'aa-5']);
      expect(srv.later).toHaveLength(1);
    });

    it('leaves out a create the filter does not show while a move is out, and after it is refused', async () => {
      const store = new BacklogStore({ listQuery: async () => [ranked('aa-1', 1024), ranked('aa-2', 2048)] }, () => undefined);
      await store.load();
      const { sends, send } = held();
      const pending = store.move('aa-2', 0, send);
      store.add(ranked('aa-3', 3072, { kind: 'watch' }));
      store.add(ranked('aa-4', 4096, { ready: false }));
      expect(refs(store.state.tasks)).toEqual(['aa-2', 'aa-1']);
      sends[0]!.refuse(new Error('x'));
      await pending;
      expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-2']);
    });

    describe('when the answers come in another order than the server committed the moves', () => {
      const at = (ms: number) => new Date(Date.UTC(2026, 0, 2, 3, 4, 5, ms)).toISOString();
      const four = () => [ranked('aa-1', 1024, { updated_at: at(0) }), ranked('aa-2', 2048), ranked('aa-3', 3072), ranked('bb-1', 1024)];

      it('keeps the later commit of one task when its answer comes first, then puts the order back and reads the server after a refusal', async () => {
        // The finding's case: aa-3 to top is out and refused last; aa-1 to bottom commits, then aa-1 to top, answered top first.
        const srv = server(four());
        const store = new BacklogStore(srv, () => undefined);
        await store.load();
        const { sends, send } = held();
        const refused = store.move('aa-3', 0, send);
        const bottom = store.move('aa-1', 2, send);
        const top = store.move('aa-1', 0, send);
        expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-3', 'aa-2', 'bb-1']);
        store.add(ranked('aa-4', 4096));
        store.add(ranked('aa-5', 5120));
        sends[2]!.answer({ backlog_rank: 0, updated_at: at(2) });
        sends[1]!.answer({ backlog_rank: 6144, updated_at: at(1) });
        await Promise.all([top, bottom]);
        sends[0]!.refuse(new Error('conflict'));
        expect(await refused).toBe('conflict');
        expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-2', 'aa-3', 'aa-4', 'aa-5', 'bb-1']);
        expect(store.state.tasks[0]!.backlog_rank).toBe(0);
        // The read made once no move is out is the order the server holds, and it is what is shown.
        expect(srv.later).toHaveLength(1);
        const truth = [ranked('aa-1', 0), ranked('aa-2', 2048), ranked('aa-3', 3072), ranked('aa-4', 4096), ranked('aa-5', 5120), ranked('bb-1', 1024)];
        srv.later[0]!(truth);
        await vi.waitFor(() => expect(refs(store.state.tasks)).toEqual(refs(truth)));
      });

      it('draws the later commit of one task when both of its moves go through and the earlier commit is answered last', async () => {
        const srv = server(four());
        const store = new BacklogStore(srv, () => undefined);
        await store.load();
        const { sends, send } = held();
        const moves = [store.move('aa-1', 2, send), store.move('aa-1', 0, send)];
        sends[1]!.answer({ backlog_rank: 0, updated_at: at(2) });
        sends[0]!.answer({ backlog_rank: 4096, updated_at: at(1) });
        await Promise.all(moves);
        expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-2', 'aa-3', 'bb-1']);
        expect(srv.later).toHaveLength(1);
      });

      it('reads the server once both are done when two tiles of one group were moved and answered in reverse, and shows that read', async () => {
        const srv = server(four());
        const store = new BacklogStore(srv, () => undefined);
        await store.load();
        const { sends, send } = held();
        const moves = [store.move('aa-3', 0, send), store.move('aa-2', 0, send)];
        expect(refs(store.state.tasks)).toEqual(['aa-2', 'aa-3', 'aa-1', 'bb-1']);
        sends[1]!.answer({ backlog_rank: -1024, updated_at: at(4) });
        sends[0]!.answer({ backlog_rank: 0, updated_at: at(3) });
        await Promise.all(moves);
        expect(srv.later).toHaveLength(1);
        // A create filed while that read is out is kept beside it, by its stored rank.
        store.add(ranked('aa-4', 4096));
        const truth = [ranked('aa-2', -1024), ranked('aa-3', 0), ranked('aa-1', 1024), ranked('bb-1', 1024)];
        srv.later[0]!(truth);
        await vi.waitFor(() => expect(refs(store.state.tasks)).toEqual(['aa-2', 'aa-3', 'aa-1', 'aa-4', 'bb-1']));
      });

      it('reads nothing more after a lone move that goes through', async () => {
        const srv = server(four());
        const store = new BacklogStore(srv, () => undefined);
        await store.load();
        expect(await store.move('aa-1', 2, async () => ({ backlog_rank: 4096, updated_at: at(1) }))).toBeUndefined();
        expect(refs(store.state.tasks)).toEqual(['aa-2', 'aa-3', 'aa-1', 'bb-1']);
        expect(srv.later).toHaveLength(0);
      });

      it('reads the server after a lone refusal too, and a refusal then shows what that read says', async () => {
        const srv = server(four());
        const store = new BacklogStore(srv, () => undefined);
        await store.load();
        expect(await store.move('aa-1', 2, failing)).toBe('conflict');
        expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-2', 'aa-3', 'bb-1']);
        expect(srv.later).toHaveLength(1);
        srv.later[0]!([ranked('aa-2', 2048), ranked('aa-3', 3072), ranked('bb-1', 1024)]);
        await vi.waitFor(() => expect(refs(store.state.tasks)).toEqual(['aa-2', 'aa-3', 'bb-1']));
      });

      it('compares answer times as instants: earlier is before, the same or later is not, and an unreadable time never is', () => {
        expect(committedBefore('2026-01-02T03:04:05.1Z', '2026-01-02T03:04:05.101Z')).toBe(true);
        expect(committedBefore('2026-01-02T03:04:05.101Z', '2026-01-02T03:04:05.1Z')).toBe(false);
        expect(committedBefore('2026-01-02T03:04:05.1Z', '2026-01-02T03:04:05.100Z')).toBe(false);
        expect(committedBefore(undefined, '2026-01-02T03:04:05Z')).toBe(false);
        expect(committedBefore('2026-01-02T03:04:05Z', undefined)).toBe(false);
      });
    });

    it('is the exact prior order when nothing else changed', async () => {
      const store = new BacklogStore({ listQuery: async () => base }, () => undefined);
      await store.load();
      await store.move('aa-1', 2, failing);
      expect(refs(store.state.tasks)).toEqual(['aa-1', 'aa-2', 'bb-1', 'aa-3']);
    });
  });

  it('sends nothing for a move that changes nothing', async () => {
    const sent: unknown[] = [];
    const store = new BacklogStore({ listQuery: async () => list }, () => undefined);
    await store.load();
    expect(await store.move('bb-1', 0, async (request) => void sent.push(request))).toBeUndefined();
    expect(await store.move('zz-1', 0, async (request) => void sent.push(request))).toBeUndefined();
    expect(sent).toEqual([]);
  });

  it('sets aside a read that began before the move and reads again once the move is done', async () => {
    let reads = 0;
    const releases: (() => void)[] = [];
    const store = new BacklogStore(
      {
        listQuery: () => {
          reads += 1;
          const answer = list.slice();
          return new Promise<TaskListItem[]>((resolve) => releases.push(() => resolve(answer)));
        },
      },
      () => undefined,
    );
    const first = store.load();
    releases[0]!();
    await first;
    const stale = store.refresh(); // begun before the move: it holds the order from before it
    let release: () => void = () => undefined;
    const pending = store.move('aa-3', 0, () => new Promise<void>((resolve) => (release = resolve)));
    releases[1]!();
    await stale;
    expect(refs(store.state.tasks)).toEqual(['aa-3', 'aa-1', 'bb-1', 'aa-2']);
    release();
    await pending;
    expect(reads).toBe(3); // the set-aside read is made again
    releases[2]!();
    await Promise.resolve();
  });
});

describe('a drag in progress', () => {
  const list = [task('aa-1'), task('aa-2'), task('aa-3')];
  const refs = (tasks: TaskListItem[]) => tasks.map((t) => t.ref);

  function store(reads: { count: number; answer: TaskListItem[] }) {
    return new BacklogStore(
      {
        listQuery: async () => {
          reads.count += 1;
          return reads.answer.slice();
        },
      },
      () => undefined,
    );
  }

  it('holds a refresh that arrives mid-drag, and applies it when the drag ends', async () => {
    const reads = { count: 0, answer: list };
    const backlog = store(reads);
    await backlog.load();
    backlog.hold(true);
    reads.answer = [task('aa-3'), task('aa-1')]; // changed elsewhere: aa-2 is done, aa-3 moved to the top
    await backlog.refresh();
    expect(reads.count).toBe(1); // nothing was read
    expect(refs(backlog.state.tasks)).toEqual(['aa-1', 'aa-2', 'aa-3']); // the tiles under the pointer did not change
    backlog.hold(false);
    await vi.waitFor(() => expect(refs(backlog.state.tasks)).toEqual(['aa-3', 'aa-1']));
    expect(reads.count).toBe(2);
  });

  it('holds a refresh that arrives while a batch runs and reads once, whatever came, when it settles', async () => {
    const reads = { count: 0, answer: list };
    const backlog = store(reads);
    await backlog.load();
    void backlog.holdBatch(true);
    reads.answer = [task('aa-3'), task('aa-1')];
    await backlog.refresh();
    await backlog.refresh();
    expect(reads.count).toBe(1); // nothing was read
    expect(refs(backlog.state.tasks)).toEqual(['aa-1', 'aa-2', 'aa-3']);
    await backlog.holdBatch(false);
    expect(reads.count).toBe(2); // one read for both refreshes
    expect(refs(backlog.state.tasks)).toEqual(['aa-3', 'aa-1']);
  });

  it('reads once when a batch settles with nothing held, and not at all while it runs', async () => {
    const reads = { count: 0, answer: list };
    const backlog = store(reads);
    await backlog.load();
    await backlog.holdBatch(true);
    expect(reads.count).toBe(1);
    reads.answer = [task('aa-2')];
    await backlog.holdBatch(false);
    expect(reads.count).toBe(2);
    expect(refs(backlog.state.tasks)).toEqual(['aa-2']);
  });

  it('keeps a drag end from reading while a batch runs, and leaves the read to a batch that settles under a drag', async () => {
    const reads = { count: 0, answer: list };
    const backlog = store(reads);
    await backlog.load();
    void backlog.holdBatch(true);
    backlog.hold(true);
    await backlog.refresh();
    backlog.hold(false); // the batch is still running
    expect(reads.count).toBe(1);
    backlog.hold(true);
    await backlog.holdBatch(false); // the drag is still going
    expect(reads.count).toBe(1);
    backlog.hold(false);
    await vi.waitFor(() => expect(reads.count).toBe(2));
  });

  it('draws a whole block at once with showBlock, holds the reads while the batch runs and reads once when it settles', async () => {
    const reads = { count: 0, answer: list };
    const backlog = store(reads);
    await backlog.load();
    void backlog.holdBatch(true);
    backlog.showBlock((tasks) => [tasks[2]!, tasks[0]!, tasks[1]!]);
    expect(refs(backlog.state.tasks)).toEqual(['aa-3', 'aa-1', 'aa-2']);
    await backlog.refresh();
    expect(reads.count).toBe(1);
    expect(refs(backlog.state.tasks)).toEqual(['aa-3', 'aa-1', 'aa-2']);
    reads.answer = [task('aa-3'), task('aa-2'), task('aa-1')]; // the order the server holds: drawn, not the block
    await backlog.holdBatch(false);
    expect(reads.count).toBe(2);
    expect(refs(backlog.state.tasks)).toEqual(['aa-3', 'aa-2', 'aa-1']);
  });

  it('sets aside a read begun before a block was drawn that lands after the batch settled, and draws the batch\'s own read', async () => {
    const answers: ((tasks: TaskListItem[]) => void)[] = [];
    const backlog = new BacklogStore({ listQuery: () => new Promise<TaskListItem[]>((resolve) => answers.push(resolve)) }, () => undefined);
    const first = backlog.load();
    answers[0]!(list);
    await first;
    const early = backlog.refresh(); // out when the batch begins: it holds the order from before the block
    void backlog.holdBatch(true);
    backlog.showBlock((tasks) => [tasks[2]!, tasks[0]!, tasks[1]!]);
    const settled = backlog.holdBatch(false);
    answers[1]!(list);
    await early;
    expect(refs(backlog.state.tasks)).toEqual(['aa-3', 'aa-1', 'aa-2']);
    answers[2]!([task('aa-3'), task('aa-1'), task('aa-2')]);
    await settled;
    expect(refs(backlog.state.tasks)).toEqual(['aa-3', 'aa-1', 'aa-2']);
  });

  it('keeps a block drawn when a single move that was out before it answers', async () => {
    const reads = { count: 0, answer: list };
    const backlog = store(reads);
    await backlog.load();
    let release: (() => void) | undefined;
    const single = backlog.move('aa-1', 1, () => new Promise<void>((resolve) => (release = () => resolve())));
    expect(refs(backlog.state.tasks)).toEqual(['aa-2', 'aa-1', 'aa-3']);
    void backlog.holdBatch(true);
    backlog.showBlock((tasks) => [tasks.find((t) => t.ref === 'aa-3')!, ...tasks.filter((t) => t.ref !== 'aa-3')]);
    expect(refs(backlog.state.tasks)).toEqual(['aa-3', 'aa-2', 'aa-1']);
    release!();
    expect(await single).toBeUndefined();
    expect(refs(backlog.state.tasks)).toEqual(['aa-3', 'aa-2', 'aa-1']); // the single move, then the block over it
    expect(reads.count).toBe(1); // nothing read while the batch runs
    await backlog.holdBatch(false);
    expect(reads.count).toBe(2);
    expect(refs(backlog.state.tasks)).toEqual(['aa-1', 'aa-2', 'aa-3']); // the server's order, read once, nothing put back over it
  });

  it('sets aside a refresh begun before the drag that lands mid-drag, and applies a fresh read when the drag ends', async () => {
    let answers: ((tasks: TaskListItem[]) => void)[] = [];
    let reads = 0;
    const backlog = new BacklogStore(
      {
        listQuery: () => {
          reads += 1;
          return new Promise<TaskListItem[]>((resolve) => answers.push(resolve));
        },
      },
      () => undefined,
    );
    const first = backlog.load();
    answers[0](list);
    await first;
    const late = backlog.refresh(); // a live event's read is out when the drag begins
    backlog.hold(true);
    answers[1]([task('aa-1'), task('aa-3')]); // it lands mid-drag: aa-2 was done behind the page
    await late;
    expect(refs(backlog.state.tasks)).toEqual(['aa-1', 'aa-2', 'aa-3']); // the tiles under the pointer did not change
    expect(reads).toBe(2);
    answers = [];
    backlog.hold(false);
    await vi.waitFor(() => expect(reads).toBe(3)); // the drag's end reads again
    answers[0]([task('aa-1'), task('aa-3')]);
    await vi.waitFor(() => expect(refs(backlog.state.tasks)).toEqual(['aa-1', 'aa-3']));
  });

  it('does not answer the filters when a filter read was set aside for a batch, through the replacement read, until that read is drawn', async () => {
    const answers: ((tasks: TaskListItem[]) => void)[] = [];
    const backlog = new BacklogStore({ listQuery: () => new Promise<TaskListItem[]>((resolve) => answers.push(resolve)) }, () => undefined);
    const first = backlog.load();
    answers[0]!(list);
    await first;
    void backlog.holdBatch(true);
    backlog.showBlock((tasks) => [tasks[2]!, tasks[0]!, tasks[1]!]);
    const filtered = backlog.navigate({ ...DEFAULT_BACKLOG_VIEW, notReady: true }); // a filter change while the batch runs
    expect(backlog.state).toMatchObject({ loading: true, answersFilter: false });
    answers[1]!([task('aa-1')]); // its answer lands mid-batch and is set aside: the tiles still answer the old filter
    await filtered;
    expect(refs(backlog.state.tasks)).toEqual(['aa-3', 'aa-1', 'aa-2']);
    expect(backlog.state).toMatchObject({ loading: false, answersFilter: false });
    const settled = backlog.holdBatch(false); // the batch's read is the replacement, and it is quiet
    expect(backlog.state.answersFilter).toBe(false);
    answers[2]!([task('aa-1')]);
    await settled;
    expect(refs(backlog.state.tasks)).toEqual(['aa-1']);
    expect(backlog.state).toMatchObject({ loading: false, answersFilter: true });
  });

  it('does not answer the filters when a filter read was set aside for a drag, until the read made when the drag ends is drawn', async () => {
    const answers: ((tasks: TaskListItem[]) => void)[] = [];
    const backlog = new BacklogStore({ listQuery: () => new Promise<TaskListItem[]>((resolve) => answers.push(resolve)) }, () => undefined);
    const first = backlog.load();
    answers[0]!(list);
    await first;
    backlog.hold(true);
    const filtered = backlog.navigate({ ...DEFAULT_BACKLOG_VIEW, notReady: true });
    answers[1]!([task('aa-1')]);
    await filtered;
    expect(refs(backlog.state.tasks)).toEqual(['aa-1', 'aa-2', 'aa-3']);
    expect(backlog.state.answersFilter).toBe(false);
    backlog.hold(false);
    await vi.waitFor(() => expect(answers.length).toBe(3));
    expect(backlog.state.answersFilter).toBe(false);
    answers[2]!([task('aa-1')]);
    await vi.waitFor(() => expect(backlog.state.answersFilter).toBe(true));
    expect(refs(backlog.state.tasks)).toEqual(['aa-1']);
  });

  it('keeps answering the filters, with the tiles, when a quiet refresh fails with nothing else held, and says why', async () => {
    let fail = false;
    const backlog = new BacklogStore({ listQuery: async () => (fail ? Promise.reject(new Error('down')) : list) }, () => undefined);
    await backlog.load();
    expect(backlog.state.answersFilter).toBe(true);
    fail = true;
    await backlog.refresh();
    expect(refs(backlog.state.tasks)).toEqual(['aa-1', 'aa-2', 'aa-3']);
    expect(backlog.state).toMatchObject({ loading: false, error: 'down', answersFilter: true });
  });

  it('does not answer the filters when the read for a filter change fails, and does again once a read is drawn', async () => {
    let fail = false;
    const backlog = new BacklogStore({ listQuery: async () => (fail ? Promise.reject(new Error('down')) : list) }, () => undefined);
    await backlog.load();
    fail = true;
    await backlog.navigate({ ...DEFAULT_BACKLOG_VIEW, notReady: true });
    expect(backlog.state).toMatchObject({ loading: false, error: 'down', answersFilter: false });
    await backlog.refresh(); // a quiet failure does not make the tiles answer
    expect(backlog.state.answersFilter).toBe(false);
    fail = false;
    await backlog.refresh();
    expect(backlog.state).toMatchObject({ loading: false, error: undefined, answersFilter: true });
  });

  it('makes one read when the drag ends, however many refreshes were held', async () => {
    const reads = { count: 0, answer: list };
    const backlog = store(reads);
    await backlog.load();
    backlog.hold(true);
    await Promise.all([backlog.refresh(), backlog.refresh(), backlog.refresh()]);
    expect(reads.count).toBe(1);
    backlog.hold(false);
    await vi.waitFor(() => expect(reads.count).toBe(2));
  });

  it('reads nothing when the drag ends with no refresh held', async () => {
    const reads = { count: 0, answer: list };
    const backlog = store(reads);
    await backlog.load();
    backlog.hold(true);
    backlog.hold(false);
    await Promise.resolve();
    expect(reads.count).toBe(1);
    await backlog.refresh(); // and a refresh after the drag reads at once
    expect(reads.count).toBe(2);
  });

  it("reads again after the drop's move is answered when the drag ends with that move still out", async () => {
    const reads = { count: 0, answer: list };
    const backlog = store(reads);
    await backlog.load();
    backlog.hold(true);
    await backlog.refresh();
    let release: () => void = () => undefined;
    const pending = backlog.move('aa-3', 0, () => new Promise<void>((resolve) => (release = resolve))); // the drop
    backlog.hold(false); // the drag ends after the drop was handed over
    expect(reads.count).toBe(1); // not while the move is out
    release();
    await pending;
    await vi.waitFor(() => expect(reads.count).toBe(2));
  });
});

describe('a task created while the stream is down, against the filtered rank-sorted read', () => {
  const ORDER = ['aa', 'bb', 'cc', 'dd'];
  /** The initiatives in creation order, each with a ULID of its own (stored upper-case, as the server writes them). */
  const CATALOG: InitiativeKey[] = ORDER.map((slug) => ({ id: `01HZ${slug.toUpperCase()}`.padEnd(26, '0'), slug }));
  const ulid = (slug: string) => CATALOG.find((i) => i.slug === slug)?.id ?? '';
  /** The server's lookup of one `initiative` value (slug or ULID, either letter case), written out apart from the code under test. */
  const names = (ref: string, slug: string) => ref === slug || ref.toUpperCase() === ulid(slug) || ref.toLowerCase() === slug;
  const marks = (...tags: string[]) => tags.map((tag) => ({ tag, source: 'initiative' as const }));

  /** What the server's `sort=rank` read keeps under a view: the filter of the API (own and inherited tags, initiatives), ready, kind. */
  function authoritative(all: TaskListItem[], view: BacklogViewState): TaskListItem[] {
    return all
      .filter((t) => t.status === 'open' && (view.chips.initiatives.length === 0 || view.chips.initiatives.some((ref) => names(ref, t.initiative))))
      .filter((t) => view.chips.tags.every((tag) => t.tag_marks.some((m) => m.tag === tag)))
      .filter((t) => (view.notReady || view.watch ? true : t.ready === true))
      .filter((t) => shownInBacklog(t, view) && (view.watch || t.kind === 'work'))
      .sort((a, b) => ORDER.indexOf(a.initiative) - ORDER.indexOf(b.initiative) || a.backlog_rank - b.backlog_rank);
  }

  function made(ref: string, extra: Partial<TaskListItem> = {}): TaskListItem {
    const seq = Number(ref.slice(ref.lastIndexOf('-') + 1));
    return task(ref, { ready: true, backlog_rank: seq * 1024, tag_marks: [], ...extra });
  }

  async function offline(all: TaskListItem[], view: BacklogViewState, created: TaskListItem[]): Promise<string[]> {
    const server = [...all];
    const store = new BacklogStore({ listQuery: async () => authoritative(server, view) }, () => undefined, view);
    store.setCatalog(CATALOG);
    await store.load();
    for (const t of created) {
      server.push(t);
      store.created(t, 'offline');
    }
    expect(store.state.tasks.map((t) => t.ref)).toEqual(authoritative(server, view).map((t) => t.ref));
    await store.refresh();
    return store.state.tasks.map((t) => t.ref);
  }

  it('shows a task that matches the tag chip only through its initiative, where the own tags alone would hide it', async () => {
    const view: BacklogViewState = { ...DEFAULT_BACKLOG_VIEW, chips: { tags: ['home'], initiatives: [] } };
    const base = [made('aa-1', { tag_marks: marks('home') })];
    const inherited = made('aa-2', { tag_marks: marks('home') });
    expect(await offline(base, view, [inherited])).toEqual(['aa-1', 'aa-2']);
  });

  it('keeps out a task whose own and inherited tags lack a chosen tag, and one that has only some of two', async () => {
    const view: BacklogViewState = { ...DEFAULT_BACKLOG_VIEW, chips: { tags: ['home', 'urgent'], initiatives: [] } };
    const base = [made('aa-1', { tag_marks: marks('home', 'urgent') })];
    const created = [made('aa-2', { tag_marks: marks('home') }), made('bb-1'), made('aa-3', { tags: ['urgent'], tag_marks: [{ tag: 'urgent', source: 'task' }, ...marks('home')] })];
    expect(await offline(base, view, created)).toEqual(['aa-1', 'aa-3']);
  });

  it('opens the group of a new initiative among the others in creation order, not at the end', async () => {
    const base = [made('aa-1'), made('cc-1'), made('dd-1')];
    expect(await offline(base, DEFAULT_BACKLOG_VIEW, [made('bb-1')])).toEqual(['aa-1', 'bb-1', 'cc-1', 'dd-1']);
    expect(await offline([made('bb-1'), made('cc-1')], DEFAULT_BACKLOG_VIEW, [made('aa-1')])).toEqual(['aa-1', 'bb-1', 'cc-1']);
    expect(await offline([made('aa-1')], DEFAULT_BACKLOG_VIEW, [made('dd-1'), made('bb-1'), made('cc-1')])).toEqual(['aa-1', 'bb-1', 'cc-1', 'dd-1']);
  });

  it('inserts a new initiative before a group whose initiative is not in the order, and puts an unknown one last', () => {
    const list = [made('aa-1'), made('zz-1')];
    expect(withAdded(list, made('bb-1'), DEFAULT_BACKLOG_VIEW, CATALOG).map((t) => t.ref)).toEqual(['aa-1', 'bb-1', 'zz-1']);
    expect(withAdded(list, made('yy-1'), DEFAULT_BACKLOG_VIEW, CATALOG).map((t) => t.ref)).toEqual(['aa-1', 'zz-1', 'yy-1']);
  });

  it('applies the same filter to a group opened by a tag-matching task under an initiative chip', async () => {
    const view: BacklogViewState = { ...DEFAULT_BACKLOG_VIEW, chips: { tags: ['home'], initiatives: ['aa', 'cc'] } };
    const base = [made('aa-1', { tag_marks: marks('home') }), made('cc-1', { tag_marks: marks('home') })];
    const created = [made('bb-1', { tag_marks: marks('home') }), made('bb-2', { tag_marks: marks('home') }), made('aa-2')];
    expect(await offline(base, view, created)).toEqual(['aa-1', 'cc-1']);
  });

  it('follows the toggles: a not-ready response and a watch task are drawn only when their toggle is on', () => {
    const notReady = made('aa-2', { ready: false });
    expect(withAdded([made('aa-1')], notReady, DEFAULT_BACKLOG_VIEW, CATALOG).map((t) => t.ref)).toEqual(['aa-1']);
    expect(withAdded([made('aa-1')], notReady, { ...DEFAULT_BACKLOG_VIEW, notReady: true }, CATALOG).map((t) => t.ref)).toEqual(['aa-1', 'aa-2']);
    const watch = made('aa-3', { kind: 'watch', ready: false });
    expect(withAdded([made('aa-1')], watch, { ...DEFAULT_BACKLOG_VIEW, notReady: true }, CATALOG).map((t) => t.ref)).toEqual(['aa-1']);
    expect(withAdded([made('aa-1')], watch, { ...DEFAULT_BACKLOG_VIEW, watch: true }, CATALOG).map((t) => t.ref)).toEqual(['aa-1', 'aa-3']);
  });
  it('reads an initiative chip given as the slug in capitals or as the ULID the way the server does', async () => {
    for (const ref of ['BB', ulid('bb')]) {
      const view: BacklogViewState = { ...DEFAULT_BACKLOG_VIEW, chips: { tags: ['home'], initiatives: [ref, 'cc'] } };
      const base = [made('cc-1', { tag_marks: marks('home') })];
      const created = [made('bb-1', { tag_marks: marks('home') }), made('aa-1', { tag_marks: marks('home') })];
      expect(await offline(base, view, created)).toEqual(['bb-1', 'cc-1']);
    }
  });

  it('reads a ULID in lower case, a slug in mixed case, and a chip of each kind together, as the server does', async () => {
    const lowerUlid: BacklogViewState = { ...DEFAULT_BACKLOG_VIEW, chips: { tags: [], initiatives: [ulid('aa').toLowerCase()] } };
    expect(await offline([made('aa-1')], lowerUlid, [made('aa-2'), made('bb-1')])).toEqual(['aa-1', 'aa-2']);
    const mixed: BacklogViewState = { ...DEFAULT_BACKLOG_VIEW, chips: { tags: [], initiatives: ['Dd', ulid('bb')] } };
    expect(await offline([made('dd-1')], mixed, [made('bb-1'), made('cc-1'), made('dd-2')])).toEqual(['bb-1', 'dd-1', 'dd-2']);
  });

  it('keeps out a task of another initiative when the chip is the ULID of a different one', async () => {
    const view: BacklogViewState = { ...DEFAULT_BACKLOG_VIEW, chips: { tags: [], initiatives: [ulid('cc')] } };
    expect(await offline([made('cc-1')], view, [made('aa-1'), made('bb-1')])).toEqual(['cc-1']);
  });

  it('draws two creates of one initiative in their stored rank order when the later response is drawn first', async () => {
    const view: BacklogViewState = { ...DEFAULT_BACKLOG_VIEW, chips: { tags: ['home'], initiatives: ['bb', 'cc'] } };
    const base = [made('cc-1', { tag_marks: marks('home') })];
    // the case review found: a new group (bb) opened by the second create, then the first create drawn into it
    expect(await offline(base, view, [made('bb-2', { tag_marks: marks('home') }), made('bb-1', { tag_marks: marks('home') })])).toEqual(['bb-1', 'bb-2', 'cc-1']);
    // an existing group: three creates drawn last first, middle, first
    expect(await offline([made('aa-1'), made('bb-1')], DEFAULT_BACKLOG_VIEW, [made('aa-4'), made('aa-2'), made('aa-3')])).toEqual(['aa-1', 'aa-2', 'aa-3', 'aa-4', 'bb-1']);
  });

  it('places a create by rank in a group a move reordered, and breaks a rank tie by id as the server does', async () => {
    // aa-3 was moved to the top (rank under aa-1's): a create still goes under every task that ranks before it
    const moved = [made('aa-3', { backlog_rank: 512 }), made('aa-1'), made('aa-2')];
    expect(await offline(moved, DEFAULT_BACKLOG_VIEW, [made('aa-5'), made('aa-4')])).toEqual(['aa-3', 'aa-1', 'aa-2', 'aa-4', 'aa-5']);
    // a create whose rank falls inside the group (another writer moved tasks meanwhile) goes to its rank's place, not the bottom
    const spread = [made('aa-1'), made('aa-2', { backlog_rank: 8192 })];
    expect(await offline(spread, DEFAULT_BACKLOG_VIEW, [made('aa-3', { backlog_rank: 4096 })])).toEqual(['aa-1', 'aa-3', 'aa-2']);
    // equal ranks: the lower id first, whichever response is drawn first
    const tie = (ref: string, id: string) => made(ref, { id, backlog_rank: 9216 });
    const tied = withAdded(withAdded([made('aa-1')], tie('aa-8', '01HZ0000000000000000000009'), DEFAULT_BACKLOG_VIEW, CATALOG), tie('aa-9', '01HZ0000000000000000000008'), DEFAULT_BACKLOG_VIEW, CATALOG);
    expect(tied.map((t) => t.ref)).toEqual(['aa-1', 'aa-9', 'aa-8']);
    // a create that ranks before every tile of its group goes first in it
    expect(withAdded([made('aa-2'), made('bb-1')], made('aa-1', { backlog_rank: 0 }), DEFAULT_BACKLOG_VIEW, CATALOG).map((t) => t.ref)).toEqual(['aa-1', 'aa-2', 'bb-1']);
  });

  it('keeps the catalog of the newest catalog read begun when an older read lands after it', async () => {
    const store = new BacklogStore({ listQuery: async () => [made('aa-1'), made('dd-1')] }, () => undefined);
    await store.load();
    let resolveOlder: (list: InitiativeKey[]) => void = () => undefined;
    const first = store.readCatalog(() => new Promise<InitiativeKey[]>((resolve) => (resolveOlder = resolve)));
    // the newer read knows bb, made after the older read began
    expect(await store.readCatalog(async () => CATALOG)).toEqual(CATALOG);
    resolveOlder(CATALOG.filter((i) => i.slug !== 'bb'));
    expect((await first).map((i) => i.slug)).toEqual(['aa', 'cc', 'dd']);
    store.created(made('bb-1'), 'offline');
    expect(store.state.tasks.map((t) => t.ref)).toEqual(['aa-1', 'bb-1', 'dd-1']);
  });

  it('takes a catalog read that lands after an older one, and keeps the catalog known when a read fails', async () => {
    const store = new BacklogStore({ listQuery: async () => [made('aa-1'), made('dd-1')] }, () => undefined);
    await store.load();
    let resolveNewer: (list: InitiativeKey[]) => void = () => undefined;
    await store.readCatalog(async () => CATALOG.filter((i) => i.slug !== 'cc'));
    const pending = store.readCatalog(() => new Promise<InitiativeKey[]>((resolve) => (resolveNewer = resolve)));
    resolveNewer(CATALOG);
    await pending;
    await expect(store.readCatalog(async () => Promise.reject(new Error('down')))).rejects.toThrow('down');
    store.created(made('cc-1'), 'offline');
    expect(store.state.tasks.map((t) => t.ref)).toEqual(['aa-1', 'cc-1', 'dd-1']);
  });
});

describe('initiativeSlugOf', () => {
  const catalog: InitiativeKey[] = [
    { id: '01HZAA0000000000000000000A', slug: 'aa' },
    { id: '01HZBB0000000000000000000B', slug: '01hzaa0000000000000000000a' },
  ];

  it('tries the slug as given, the ULID as given, the ULID upper-cased, then the slug lower-cased, the first match winning', () => {
    expect(initiativeSlugOf('aa', catalog)).toBe('aa');
    expect(initiativeSlugOf('AA', catalog)).toBe('aa');
    expect(initiativeSlugOf('01HZAA0000000000000000000A', catalog)).toBe('aa');
    expect(initiativeSlugOf('01HZBB0000000000000000000b', catalog)).toBe('01hzaa0000000000000000000a');
    // a ULID-shaped slug is found by the slug lookup before the ULID it also spells in upper case
    expect(initiativeSlugOf('01hzaa0000000000000000000a', catalog)).toBe('01hzaa0000000000000000000a');
  });

  it('takes a value the catalog does not hold as a slug in lower case, lowering per rune as Go does', () => {
    expect(initiativeSlugOf('New-One', catalog)).toBe('new-one');
    expect(initiativeSlugOf('new-one', [])).toBe('new-one');
    expect(initiativeSlugOf('\u0130x', [])).toBe('ix');
    expect(initiativeSlugOf('ß', [{ id: '01HZCC0000000000000000000C', slug: 'ss' }])).toBe('ß');
  });
});

describe('waiting for the list to be up to date', () => {
  // Reads that are answered by hand, and whether the wait asked for after the first load is over.
  async function held() {
    const answers: { ok: (tasks: TaskListItem[]) => void; fail: () => void }[] = [];
    const backlog = new BacklogStore(
      { listQuery: () => new Promise<TaskListItem[]>((ok, reject) => answers.push({ ok, fail: () => reject(new Error('down')) })) },
      () => undefined,
    );
    const first = backlog.load();
    answers[0]!.ok([task('aa-1')]);
    await first;
    // A wait that a read ends is over by the time that read's own promise resolves, so a test awaits the read and looks.
    const wait = () => {
      const seen = { over: false, ended: Promise.resolve() };
      seen.ended = backlog.upToDate().then(() => {
        seen.over = true;
      });
      return seen;
    };
    return { backlog, answers, wait };
  }

  it('ends when a read begun after the call is drawn, not for one begun before it', async () => {
    const { backlog, answers, wait } = await held();
    const before = backlog.refresh();
    const seen = wait();
    answers[1]!.ok([task('aa-1')]);
    await before;
    expect(seen.over).toBe(false);
    const after = backlog.refresh();
    answers[2]!.ok([task('aa-1')]);
    await after;
    expect(seen.over).toBe(true);
  });

  it('waits through a read that fails and one set aside for a drag', async () => {
    const { backlog, answers, wait } = await held();
    const seen = wait();
    const failed = backlog.refresh();
    answers[1]!.fail();
    await failed;
    expect(seen.over).toBe(false);
    const aside = backlog.refresh();
    backlog.hold(true);
    answers[2]!.ok([task('aa-1')]);
    await aside;
    expect(seen.over).toBe(false);
    backlog.hold(false);
    answers[3]!.ok([task('aa-1')]);
    await seen.ended; // the read made again is the store's own, with no promise to await here
    expect(seen.over).toBe(true);
  });

  it('waits while a read for other filters is out, though a newer read is drawn', async () => {
    const { backlog, answers, wait } = await held();
    const seen = wait();
    const filtered = backlog.navigate({ ...DEFAULT_BACKLOG_VIEW, notReady: true });
    const newer = backlog.refresh();
    answers[2]!.ok([task('aa-1')]);
    await newer;
    expect(seen.over).toBe(false); // the tiles' controls are still off
    answers[1]!.ok([task('aa-1')]);
    await filtered;
    expect(seen.over).toBe(true);
  });
});
