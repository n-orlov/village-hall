// The signed-in visit a page belongs to: from a sign in to the sign out that ends it, over every tab of this browser.
// Signing out removes what the app saved here (`clearOwnKeys`), but a tab left open, or an answer still on its way, can
// outlive it, and by then somebody may have signed in and saved anew. A look at the saved values cannot tell that apart.
//
// So each visit has a random id under `vh.visit`. The first page to load the session makes it and the later ones join it.
// Signing out removes it with every other `vh.*` key, and the next sign in makes another. A writer keeps the check
// `running` gives it and writes only while that is true (backlogCollapse.ts).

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
   * The page has loaded its session: it joins the visit running now, or starts one. `before` is `storedVisit` as it was
   * when the session was asked for: if that visit has ended since, the answer is of the ended session and nothing is joined.
   */
  join(storage: ViewStorage | undefined, before: string | null): void {
    this.visit = { id: null };
    const now = storedVisit(storage);
    if (before !== null && now !== before) return;
    const id = now ?? randomId();
    try {
      if (now === null) storage?.setItem(VISIT_KEY, id);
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
}

/** This page's own. */
export const pageVisit = new PageVisit();
