import { describe, expect, it, vi } from 'vitest';
import {
  BACKLOG_VIEW,
  backlogFiltered,
  backlogTagChoices,
  backlogViewHash,
  DEFAULT_BACKLOG_VIEW,
  openBacklog,
  queryOfHash,
  viewFromQuery,
  viewToQuery,
  withoutTask,
} from './backlogView';
import { clearViewQuery, openView, viewKey, type ViewEnv, type ViewStorage } from './viewState';

function fakeStorage(initial: Record<string, string> = {}) {
  const data: Record<string, string> = { ...initial };
  const storage: ViewStorage & { data: Record<string, string> } = {
    data,
    getItem: (k) => data[k] ?? null,
    setItem: (k, v) => {
      data[k] = v;
    },
    removeItem: (k) => {
      delete data[k];
    },
    key: (i) => Object.keys(data)[i] ?? null,
    get length() {
      return Object.keys(data).length;
    },
  };
  return storage;
}

function throwingStorage(): ViewStorage {
  const boom = (): never => {
    throw new Error('SecurityError');
  };
  return { getItem: boom, setItem: boom, removeItem: boom, key: boom, get length(): number { return boom(); } };
}

function env(storage: ViewStorage | undefined) {
  const replaceHash = vi.fn<(hash: string) => void>();
  const e: ViewEnv = { storage, replaceHash };
  return { e, replaceHash };
}

const KEY = 'vh.view.v1.backlog';
const QUERY = 'initiative=aa&tag=x&notready=1&watch=1';

describe('the Backlog fragment', () => {
  it('has the key vh.view.v1.backlog', () => {
    expect(viewKey(BACKLOG_VIEW)).toBe(KEY);
  });

  it('is bare for the defaults, which both toggles off and no chip are', () => {
    expect(viewToQuery(DEFAULT_BACKLOG_VIEW)).toBe('');
    expect(backlogViewHash(DEFAULT_BACKLOG_VIEW)).toBe('#/backlog');
    expect(backlogFiltered(DEFAULT_BACKLOG_VIEW)).toBe(false);
  });

  it('encodes the chips, then notready=1 and watch=1 for a toggle that is on', () => {
    const state = { notReady: true, watch: true, chips: { tags: ['x', 'y'], initiatives: ['aa'] } };
    expect(viewToQuery(state)).toBe('initiative=aa&tag=x&tag=y&notready=1&watch=1');
    expect(backlogViewHash({ ...state, watch: false })).toBe('#/backlog?initiative=aa&tag=x&tag=y&notready=1');
    expect(backlogFiltered(state)).toBe(true);
  });

  it('parses what it encodes', () => {
    const state = { notReady: true, watch: false, chips: { tags: ['x'], initiatives: ['aa', 'bb'] } };
    expect(viewFromQuery(viewToQuery(state))).toEqual(state);
    expect(viewFromQuery(QUERY)).toEqual({ notReady: true, watch: true, chips: { tags: ['x'], initiatives: ['aa'] } });
  });

  it('reads a toggle as on only for the text 1', () => {
    expect(viewFromQuery('notready=true&watch=0')).toEqual(DEFAULT_BACKLOG_VIEW);
    expect(viewFromQuery('notready=&watch=yes')).toEqual(DEFAULT_BACKLOG_VIEW);
  });

  it('takes the query after the first question mark of a fragment', () => {
    expect(queryOfHash('#/backlog?notready=1')).toBe('notready=1');
    expect(queryOfHash('#/backlog')).toBe('');
  });

  it('offers the tags the tasks and initiatives carry and the chosen ones', () => {
    const choices = backlogTagChoices(
      [],
      [{ tag_marks: [{ tag: 'b', source: 'task' as const }] }, { tag_marks: [] }],
      [{ tags: ['a'] }],
      ['z'],
    );
    expect(choices.map((c) => c.tag)).toEqual(['a', 'b', 'z']);
    expect(choices.find((c) => c.tag === 'a')!.sources).toEqual(['initiative']);
  });
});

