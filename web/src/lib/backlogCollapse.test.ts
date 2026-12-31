import { describe, expect, it, vi } from 'vitest';
import { BACKLOG_COLLAPSED_KEY, BACKLOG_COLLAPSED_SAVES_KEY, BacklogCollapse, parseCollapsed, parseSaves } from './backlogCollapse';
import { clearOwnKeys } from './storageMigration';
import { PageVisit } from './visit';

function fakeStorage(initial: Record<string, string> = {}) {
  const data: Record<string, string> = { ...initial };
  return {
    data,
    getItem: vi.fn((k: string) => data[k] ?? null),
    setItem: vi.fn((k: string, v: string) => {
      data[k] = v;
    }),
    removeItem: (k: string) => {
      delete data[k];
    },
    key: (i: number) => Object.keys(data)[i] ?? null,
    get length() {
      return Object.keys(data).length;
    },
  };
}

const KEY = 'vh.view.v1.backlog-collapsed';
const SAVES = 'vh.view.v1.backlog-collapsed-saves';
const value = (...collapsed: string[]) => JSON.stringify({ v: 1, collapsed });
const holding = (...slugs: string[]) => fakeStorage({ [KEY]: value(...slugs) });
const collapsedIn = (state: BacklogCollapse) => [...state.collapsed].sort();
const savedIn = (storage: ReturnType<typeof fakeStorage>) => parseCollapsed(storage.data[KEY] ?? null).sort();
const boom = (): never => {
  throw new Error('SecurityError');
};

describe('storage', () => {
  it('round trip: a change is saved at once under the key and a new load has it', () => {
    const storage = fakeStorage();
    const state = new BacklogCollapse(storage);
    expect(collapsedIn(state)).toEqual([]);

    state.collapse(['alpha', 'beta']);
    expect(BACKLOG_COLLAPSED_KEY).toBe(KEY);
    expect(BACKLOG_COLLAPSED_SAVES_KEY).toBe(SAVES);
    expect(storage.data[KEY]).toBe('{"v":1,"collapsed":["alpha","beta"]}');
    expect(collapsedIn(new BacklogCollapse(storage))).toEqual(['alpha', 'beta']);

    state.expand(['alpha']);
    expect(storage.data[KEY]).toBe('{"v":1,"collapsed":["beta"]}');
    state.toggle('beta');
    state.toggle('gamma');
    expect(collapsedIn(new BacklogCollapse(storage))).toEqual(['gamma']);
  });

  it('reports every change with the collapsed slugs', () => {
    const changed = vi.fn<(collapsed: ReadonlySet<string>) => void>();
    const state = new BacklogCollapse(fakeStorage(), changed);
    state.toggle('alpha');
    state.toggle('alpha');
    expect(changed.mock.calls.map(([set]) => [...set])).toEqual([['alpha'], []]);
  });

  it.each(['not json', 'null', '"alpha"', '{"v":1}', '{"v":1,"collapsed":"alpha"}', '{"v":1,"collapsed":["alpha",2]}'])(
    'malformed value %s: every group is expanded, and a change replaces the value',
    (raw) => {
      const storage = fakeStorage({ [KEY]: raw });
      const state = new BacklogCollapse(storage);
      expect(collapsedIn(state)).toEqual([]);
      state.collapse(['beta']);
      expect(storage.data[KEY]).toBe(value('beta'));
    },
  );

  it('another version: every group is expanded', () => {
    const state = new BacklogCollapse(fakeStorage({ [KEY]: '{"v":2,"collapsed":["alpha"]}' }));
    expect(collapsedIn(state)).toEqual([]);
  });

  it('a storage that throws on read: every group is expanded, toggles hold, nothing is written over it', () => {
    const storage = holding('alpha');
    storage.getItem.mockImplementation(boom);
    const state = new BacklogCollapse(storage);
    expect(collapsedIn(state)).toEqual([]);
    state.toggle('beta');
    expect(collapsedIn(state)).toEqual(['beta']);
    expect(storage.setItem).not.toHaveBeenCalled();
  });

  it('a storage that throws on write: the toggle still holds in memory', () => {
    const storage = holding('alpha');
    storage.setItem.mockImplementation(boom);
    const changed = vi.fn<(collapsed: ReadonlySet<string>) => void>();
    const state = new BacklogCollapse(storage, changed);
    state.toggle('beta');
    expect(collapsedIn(state)).toEqual(['alpha', 'beta']);
    state.toggle('alpha');
    expect(collapsedIn(state)).toEqual(['beta']);
    expect([...(changed.mock.lastCall?.[0] ?? [])]).toEqual(['beta']);
  });

  it('no storage at all: the toggles work', () => {
    const state = new BacklogCollapse(undefined);
    state.toggle('alpha');
    expect(collapsedIn(state)).toEqual(['alpha']);
  });

  it('is removed by sign out', () => {
    const storage = holding('alpha');
    new BacklogCollapse(storage).collapse(['beta']);
    clearOwnKeys(storage);
    expect(storage.data).toEqual({});
  });
});

