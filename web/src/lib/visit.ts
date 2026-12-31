// The signed-in visit a page belongs to: from a sign in to the sign out that ends it, over every tab of this browser.
// Signing out removes what the app saved here (`clearOwnKeys`), but a tab left open, or an answer still on its way, can
// outlive it, and by then somebody may have signed in and saved anew. A look at the saved values cannot tell that apart.
//
// So each visit has a random id under `vh.visit`. The first page to ask for its session makes it and the later ones join
// it. Signing out removes it with every other `vh.*` key, so the next visit has another. A writer keeps the check
// `running` gives it, asks it before each save and saves in the same turn, so that nothing of this page comes between the
// two and no save waits for anything (backlogCollapse.ts). Another tab can still sign out between the check and the write:
// `localStorage` offers no way to exclude that.

import type { ViewStorage } from './viewState';

export const VISIT_KEY = 'vh.visit';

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

/** The visit this page belongs to. */
export class PageVisit {
  // An object of its own for each visit joined: the checks handed out during an earlier one keep that one.
  private visit: { id: string | null } = { id: null };

  /**
   * The page is about to ask for its session: it joins the visit running now, or starts one. Before, not after: when
   * somebody signs out in another tab while the answer is on its way, the page is then in the visit that has ended.
   */
  begin(storage: ViewStorage | undefined): void {
    this.visit = { id: null };
    try {
      if (!storage) return;
      let id = storage.getItem(VISIT_KEY);
      if (id === null) storage.setItem(VISIT_KEY, (id = randomId()));
      this.visit.id = id;
    } catch {
      // Private mode or a full quota: no visit is joined, so nothing is saved.
    }
  }

  /**
   * Another tab changed a key (a `storage` event). An id that takes the place of this page's own is no sign out, which
   * removes it first: two tabs that loaded together each made one, and the later one stands for both.
   */
  replaced({ key, oldValue, newValue }: Pick<StorageEvent, 'key' | 'oldValue' | 'newValue'>): void {
    if (key === VISIT_KEY && oldValue !== null && oldValue === this.visit.id && newValue !== null) this.visit.id = newValue;
  }

  /** The check whether the visit this page is in now is still running: false for good once somebody has signed out of it. */
  running(storage: ViewStorage | undefined): () => boolean {
    const visit = this.visit;
    return () => visit.id !== null && storedVisit(storage) === visit.id;
  }

  /** Signing out ends the visit for every tab. Call it before the storage is cleared: what is saved until now goes then. */
  end(storage: ViewStorage | undefined): void {
    this.visit.id = null;
    try {
      storage?.removeItem(VISIT_KEY);
    } catch {
      // A storage that throws holds nothing of ours.
    }
  }
}

/** This page's own. */
export const pageVisit = new PageVisit();