describe('the saved Backlog view', () => {
  it('a query in the fragment wins and is saved', () => {
    const storage = fakeStorage({ [KEY]: JSON.stringify({ v: 1, query: 'watch=1' }) });
    const { e, replaceHash } = env(storage);
    expect(openView(e, BACKLOG_VIEW, '#/backlog', QUERY)).toBe(QUERY);
    expect(JSON.parse(storage.data[KEY]!)).toEqual({ v: 1, query: QUERY });
    expect(replaceHash).not.toHaveBeenCalled();
  });

  it('a bare route restores the saved query in place', () => {
    const { e, replaceHash } = env(fakeStorage({ [KEY]: JSON.stringify({ v: 1, query: QUERY }) }));
    const query = openView(e, BACKLOG_VIEW, '#/backlog', '');
    expect(query).toBe(QUERY);
    expect(replaceHash).toHaveBeenCalledWith(`#/backlog?${QUERY}`);
    expect(viewFromQuery(query).notReady).toBe(true);
  });

  it('a malformed value falls back to the defaults', () => {
    const { e, replaceHash } = env(fakeStorage({ [KEY]: '{not json' }));
    expect(openView(e, BACKLOG_VIEW, '#/backlog', '')).toBe('');
    expect(replaceHash).not.toHaveBeenCalled();
  });

  it('a foreign version falls back to the defaults', () => {
    const { e } = env(fakeStorage({ [KEY]: JSON.stringify({ v: 2, query: QUERY }) }));
    expect(openView(e, BACKLOG_VIEW, '#/backlog', '')).toBe('');
  });

  it('a storage that throws falls back to the defaults and never breaks the view', () => {
    const { e } = env(throwingStorage());
    expect(openView(e, BACKLOG_VIEW, '#/backlog', '')).toBe('');
    expect(openView(e, BACKLOG_VIEW, '#/backlog', QUERY)).toBe(QUERY);
    expect(() => clearViewQuery(throwingStorage(), BACKLOG_VIEW)).not.toThrow();
  });

  it('Clear filters removes the key, so a bare route then restores nothing', () => {
    const storage = fakeStorage({ [KEY]: JSON.stringify({ v: 1, query: QUERY }) });
    clearViewQuery(storage, BACKLOG_VIEW);
    expect(storage.data[KEY]).toBeUndefined();
    const { e } = env(storage);
    expect(openView(e, BACKLOG_VIEW, '#/backlog', '')).toBe('');
  });
});

describe('the task dialog in the Backlog fragment', () => {
  it('backlogViewHash appends task last, and leaves the state alone without one', () => {
    expect(backlogViewHash(DEFAULT_BACKLOG_VIEW, 'aa-1')).toBe('#/backlog?task=aa-1');
    expect(backlogViewHash(viewFromQuery('notready=1&tag=x'), 'aa-1')).toBe('#/backlog?tag=x&notready=1&task=aa-1');
    expect(backlogViewHash(viewFromQuery('notready=1'))).toBe('#/backlog?notready=1');
  });

  it('withoutTask drops only the task key', () => {
    expect(withoutTask('tag=x&task=aa-1&watch=1')).toBe('tag=x&watch=1');
  });

  it('a fragment that names only a task is the default state and restores nothing', () => {
    const storage = fakeStorage({ [KEY]: JSON.stringify({ v: 1, query: QUERY }) });
    const { e, replaceHash } = env(storage);
    expect(openBacklog(e, '#/backlog?task=aa-1')).toEqual({ state: DEFAULT_BACKLOG_VIEW, task: 'aa-1' });
    expect(replaceHash).not.toHaveBeenCalled();
  });

  it('a task beside a state query keeps the state, saves it without the task, and names the task', () => {
    const storage = fakeStorage();
    const { e } = env(storage);
    const opened = openBacklog(e, '#/backlog?watch=1&task=aa-2');
    expect(opened.task).toBe('aa-2');
    expect(opened.state.watch).toBe(true);
    expect(JSON.parse(storage.data[KEY]!)).toEqual({ v: 1, query: 'watch=1' });
  });

  it('a fragment without a task has none, and a bare one still restores the saved query', () => {
    const { e, replaceHash } = env(fakeStorage({ [KEY]: JSON.stringify({ v: 1, query: QUERY }) }));
    const opened = openBacklog(e, '#/backlog');
    expect(opened.task).toBeUndefined();
    expect(opened.state.notReady).toBe(true);
    expect(replaceHash).toHaveBeenCalledWith(`#/backlog?${QUERY}`);
  });
});
