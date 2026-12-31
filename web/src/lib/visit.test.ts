import { describe, expect, it } from 'vitest';
import { clearOwnKeys } from './storageMigration';
import { PageVisit, randomId, storedVisit, VISIT_KEY } from './visit';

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
type Fake = ReturnType<typeof fakeStorage>;
const boom = (): never => {
  throw new Error('SecurityError');
};

/** A page that asks for its session now. */
function load(storage: Fake, page = new PageVisit()) {
  page.begin(storage);
  return page;
}

describe('randomId', () => {
  it('is another one each time', () => {
    expect(randomId()).toMatch(/^\d+-\d+$/);
    expect(randomId()).not.toBe(randomId());
  });
});

describe('storedVisit', () => {
  it('is the id under vh.visit, and null when there is none, no storage or one that throws', () => {
    expect(VISIT_KEY).toBe('vh.visit');
    expect(storedVisit(fakeStorage({ 'vh.visit': '1-2' }))).toBe('1-2');
    expect(storedVisit(fakeStorage())).toBeNull();
    expect(storedVisit(undefined)).toBeNull();
    expect(storedVisit({ ...fakeStorage(), getItem: boom })).toBeNull();
  });
});

describe('PageVisit', () => {
  it('runs in no visit before the session is asked for', () => {
    expect(new PageVisit().running(fakeStorage())()).toBe(false);
  });

  it('the first page starts the visit, and a second tab and a reload join it', () => {
    const storage = fakeStorage();
    const first = load(storage);
    const id = storage.data[VISIT_KEY];
    expect(id).toMatch(/^\d+-\d+$/);
    const second = load(storage);
    expect(storage.data[VISIT_KEY]).toBe(id);
    expect([first, second].map((page) => page.running(storage)())).toEqual([true, true]);
  });

  it('ends for every tab at sign out, and stays ended for them when somebody signs in again', () => {
    const storage = fakeStorage();
    const checks = [load(storage), load(storage)].map((page) => page.running(storage));
    clearOwnKeys(storage);
    expect(storage.data).toEqual({});
    expect(checks.map((check) => check())).toEqual([false, false]);
    const next = load(storage).running(storage);
    expect(checks.map((check) => check())).toEqual([false, false]);
    expect(next()).toBe(true);
  });

  it('a page that signs in again without a reload is in the new visit, its checks of the old one are not', () => {
    const storage = fakeStorage();
    const page = load(storage);
    const old = page.running(storage);
    clearOwnKeys(storage);
    load(storage, page);
    expect(old()).toBe(false);
    expect(page.running(storage)()).toBe(true);
  });

  it.each(['nobody has signed in since', 'somebody has signed in since'])(
    'a page still waiting for its session when somebody signs out in another tab is in no running visit, and %s',
    (since) => {
      const storage = fakeStorage();
      const waiting = load(storage);
      clearOwnKeys(storage);
      if (since.startsWith('somebody')) load(storage);
      const kept = { ...storage.data };
      expect(waiting.running(storage)()).toBe(false); // the answer has come and a view is opened
      expect(storage.data).toEqual(kept);
    },
  );

  it('signing out ends the visit for this page and every other one, before anything else is cleared', () => {
    const storage = fakeStorage({ 'vh.theme': 'dark' });
    const page = load(storage);
    const checks = [page, load(storage)].map((one) => one.running(storage));
    page.end(storage);
    expect(checks.map((check) => check())).toEqual([false, false]);
    expect(storage.data).toEqual({ 'vh.theme': 'dark' });
  });

  it('signing out ends the visit for this page also when its id cannot be removed, or there is no storage', () => {
    const stuck = { ...fakeStorage(), removeItem: boom };
    const page = load(stuck);
    const check = page.running(stuck);
    expect(check()).toBe(true);
    page.end(stuck);
    expect(check()).toBe(false);
    expect(() => new PageVisit().end(undefined)).not.toThrow();
  });

  it('is in no visit with a storage that is absent or throws, and does not throw', () => {
    const full = { ...fakeStorage(), setItem: boom };
    for (const storage of [undefined, full, { ...full, getItem: boom }]) {
      const page = new PageVisit();
      page.begin(storage);
      expect(page.running(storage)()).toBe(false);
    }
  });

  it('keeps the id of the running visit when reading it throws', () => {
    const storage = fakeStorage({ [VISIT_KEY]: '1-2' });
    const page = new PageVisit();
    page.begin({ ...storage, getItem: boom });
    expect(page.running(storage)()).toBe(false);
    expect(storage.data).toEqual({ [VISIT_KEY]: '1-2' });
  });

  it('a visit that could not be saved is not taken up when one is saved later', () => {
    const storage = fakeStorage();
    const page = new PageVisit();
    page.begin({ ...storage, setItem: boom });
    const check = page.running(storage);
    load(storage);
    expect(check()).toBe(false);
  });

  it('two tabs that started a visit each at the same moment end up in the later one', () => {
    const storage = fakeStorage();
    const first = load(storage);
    const check = first.running(storage);
    const oldValue = storage.data[VISIT_KEY]!;
    storage.data[VISIT_KEY] = '1-2';
    expect(check()).toBe(false);
    first.replaced({ key: VISIT_KEY, oldValue, newValue: '1-2' });
    expect(check()).toBe(true);
  });

  it.each([
    ['a sign out', (id: string) => ({ key: VISIT_KEY, oldValue: id, newValue: null })],
    ['a sign in after a sign out', () => ({ key: VISIT_KEY, oldValue: null, newValue: '1-2' })],
    ["the replacement of another visit's id", () => ({ key: VISIT_KEY, oldValue: '3-4', newValue: '1-2' })],
    ['another key', (id: string) => ({ key: 'vh.theme', oldValue: id, newValue: '1-2' })],
  ])('%s in another tab does not move this page to the visit stored then', (_, event) => {
    const storage = fakeStorage();
    const page = load(storage);
    const check = page.running(storage);
    const id = storage.data[VISIT_KEY]!;
    storage.data[VISIT_KEY] = '1-2';
    page.replaced(event(id));
    expect(check()).toBe(false);
  });

  it('a page in no visit does not take up one that starts in another tab', () => {
    const page = new PageVisit();
    page.replaced({ key: VISIT_KEY, oldValue: null, newValue: '1-2' });
    expect(page.running(fakeStorage({ [VISIT_KEY]: '1-2' }))()).toBe(false);
  });
});