describe('work still out at sign-out', () => {
  // Each entry is what an answer of the signed-in visit does when it lands after the keys are gone.
  it.each<[string, (state: BacklogCollapse, read: number) => void]>([
    ['a quick-add expands its group', (state) => state.expand(['alpha'])],
    ['a bulk action expands the groups with a failed tile', (state) => state.expand(['alpha', 'beta'])],
    ['a read of the open initiatives drops the closed ones', (state, read) => void state.takeRead(read, [])],
  ])('%s: neither key is written back', (_, answer) => {
    const storage = fakeStorage();
    const state = new BacklogCollapse(storage);
    state.collapse(['alpha', 'beta']);
    state.draw([]);
    const read = state.beginRead();
    clearOwnKeys(storage);
    storage.setItem.mockClear();

    answer(state, read);
    expect(storage.data).toEqual({});
    expect(storage.setItem).not.toHaveBeenCalled();
  });

  it('groups that are no longer drawn after sign-out: neither key is written back', () => {
    const storage = holding('closed');
    const state = new BacklogCollapse(storage);
    state.draw(['closed']);
    state.takeRead(state.beginRead(), []);
    clearOwnKeys(storage);
    state.draw([]);
    expect(collapsedIn(state)).toEqual([]);
    expect(storage.data).toEqual({});
  });

  it("another tab's answer after this tab signed out writes neither key", () => {
    const storage = fakeStorage();
    new BacklogCollapse(storage).collapse(['alpha']);
    const other = new BacklogCollapse(storage);
    clearOwnKeys(storage);
    other.expand(['alpha']);
    expect(collapsedIn(other)).toEqual([]);
    expect(storage.data).toEqual({});
  });

  it('the keys stay absent until a group is collapsed in a signed-in view, which saves only that', () => {
    const storage = holding('alpha');
    const before = new BacklogCollapse(storage);
    clearOwnKeys(storage);
    before.expand(['alpha']);
    const next = new BacklogCollapse(storage);
    next.draw(['beta']);
    next.takeRead(next.beginRead(), ['beta']);
    next.expand(['beta']); // nothing is saved, so nothing is taken from it
    expect(storage.data).toEqual({});
    next.toggle('beta');
    expect(storage.data[KEY]).toBe(value('beta'));
    expect([...parseSaves(storage.data[SAVES] ?? null).keys()]).toEqual(['beta']);
  });
});

