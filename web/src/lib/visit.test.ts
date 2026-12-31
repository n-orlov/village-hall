import { describe, expect, it, vi } from 'vitest';
import { fakeIndexedDB } from '../testing/indexedDB';
import { fakeLocks, settled } from '../testing/locks';
import { clearOwnKeys } from './storageMigration';
import { transactionLocks } from './transactionLocks';
import { PageVisit, randomId, START_LOCK, storedVisit, VISIT_KEY, VISIT_LOCK, type Locks, type VisitPage } from './visit';

function fakeStorage(data: Record<string, string> = {}) {
  return {
    data,
    getItem: (k: string) => data[k] ?? null,
    setItem: (k: string, v: string) => {
      data[k] = v;
    },
    removeItem: (k: string) => {
      delete data[k];
    },
    key: (i: number) => Object.keys(data)[i] ?? null,
    get length() {
      return Object.keys(data).length;
    },
  };
}
const boom = (): never => {
  throw new Error('SecurityError');
};

/** One browser: its storage, its locks and its tabs. */
function fakeBrowser() {
  const storage = fakeStorage();
  const locks = fakeLocks();
  const clear = () => clearOwnKeys(storage);
  /** A tab that has loaded its session. */
  async function open(page = new PageVisit()) {
    const view = { hidden: false };
    await page.begin({ storage, locks, hidden: () => view.hidden });
    const save = page.writer();
    return {
      page,
      /** Saves `value` as a view opened now does. */
      save: (value: string) => save(() => storage.setItem('vh.saved', value)),
      hide: (hidden: boolean) => {
        view.hidden = hidden;
        page.shown();
      },
    };
  }
  return { storage, locks, clear, open, saved: () => storage.data['vh.saved'] };
}

describe('randomId', () => {
  it('is another one each time', () => {
    expect(randomId()).toMatch(/^\d+-\d+$/);
    expect(randomId()).not.toBe(randomId());
  });
});

describe('storedVisit', () => {
  it('is the id under vh.visit, and null when there is none, no storage or one that throws', () => {
    expect([VISIT_KEY, VISIT_LOCK, START_LOCK]).toEqual(['vh.visit', 'vh.visit', 'vh.visit-start']);
    expect(storedVisit(fakeStorage({ 'vh.visit': '1-2' }))).toBe('1-2');
    expect(storedVisit(fakeStorage())).toBeNull();
    expect(storedVisit(undefined)).toBeNull();
    expect(storedVisit({ ...fakeStorage(), getItem: boom })).toBeNull();
  });
});

describe('a running visit', () => {
  it('is started by the first page and joined by the later ones, which all save at once', async () => {
    const { storage, open, saved } = fakeBrowser();
    const first = await open();
    const id = storage.data[VISIT_KEY];
    expect(id).toMatch(/^\d+-\d+$/);
    const second = await open();
    expect(storage.data[VISIT_KEY]).toBe(id);
    first.save('first');
    expect(saved()).toBe('first');
    second.save('second');
    expect(saved()).toBe('second');
  });

  it('is one for two pages that load at the same moment', async () => {
    const { open, saved } = fakeBrowser();
    const tabs = await Promise.all([open(), open()]);
    for (const tab of tabs) tab.page.storageChanged();
    tabs[0].save('first');
    expect(saved()).toBe('first');
    tabs[1].save('second');
    expect(saved()).toBe('second');
  });

  it('goes on when another tab changes another key', async () => {
    const { storage, open, saved } = fakeBrowser();
    const tab = await open();
    storage.data['vh.theme'] = 'dark';
    tab.page.storageChanged();
    tab.save('kept');
    expect(saved()).toBe('kept');
  });

  it('a page out of view saves too, in the order of the changes, once it is given a share of the lock', async () => {
    const { open, saved } = fakeBrowser();
    const tab = await open();
    tab.hide(true);
    tab.save('one');
    tab.save('two');
    expect(saved()).toBeUndefined();
    await settled();
    expect(saved()).toBe('two');
  });

  it('a page that comes into view again saves at once, after what still waited', async () => {
    const { open, saved } = fakeBrowser();
    const tab = await open();
    tab.hide(true);
    tab.hide(false);
    tab.hide(false); // nothing more to ask for
    tab.save('waits');
    expect(saved()).toBeUndefined();
    await settled();
    expect(saved()).toBe('waits');
    tab.save('at once');
    expect(saved()).toBe('at once');
  });

  it('saves nothing before the session is asked for', async () => {
    const write = vi.fn();
    const page = new PageVisit();
    page.shown();
    page.storageChanged();
    page.writer()(write);
    await settled();
    expect(write).not.toHaveBeenCalled();
  });

  it('saves nothing without storage, or with one that cannot keep the visit, and does not throw', async () => {
    const storage = fakeStorage();
    for (const locks of [fakeLocks(), undefined]) {
      for (const page of [{ locks }, { locks, storage: { ...storage, setItem: boom } }, { locks, storage: { ...storage, setItem: boom, getItem: boom } }]) {
        const write = vi.fn();
        const visit = new PageVisit();
        await visit.begin(page);
        visit.writer()(write);
        visit.shown();
        await settled();
        expect(write).not.toHaveBeenCalled();
      }
    }
  });
});

