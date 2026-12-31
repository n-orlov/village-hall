// The signed-in visit a page belongs to: from a sign in to the sign out that ends it, over every tab of this browser.
// Signing out removes what the app saved here (`clearOwnKeys`), but a tab left open, or an answer still on its way, can
// outlive it. A page must not write its old work back then, nor over what the next visit saved.
//
// - Each visit has a random id under `vh.visit`. The first page to ask for its session makes it, the later ones join it.
//   Signing out removes it with every other `vh.*` key, so the next visit has another.
// - Reading the id and then writing is not enough: a sign out in another tab can come between the two, and a tab sees
//   another tab's change to the storage some time after it was made. So a page writes only while it has a share of the
//   browser-wide lock `vh.visit` (Web Locks), and signing out clears the storage only when it has the lock alone.
// - A page keeps its share while it is in view, so a click is saved at once. The end of the visit reaches it as a
//   `storage` event, on which it lets go for good. A page out of view has no share, since the system may stop it for as
//   long as it likes and signing out would wait for it: it asks for one for each write.
// - A page without Web Locks takes its locks from IndexedDB (transactionLocks.ts). One of those lasts only as long as
//   what runs under it, so such a page asks for one for each write, in view or not. A browser that offers neither saves
//   with no lock: what has landed after the sign out is still dropped, but nothing keeps another tab out of a save.

import type { ViewStorage } from './viewState';

export const VISIT_KEY = 'vh.visit';
/** The lock over what a visit saves: shared by the pages that write, alone for the sign out that clears. */
export const VISIT_LOCK = 'vh.visit';
/** The lock that lets one page at a time look for the visit's id and make it. */
export const START_LOCK = 'vh.visit-start';

/** The slice of `navigator.locks` used here: tests pass a fake. */
export interface Locks {
  request: (name: string, options: { mode: 'shared' | 'exclusive' }, granted: () => unknown) => Promise<unknown>;
  /** A lock of these lasts only as long as `granted` runs: what that returns cannot keep it. */
  brief?: boolean;
}

/** What a visit needs from the page. Without storage nothing is saved. */
export interface VisitPage {
  storage?: ViewStorage;
  locks?: Locks;
  /** What stands in for `locks` where the page has none. */
  fallback?: Locks;
  /** Whether the page is out of view. */
  hidden?: () => boolean;
}

/** No lock at all, for a browser that offers none: what is asked for runs at once. */
const NO_LOCKS: Locks = {
  brief: true,
  request: async (_name, _options, granted) => {
    granted();
  },
};

/** The locks a page can use, the best first; the last can always be had. */
function locksOf({ locks, fallback }: VisitPage): Locks[] {
  return [locks, fallback, NO_LOCKS].filter((one) => one !== undefined);
}

/** Runs `clear` alone, under the first of the locks that is given. */
function alone([locks = NO_LOCKS, ...others]: Locks[], clear: () => void): Promise<unknown> {
  return locks.request(VISIT_LOCK, { mode: 'exclusive' }, clear).catch(() => alone(others, clear));
}

/** Random, so that no two are the same, whichever tab makes them (`randomUUID` is missing on a plain http page). */
export function randomId(): string {
  return crypto.getRandomValues(new Uint32Array(2)).join('-');
}

/** The id of the visit running now; null when there is none, or when the storage is absent or throws. */
export function storedVisit(storage: ViewStorage | undefined): string | null {
  try {
    return storage?.getItem(VISIT_KEY) ?? null;
  } catch {
    return null;
  }
}

/** Makes the id of a new visit; one that cannot be saved is found missing when it is looked for. */
function startVisit(storage: ViewStorage | undefined): string {
  const id = randomId();
  try {
    storage?.setItem(VISIT_KEY, id);
  } catch {
    // Private mode or a full quota: nothing is saved.
  }
  return id;
}

/** One visit as one page has it. */
class Visit {
  private id: string | null = null;
  private over = false;
  private locks = NO_LOCKS;
  /** Gives the page's share of the lock back; undefined while it has none. */
  private release: (() => void) | undefined;
  private waiting: (() => void)[] = [];