// The work of a visit that has ended, landing while somebody is signed in again, in this tab or another.
describe('work still out at sign-out, after signing in again', () => {
  type Storage = ReturnType<typeof fakeStorage>;
  /** A Backlog opened by a page that loads its session now. */
  function open(storage: Storage, page = new PageVisit()) {
    page.begin(storage);
    return new BacklogCollapse(storage, undefined, page.running(storage));
  }

  it.each<[string, (state: BacklogCollapse, read: number) => void]>([
    ['a bulk action or a quick-add expands the group saved anew', (state) => state.expand(['alpha'])],
    ['it expands one group of several', (state) => state.expand(['beta', 'alpha'])],
    ['a read of the open initiatives drops the closed ones', (state, read) => void state.takeRead(read, [])],
    ['a click in the old view collapses another group', (state) => state.toggle('gamma')],
    ['a click in the old view expands the group', (state) => state.toggle('alpha')],
  ])('%s: what the new visit saved stays as it is', (_, answer) => {
    const storage = fakeStorage();
    const old = open(storage);
    old.collapse(['alpha', 'beta']);
    old.draw([]);
    const read = old.beginRead();
    clearOwnKeys(storage);

    const next = open(storage);
    next.collapse(['alpha']);
    const kept = { ...storage.data };
    answer(old, read);
    expect(storage.data).toEqual(kept);
    expect(savedIn(storage)).toEqual(['alpha']);
    next.expand(['alpha']); // the new visit saves as before
    expect(savedIn(storage)).toEqual([]);
  });

  it('the page signs in again without a reload: only its new view saves', () => {
    const storage = fakeStorage();
    const page = new PageVisit();
    const old = open(storage, page);
    old.collapse(['alpha']);
    clearOwnKeys(storage);
    open(storage, page).collapse(['alpha', 'beta']);
    old.expand(['alpha']);
    expect(savedIn(storage)).toEqual(['alpha', 'beta']);
  });

  it('a click in a view left open in another tab after sign-out holds there and writes neither key', () => {
    const storage = fakeStorage();
    const old = open(storage);
    clearOwnKeys(storage);
    old.toggle('alpha');
    expect(collapsedIn(old)).toEqual(['alpha']);
    expect(storage.data).toEqual({});
  });

  it('a view that was left saves an answer that comes during the same visit', () => {
    const storage = fakeStorage();
    const left = open(storage);
    left.collapse(['alpha', 'beta']);
    open(storage);
    left.expand(['alpha']);
    expect(savedIn(storage)).toEqual(['beta']);
  });
});

describe('during a signed-in visit', () => {
  it.each<[string, (state: BacklogCollapse) => void, string[]]>([
    ['a toggle', (state) => state.toggle('beta'), ['alpha', 'beta']],
    ['Collapse all', (state) => state.collapse(['alpha', 'beta', 'gamma']), ['alpha', 'beta', 'gamma']],
    ['Expand all, or a quick-add or bulk action that expands', (state) => state.expand(['alpha']), []],
  ])('%s is saved before the call returns, and a view opened next starts with it', (_, change, saved) => {
    const storage = fakeStorage();
    const page = new PageVisit();
    page.begin(storage);
    const state = new BacklogCollapse(storage, undefined, page.running(storage));
    state.collapse(['alpha']);
    change(state);
    expect(savedIn(storage)).toEqual(saved);
    const reloaded = new PageVisit();
    reloaded.begin(storage);
    expect(collapsedIn(new BacklogCollapse(storage, undefined, reloaded.running(storage)))).toEqual(saved);
  });
});

