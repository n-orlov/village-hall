import { describe, expect, it } from 'vitest';
import { EMPTY_TITLE_ERROR, openSlugs, QUICK_ADD_INITIATIVE, quickAddBody, quickAddOptions, QuickAddStore, type QuickAddState } from './backlogQuickAdd';
import type { TaskCreate } from './newTask';
import type { TaskDetail } from './tasks';

function created(body: TaskCreate): TaskDetail {
  return { id: 'T1', ref: `${body.initiative}-1`, initiative: body.initiative, title: body.title, kind: 'work', status: 'open', tags: [], live_leases: [], attention: [] } as unknown as TaskDetail;
}

/** An API whose create answers when `release` is called, so a test can hold a request in flight. */
function held() {
  const bodies: TaskCreate[] = [];
  let release: () => void = () => undefined;
  const api = {
    create: (body: TaskCreate) =>
      new Promise<TaskDetail>((resolve) => {
        bodies.push(body);
        release = () => resolve(created(body));
      }),
  };
  return { api, bodies, release: () => release() };
}

function store(api: ConstructorParameters<typeof QuickAddStore>[0]) {
  const states: QuickAddState[] = [];
  return { quick: new QuickAddStore(api, (s) => states.push(s)), states };
}

describe('the quick-add request body', () => {
  it('is the trimmed title as a work task of the initiative', () => {
    expect(quickAddBody('inbox', '  Buy milk \n')).toEqual({ initiative: 'inbox', title: 'Buy milk', kind: 'work' });
    expect(quickAddBody('garden', 'a  b')).toEqual({ initiative: 'garden', title: 'a  b', kind: 'work' });
  });

  it('is none for an empty or whitespace title', () => {
    expect(quickAddBody('inbox', '')).toBeUndefined();
    expect(quickAddBody('inbox', ' \t\n ')).toBeUndefined();
  });
});

describe('the initiatives on offer', () => {
  it('start with the inbox, then the open ones in order, the inbox once', () => {
    expect(quickAddOptions(['inbox', 'a', 'b'], 'inbox')).toEqual(['inbox', 'a', 'b']);
    expect(quickAddOptions(['a', 'b'], 'a')).toEqual(['inbox', 'a', 'b']);
    expect(quickAddOptions([], QUICK_ADD_INITIATIVE)).toEqual(['inbox']);
  });

  it('keep the chosen one when the open list no longer names it', () => {
    expect(quickAddOptions(['a'], 'gone')).toEqual(['inbox', 'a', 'gone']);
  });

  it('are the slugs of the list', () => {
    expect(openSlugs([{ slug: 'x' }, { slug: 'y' }])).toEqual(['x', 'y']);
  });
});

describe('filing a title', () => {
  it('sends the trimmed work task and answers it, with no error', async () => {
    const sent = held();
    const { quick, states } = store(sent.api);
    const pending = quick.submit('garden', '  Water the plants ');
    expect(quick.state).toEqual({ busy: true, titleError: undefined, error: undefined });
    sent.release();
    const outcome = await pending;
    expect(sent.bodies).toEqual([{ initiative: 'garden', title: 'Water the plants', kind: 'work' }]);
    expect(outcome.kind).toBe('filed');
    expect(outcome.kind === 'filed' && outcome.task.ref).toBe('garden-1');
    expect(quick.state).toEqual({ busy: false, titleError: undefined, error: undefined });
    expect(states.map((s) => s.busy)).toEqual([true, false]);
  });

  it('sends nothing for an empty title and sets the field error', async () => {
    const sent = held();
    const { quick } = store(sent.api);
    expect((await quick.submit('inbox', '   ')).kind).toBe('empty');
    expect(sent.bodies).toEqual([]);
    expect(quick.state).toEqual({ busy: false, titleError: EMPTY_TITLE_ERROR, error: undefined });
  });

  it('clears the field error when the title is edited, and only then', async () => {
    const { quick, states } = store(held().api);
    quick.edited();
    expect(states).toEqual([]);
    await quick.submit('inbox', '');
    quick.edited();
    expect(quick.state.titleError).toBeUndefined();
    expect(states).toHaveLength(2);
  });

  it('ignores a second submit while a request is in flight, then files the next one', async () => {
    const sent = held();
    const { quick } = store(sent.api);
    const first = quick.submit('inbox', 'one');
    expect((await quick.submit('inbox', 'two')).kind).toBe('busy');
    expect((await quick.submit('inbox', '')).kind).toBe('busy');
    expect(quick.state.titleError).toBeUndefined();
    sent.release();
    await first;
    expect(sent.bodies).toEqual([{ initiative: 'inbox', title: 'one', kind: 'work' }]);
    const next = quick.submit('inbox', 'two');
    sent.release();
    expect((await next).kind).toBe('filed');
    expect(sent.bodies).toHaveLength(2);
  });

  it('shows a refusal, frees the box for another try, and clears the message on the next request', async () => {
    let refuse = true;
    const { quick } = store({
      create: async (body: TaskCreate) => {
        if (refuse) throw new Error('The initiative is closed.');
        return created(body);
      },
    });
    expect((await quick.submit('old', 'keep me')).kind).toBe('refused');
    expect(quick.state).toEqual({ busy: false, titleError: undefined, error: 'The initiative is closed.' });
    refuse = false;
    expect((await quick.submit('inbox', 'keep me')).kind).toBe('filed');
    expect(quick.state.error).toBeUndefined();
  });

  it('clears a refusal when the next submit is an empty title, which shows the field error alone', async () => {
    const { quick } = store({
      create: async () => {
        throw new Error('no');
      },
    });
    await quick.submit('inbox', 'x');
    await quick.submit('inbox', '');
    expect(quick.state).toEqual({ busy: false, titleError: EMPTY_TITLE_ERROR, error: undefined });
  });

  it('words a failure that is not an Error with its text', async () => {
    const { quick } = store({
      create: () => Promise.reject('offline'),
    });
    await quick.submit('inbox', 'x');
    expect(quick.state.error).toBe('offline');
  });
});