const refused: Locks = { request: () => Promise.reject(new Error('SecurityError')) };

/** A browser without Web Locks: its pages take their locks from its IndexedDB, or find none there either. */
const WITHOUT: { name: string; pages: () => () => Pick<VisitPage, 'locks' | 'fallback'> }[] = [
  {
    name: 'no Web Locks',
    pages: () => {
      const factory = fakeIndexedDB();
      return () => ({ fallback: transactionLocks(factory) });
    },
  },
  {
    name: 'Web Locks that are refused',
    pages: () => {
      const factory = fakeIndexedDB();
      return () => ({ locks: refused, fallback: transactionLocks(factory) });
    },
  },
  { name: 'neither Web Locks nor IndexedDB', pages: () => () => ({}) },
  { name: 'neither lock given', pages: () => () => ({ locks: refused, fallback: refused }) },
];

describe.each(WITHOUT)('a browser with $name', ({ pages }) => {
  function fakeTabs() {
    const storage = fakeStorage();
    const page = pages();
    const clear = () => clearOwnKeys(storage);
    async function open(visit = new PageVisit()) {
      const view = { hidden: false };
      const own = { storage, ...page(), hidden: () => view.hidden };
      await visit.begin(own);
      const save = visit.writer();
      return {
        visit,
        save: (value: string, key = 'vh.saved') => save(() => storage.setItem(key, value)),
        hide: (hidden: boolean) => {
          view.hidden = hidden;
          visit.shown();
        },
        signOut: () => visit.signOut(own, clear),
      };
    }
    return { storage, open, saved: () => storage.data['vh.saved'] };
  }

  it('saves what a visit changes, in view and out of it, in the order of the changes', async () => {
    const { storage, open, saved } = fakeTabs();
    const first = await open();
    const id = storage.data[VISIT_KEY];
    const second = await open();
    expect(storage.data[VISIT_KEY]).toBe(id);
    first.save('one');
    first.save('two');
    await settled();
    expect(saved()).toBe('two');
    second.hide(true);
    second.save('three');
    await settled();
    expect(saved()).toBe('three');
    second.hide(false);
    second.save('four', 'vh.other');
    await settled();
    expect(storage.data['vh.other']).toBe('four');
  });

  it('is one visit for two pages that load at the same moment', async () => {
    const { open, saved } = fakeTabs();
    const tabs = await Promise.all([open(), open()]);
    for (const tab of tabs) tab.visit.storageChanged();
    tabs[0].save('first');
    tabs[1].save('second', 'vh.other');
    await settled();
    expect(saved()).toBe('first');
  });

  it('writes nothing for a visit signed out in another tab, and leaves what the next one saved', async () => {
    const { storage, open, saved } = fakeTabs();
    const old = await open();
    const tab = await open();
    await tab.signOut();
    old.save('before it was heard of');
    old.visit.storageChanged();
    old.save('after');
    await settled();
    expect(storage.data).toEqual({});

    const next = await open();
    next.save('new');
    old.save('late');
    old.hide(false);
    await settled();
    expect(saved()).toBe('new');
  });

  it('drops what still waits when its own page signs out, which saves again after the next sign in', async () => {
    const { storage, open, saved } = fakeTabs();
    const tab = await open();
    tab.save('just before');
    await tab.signOut();
    tab.save('late');
    await settled();
    expect(storage.data).toEqual({});
    (await open(tab.visit)).save('new');
    tab.save('later');
    await settled();
    expect(saved()).toBe('new');
  });
});

describe('a save of a browser without Web Locks', () => {
  it('whose lock is refused is made with the next change, in their order', async () => {
    const idb = transactionLocks(fakeIndexedDB())!;
    let refuse = false;
    const flaky: Locks = { brief: true, request: (...asked) => (refuse ? refused.request(...asked) : idb.request(...asked)) };
    const storage = fakeStorage();
    const visit = new PageVisit();
    await visit.begin({ storage, fallback: flaky });
    const save = visit.writer();
    refuse = true;
    save(() => storage.setItem('vh.saved', 'first'));
    await settled();
    expect(storage.data['vh.saved']).toBeUndefined();
    refuse = false;
    save(() => storage.setItem('vh.saved', `${storage.data['vh.saved']}, then second`));
    await settled();
    expect(storage.data['vh.saved']).toBe('first, then second');
  });

  it('that has begun is finished before a sign out in another tab clears', async () => {
    const factory = fakeIndexedDB();
    const storage = fakeStorage();
    const old = new PageVisit();
    await old.begin({ storage, fallback: transactionLocks(factory) });
    const tab = new PageVisit();
    await tab.begin({ storage, fallback: transactionLocks(factory) });
    let out: Promise<void> | undefined;
    old.writer()(() => {
      // The other tab signs out between the look for the visit and the write.
      out = tab.signOut({ storage, fallback: transactionLocks(factory) }, () => clearOwnKeys(storage));
      storage.setItem('vh.saved', 'had begun');
    });
    await settled();
    await out;
    expect(storage.data).toEqual({});
  });
});