describe('two tabs', () => {
  it("a change keeps another tab's slugs, and does not bring back one the other tab expanded", () => {
    const storage = holding('old');
    const first = new BacklogCollapse(storage);
    const second = new BacklogCollapse(storage);
    second.collapse(['beta']);
    second.expand(['old']);
    first.collapse(['alpha']);
    expect(savedIn(storage)).toEqual(['alpha', 'beta']);
    first.expand(['alpha']);
    expect(savedIn(storage)).toEqual(['beta']);
    expect(collapsedIn(first)).toEqual(['old']); // an open tab does not follow the other one
  });

  it("a slug another tab saved after this tab loaded is not removed by this tab's read", () => {
    const storage = holding('mine');
    const first = new BacklogCollapse(storage);
    new BacklogCollapse(storage).collapse(['theirs']);
    first.draw([]);
    first.takeRead(first.beginRead(), []);
    expect(savedIn(storage)).toEqual(['theirs']);
  });

  // A tab whose read finds `same` closed while no group of it is drawn: it stops holding the slug in any case.
  const dropSame = (tab: BacklogCollapse) => {
    tab.draw([]);
    tab.takeRead(tab.beginRead(), []);
    expect(collapsedIn(tab)).not.toContain('same');
  };

  it('a slug this tab loaded and another tab then expanded and collapsed again is not removed by this tab', () => {
    const storage = holding('same');
    const first = new BacklogCollapse(storage);
    const second = new BacklogCollapse(storage);
    second.toggle('same');
    second.toggle('same');
    second.collapse(['different']);
    dropSame(first);
    expect(savedIn(storage)).toEqual(['different', 'same']);
  });

  it('nor one this tab collapsed itself, when the other tab saved it later', () => {
    const storage = fakeStorage();
    const first = new BacklogCollapse(storage);
    const second = new BacklogCollapse(storage);
    first.collapse(['same']);
    second.collapse(['same']); // saved already, by the first tab
    dropSame(first);
    expect(savedIn(storage)).toEqual(['same']);
    dropSame(second); // the save is the second tab's own
    expect(savedIn(storage)).toEqual([]);
  });

  it("collapsing all again does not make the other tab's later save this tab's own", () => {
    const storage = holding('same');
    const first = new BacklogCollapse(storage);
    const second = new BacklogCollapse(storage);
    second.toggle('same');
    second.toggle('same');
    first.collapse(['same', 'more']);
    dropSame(first);
    expect(savedIn(storage)).toEqual(['same']);
  });

  it('a slug this tab collapses after the other tab saved it is removed by this tab', () => {
    const storage = fakeStorage();
    const first = new BacklogCollapse(storage);
    new BacklogCollapse(storage).collapse(['same']);
    first.collapse(['same']);
    dropSame(first);
    expect(savedIn(storage)).toEqual([]);
  });

  it('a slug the other tab expanded and collapsing all saved again here is removed by this tab', () => {
    const storage = holding('same');
    const first = new BacklogCollapse(storage);
    new BacklogCollapse(storage).expand(['same']);
    first.collapse(['same']);
    expect(savedIn(storage)).toEqual(['same']);
    dropSame(first);
    expect(savedIn(storage)).toEqual([]);
  });

  it('a tab opened later drops what an earlier one saved, and no id is left behind', () => {
    const storage = fakeStorage();
    new BacklogCollapse(storage).collapse(['same']);
    expect([...parseSaves(storage.data[SAVES] ?? null).keys()]).toEqual(['same']);
    dropSame(new BacklogCollapse(storage));
    expect(savedIn(storage)).toEqual([]);
    expect(storage.data[SAVES]).toBe('{"v":1,"saves":{}}');
  });

  it.each(['not json', 'null', '{"v":1}', '{"v":1,"saves":null}', '{"v":2,"saves":{"same":"1"}}'])(
    'ids that cannot be used (%s) count as none: the slug is still dropped',
    (raw) => {
      expect([...parseSaves(raw)]).toEqual([]);
      const storage = fakeStorage({ [KEY]: value('same'), [SAVES]: raw });
      dropSame(new BacklogCollapse(storage));
      expect(savedIn(storage)).toEqual([]);
    },
  );
});