  constructor(private readonly page: VisitPage) {}

  /** Joins the visit running now, or starts one. */
  async start(): Promise<void> {
    for (const locks of locksOf(this.page)) {
      this.locks = locks;
      await this.join().catch(() => undefined);
      if (this.id !== null) return;
    }
  }

  /** Looks for the visit's id, or makes it, while no other page does. */
  private join(): Promise<unknown> {
    const join = () => (this.id = storedVisit(this.page.storage) ?? startVisit(this.page.storage));
    // A brief lock is over before the share asked for under it could be given: the id is looked for and made alone.
    if (this.locks.brief) return this.locks.request(VISIT_LOCK, { mode: 'exclusive' }, join);
    return this.locks.request(START_LOCK, { mode: 'exclusive' }, () => this.share(join));
  }

  /** Runs `write` if the visit is running: now when the page has its share, else once it is given one. */
  write(write: () => void): void {
    if (this.release) {
      write();
    } else if (!this.over) {
      this.waiting.push(write);
      void this.share();
    }
  }

  /** The page came into view or went out of it. */
  shown(): void {
    if (this.page.hidden?.()) this.letGo();
    else if (!this.over && !this.release) void this.share();
  }

  /** The storage changed in another tab: without this visit's id there, somebody has signed out of it. */
  check(): void {
    if (this.id !== null && storedVisit(this.page.storage) !== this.id) this.end();
  }

  /** The visit is over for this page, for good. */
  end(): void {
    this.over = true;
    this.waiting = [];
    this.letGo();
  }

  private letGo(): void {
    this.release?.();
    this.release = undefined;
  }

  /** Asks for a share of the lock; comes back when it is given, or when it cannot be. */
  private share(first: () => void = () => undefined): Promise<void> {
    return new Promise((done) => {
      const given = () => {
        first();
        done();
        return this.shared();
      };
      this.locks
        .request(VISIT_LOCK, { mode: 'shared' }, given)
        .catch(() => undefined)
        .finally(done);
    });
  }

  /** The page has a share: what was waiting is written, in its order. The promise returned keeps the share until `letGo`. */
  private shared(): Promise<void> | undefined {
    this.check();
    for (const write of this.waiting.splice(0)) write();
    if (this.over || this.release || this.locks.brief || this.page.hidden?.()) return undefined;
    return new Promise((release) => (this.release = release));
  }
}

/** The visit this page belongs to. */
export class PageVisit {
  // Another one for each session loaded: a writer handed out during an earlier one keeps that one.
  private visit: Visit | undefined;

  /**
   * The page is about to ask for its session. It joins the visit before, not after: when somebody signs out while the
   * answer is on its way, the page is then in the visit that has ended.
   */
  async begin(page: VisitPage): Promise<void> {
    this.leave();
    this.visit = new Visit(page);
    await this.visit.start();
  }

  /** There is no session after all, or not any more. */
  leave(): void {
    this.visit?.end();
    this.visit = undefined;
  }

  /** Runs what it is given as long as the visit this page is in now is running, and drops it afterwards. */
  writer(): (write: () => void) => void {
    const visit = this.visit;
    return (write) => visit?.write(write);
  }

  shown(): void {
    this.visit?.shown();
  }

  storageChanged(): void {
    this.visit?.check();
  }

  /** Signing out: ends the visit in every tab, waits until none of them can write any more, and then runs `clear`. */
  async signOut(page: VisitPage, clear: () => void): Promise<void> {
    this.leave();
    // Asked for before the id goes: a page that loads now waits behind this and does not start the next visit too early.
    const cleared = alone(locksOf(page), clear);
    try {
      page.storage?.removeItem(VISIT_KEY);
    } catch {
      // A storage that throws holds nothing to clear.
    }
    await cleared;
  }
}

/** This page's own. */
export const pageVisit = new PageVisit();