describe('signing out', () => {
  it('waits for a tab in view to hear of it, whose last save is cleared too', async () => {
    const { storage, locks, clear, open } = fakeBrowser();
    const old = await open();
    const tab = await open();
    const out = vi.fn();
    void tab.page.signOut({ storage, locks }, clear).then(out);
    await settled();
    expect(storage.data[VISIT_KEY]).toBeUndefined(); // what the old tab is told of
    old.save('a save that had begun');
    expect(out).not.toHaveBeenCalled();

    old.page.storageChanged();
    await settled();
    expect(out).toHaveBeenCalledOnce();
    expect(storage.data).toEqual({});
    old.save('late');
    old.hide(false);
    old.save('late');
    await settled();
    expect(storage.data).toEqual({});
  });

  it('does not wait for a tab out of view, whose saves are dropped when it is given its share', async () => {
    const { storage, locks, clear, open } = fakeBrowser();
    const old = await open();
    old.hide(true);
    const tab = await open();
    const out = tab.page.signOut({ storage, locks }, clear);
    old.save('late');
    await out;
    expect(storage.data).toEqual({});
    old.save('later');
    old.hide(false);
    await settled();
    old.save('and later');
    await settled();
    expect(storage.data).toEqual({});
  });

  it('is over for the page itself at once', async () => {
    const { storage, locks, clear, open } = fakeBrowser();
    const tab = await open();
    const out = tab.page.signOut({ storage, locks }, clear);
    tab.save('late');
    await out;
    tab.save('late');
    await settled();
    expect(storage.data).toEqual({});
  });

  it.each(['nobody has signed in since', 'somebody has signed in since'])(
    'ends the visit for a page whose session was still being read, when %s',
    async (since) => {
      const { storage, locks, clear, open } = fakeBrowser();
      const late = await open(); // it has asked for the session, and the answer is on its way
      const tab = await open();
      const out = tab.page.signOut({ storage, locks }, clear);
      late.page.storageChanged();
      await out;
      if (since.startsWith('somebody')) (await open()).save('new');
      const kept = { ...storage.data };
      late.page.writer()(() => storage.setItem('vh.saved', 'late'));
      await settled();
      expect(storage.data).toEqual(kept);
    },
  );

  it('leaves a page that loads meanwhile waiting, which then starts a visit of its own', async () => {
    const { storage, locks, clear, open, saved } = fakeBrowser();
    const old = await open();
    const id = storage.data[VISIT_KEY];
    const out = new PageVisit().signOut({ storage, locks }, clear);
    const next = open();
    await settled();
    expect(storage.data[VISIT_KEY]).toBeUndefined();
    old.page.storageChanged();
    await out;
    (await next).save('new');
    expect(saved()).toBe('new');
    expect(storage.data[VISIT_KEY]).not.toBe(id);
    old.save('late');
    await settled();
    expect(saved()).toBe('new');
  });

  it('a page that signs in again without a reload saves in the new visit, its views of the old one do not', async () => {
    const { storage, locks, clear, open, saved } = fakeBrowser();
    const old = await open();
    await old.page.signOut({ storage, locks }, clear);
    const next = await open(old.page);
    old.save('late');
    await settled();
    expect(saved()).toBeUndefined();
    next.save('new');
    expect(saved()).toBe('new');
  });

  it('clears without locks, and when the lock or the storage throws', async () => {
    for (const page of [{}, { locks: refused }, { locks: fakeLocks(), storage: { ...fakeStorage(), removeItem: boom } }]) {
      const clear = vi.fn();
      await new PageVisit().signOut(page, clear);
      expect(clear).toHaveBeenCalledOnce();
    }
  });
});

describe('a page with no session', () => {
  it('leaves its visit and keeps nobody waiting', async () => {
    const { storage, locks, clear, open, saved } = fakeBrowser();
    const tab = await open();
    tab.page.leave();
    tab.save('late');
    await settled();
    expect(saved()).toBeUndefined();
    await new PageVisit().signOut({ storage, locks }, clear);
    expect(storage.data).toEqual({});
  });
});