describe('dropping', () => {
  it('a closed slug with no group drawn is dropped', () => {
    const storage = holding('closed', 'open');
    const state = new BacklogCollapse(storage);
    state.draw([]);
    expect(state.takeRead(state.beginRead(), ['open'])).toBe(true);
    expect(collapsedIn(state)).toEqual(['open']);
    expect(savedIn(storage)).toEqual(['open']);
  });

  it('nothing is dropped before the view has said which groups it draws', () => {
    const storage = holding('closed');
    const state = new BacklogCollapse(storage);
    state.takeRead(state.beginRead(), []);
    expect(collapsedIn(state)).toEqual(['closed']);
    expect(storage.setItem).not.toHaveBeenCalled();
    state.draw([]);
    expect(savedIn(storage)).toEqual([]);
  });

  it('a slug whose group is only hidden by a filter is kept while its initiative is open', () => {
    const storage = holding('alpha');
    const state = new BacklogCollapse(storage);
    state.draw(['alpha', 'beta']);
    state.takeRead(state.beginRead(), ['alpha', 'beta']);
    state.draw(['beta']);
    expect(collapsedIn(state)).toEqual(['alpha']);
    expect(savedIn(storage)).toEqual(['alpha']);
  });

  it('a failed read changes nothing', () => {
    const storage = holding('alpha');
    const state = new BacklogCollapse(storage);
    state.beginRead(); // fails: nothing is reported
    state.draw([]);
    expect(collapsedIn(state)).toEqual(['alpha']);

    state.takeRead(state.beginRead(), ['alpha']);
    state.beginRead(); // a later one fails too
    state.draw([]);
    expect(collapsedIn(state)).toEqual(['alpha']);
    expect(storage.setItem).not.toHaveBeenCalled();
  });

  it('a closed slug whose group goes only after the read is dropped at that point', () => {
    const storage = holding('closed');
    const state = new BacklogCollapse(storage);
    state.draw(['closed']);
    state.takeRead(state.beginRead(), []);
    expect(collapsedIn(state)).toEqual(['closed']);
    expect(savedIn(storage)).toEqual(['closed']);
    state.draw([]);
    expect(collapsedIn(state)).toEqual([]);
    expect(savedIn(storage)).toEqual([]);
  });
});

describe('order of the reads', () => {
  it('two successful reads answered in reverse order: the one started later stands', () => {
    const state = new BacklogCollapse(holding('alpha'));
    state.draw(['alpha']);
    const older = state.beginRead();
    const newer = state.beginRead();
    expect(state.takeRead(newer, ['alpha'])).toBe(true);
    expect(state.takeRead(older, [])).toBe(false);
    state.draw([]);
    expect(collapsedIn(state)).toEqual(['alpha']);
  });

  it('an older read that succeeds after a newer one failed is accepted', () => {
    const state = new BacklogCollapse(holding('closed'));
    state.draw([]);
    const older = state.beginRead();
    state.beginRead(); // the newer one fails
    expect(state.takeRead(older, [])).toBe(true);
    expect(collapsedIn(state)).toEqual([]);
  });

  it('a group collapsed after the last successful read, whose next read fails and which a filter then hides, is kept', () => {
    const storage = fakeStorage();
    const state = new BacklogCollapse(storage);
    state.draw(['new']);
    state.takeRead(state.beginRead(), []); // read before the initiative was there
    state.collapse(['new']);
    state.beginRead(); // fails
    state.draw([]);
    expect(collapsedIn(state)).toEqual(['new']);
    expect(savedIn(storage)).toEqual(['new']);
  });

  it('a read that started before the group was collapsed does not count for it', () => {
    const state = new BacklogCollapse(fakeStorage());
    state.draw([]);
    const started = state.beginRead();
    state.collapse(['new']);
    state.takeRead(started, []);
    expect(collapsedIn(state)).toEqual(['new']);
    state.takeRead(state.beginRead(), []);
    expect(collapsedIn(state)).toEqual([]);
  });

  it('collapsing what is already collapsed does not put off a read that counts', () => {
    const state = new BacklogCollapse(holding('closed'));
    state.draw(['closed']);
    state.takeRead(state.beginRead(), []);
    state.collapse(['closed']);
    state.draw([]);
    expect(collapsedIn(state)).toEqual([]);
  });
});
