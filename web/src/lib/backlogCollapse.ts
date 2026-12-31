// The collapsed groups of the Backlog (PRD R1, SPEC 11 Collapsed Backlog groups), remembered in this browser under
// `vh.view.v1.backlog-collapsed` as `{"v":1,"collapsed":["<slug>", …]}`. It is no filter: it is apart from the view's
// saved query, it does not expire and it is not synced. Signing out removes it with every other `vh.*` key.
//
// - What this tab holds is what it draws: it is loaded once and does not follow another tab live.
// - A change is written at once over a fresh read of the storage, so it keeps what another tab saved for other groups.
// - A slug goes only when the accepted read of the open initiatives lacks it and no group of it is drawn. Until the
//   view says which groups it draws (`draw`), none counts as not drawn.
// - Such a drop takes from the storage only the save this tab knows. The list of slugs cannot tell a slug that another
//   tab expanded and collapsed again from one left alone, so each save of a slug has an id of its own, kept apart under
//   `vh.view.v1.backlog-collapsed-saves` as `{"v":1,"saves":{"<slug>":"<id>"}}`.
// - Nothing is written once the signed-in visit the view was opened in has ended (visit.ts), in this tab or in another:
//   work still out at sign-out (a quick-add or bulk answer, a read of the open initiatives) neither writes a key back nor
//   changes what a later visit saved. A save that has begun is finished before the sign out clears the storage.
//   Expanding and dropping write only when they take something from what is saved.
// - Bad storage never breaks the view: a value that cannot be used and a storage that throws on reading mean that all
//   groups are expanded; when writing fails the changes hold until the view is left.

import { VIEW_STATE_VERSION, viewKey, type ViewStorage } from './viewState';
import { randomId } from './visit';

export const BACKLOG_COLLAPSED_KEY = viewKey('backlog-collapsed');
export const BACKLOG_COLLAPSED_SAVES_KEY = viewKey('backlog-collapsed-saves');

/** The slugs a stored value holds; none for a value that is absent, malformed or of another version. */
export function parseCollapsed(raw: string | null): string[] {
  if (raw === null) return [];
  try {
    const value: unknown = JSON.parse(raw);
    const { v, collapsed } = (value ?? {}) as { v?: unknown; collapsed?: unknown };
    if (v !== VIEW_STATE_VERSION || !Array.isArray(collapsed)) return [];
    return collapsed.every((slug) => typeof slug === 'string') ? collapsed : [];
  } catch {
    return [];
  }
}

/** The id of each slug's save; none for a value that cannot be used. */
export function parseSaves(raw: string | null): Map<string, unknown> {
  try {
    const { v, saves } = JSON.parse(raw ?? '{}') as { v?: unknown; saves: object };
    return new Map(v === VIEW_STATE_VERSION ? Object.entries(saves) : []);
  } catch {
    return new Map();
  }
}

/** What is saved. */
interface Saved {
  slugs: Set<string>;
  /** The id of the save of each slug; a slug saved without one has none. */
  saves: Map<string, unknown>;
}

/** Reads what is saved; throws what the storage throws. */
function read(storage: ViewStorage): Saved {
  return {
    slugs: new Set(parseCollapsed(storage.getItem(BACKLOG_COLLAPSED_KEY))),
    saves: parseSaves(storage.getItem(BACKLOG_COLLAPSED_SAVES_KEY)),
  };
}

/** What this tab knows of a slug it holds collapsed. */
interface Held {
  /** How many initiative reads had started when this tab loaded or collapsed it. */
  since: number;
  /** The id of the save this tab loaded or made. */
  save: unknown;
}

/** Takes the slugs from what is saved; false when none of them was there, so that there is nothing to write. */
function forget(saved: Saved, slugs: readonly string[]): boolean {
  let found = false;
  for (const slug of slugs) {
    const listed = saved.slugs.delete(slug);
    found = saved.saves.delete(slug) || listed || found;
  }
  return found;
}

/** Saves a slug held here, as a save of its own. */
function saveSlug(saved: Saved, slug: string, held: Held): void {
  held.save = randomId();
  saved.slugs.add(slug);
  saved.saves.set(slug, held.save);
}

export class BacklogCollapse {
  private readonly held = new Map<string, Held>();
  private begun = 0;
  private accepted = 0;
  private open: ReadonlySet<string> = new Set();
  private drawn: ReadonlySet<string> | undefined;

  constructor(
    private readonly storage: ViewStorage | undefined,
    private readonly onChange: (collapsed: ReadonlySet<string>) => void = () => undefined,
    /** Runs each save as long as the signed-in visit the view was opened in is running (`PageVisit.writer`). */
    private readonly inVisit: (save: () => void) => void = (save) => save(),
  ) {
    try {
      if (!storage) return;
      const { slugs, saves } = read(storage);
      for (const slug of slugs) this.held.set(slug, { since: 0, save: saves.get(slug) });
    } catch {
      // A storage that cannot be read: every group is expanded.
    }
  }

  /** The slugs of the collapsed groups, those of groups that are not drawn included. */
  get collapsed(): ReadonlySet<string> {
    return new Set(this.held.keys());
  }

  collapse(slugs: readonly string[]): void {
    const fresh = new Map<string, Held>();
    for (const slug of slugs) if (!this.held.has(slug)) fresh.set(slug, { since: this.begun, save: undefined });
    fresh.forEach((held, slug) => this.held.set(slug, held));
    const all = slugs.map((slug) => ({ slug, held: this.held.get(slug)! }));
    this.changed((saved) => {
      // What was collapsed here and is still saved is no new save: the one there may be another tab's.
      for (const { slug, held } of all) if (fresh.has(slug) || !saved.slugs.has(slug)) saveSlug(saved, slug, held);
      return true;
    });
  }

  expand(slugs: readonly string[]): void {
    for (const slug of slugs) this.held.delete(slug);
    this.changed((saved) => forget(saved, slugs));
  }

  toggle(slug: string): void {
    if (this.held.has(slug)) this.expand([slug]);
    else this.collapse([slug]);
  }

  /** A read of the open initiatives starts: hand the number returned to `takeRead` if it succeeds. */
  beginRead(): number {
    this.begun += 1;
    return this.begun;
  }

  /**
   * A read succeeded with the slugs of the open initiatives. It is accepted unless one started later has been
   * accepted; the answer says whether it was. A read that fails is not reported: it changes nothing.
   */
  takeRead(started: number, open: readonly string[]): boolean {
    if (started <= this.accepted) return false;
    this.accepted = started;
    this.open = new Set(open);
    this.drop();
    return true;
  }

  /** The slugs of the groups drawn now; not to be called while the tasks are still to be read. */
  draw(slugs: readonly string[]): void {
    this.drawn = new Set(slugs);
    this.drop();
  }

  private drop(): void {
    const drawn = this.drawn;
    if (drawn === undefined) return;
    // A read counts for a slug only if it started after the slug was loaded or collapsed here.
    const gone = [...this.held].filter(
      ([slug, { since }]) => this.accepted > since && !this.open.has(slug) && !drawn.has(slug),
    );
    if (gone.length === 0) return;
    for (const [slug] of gone) this.held.delete(slug);
    // Another id: another tab saved the slug since, and its save stays.
    this.changed((saved) => forget(saved, gone.filter(([slug, held]) => saved.saves.get(slug) === held.save).map(([slug]) => slug)));
  }

  /** `change` runs over what is saved then, which can be after the next change here when the page is out of view. */
  private changed(change: (saved: Saved) => boolean): void {
    this.inVisit(() => this.save(change));
    this.onChange(this.collapsed);
  }

  private save(change: (saved: Saved) => boolean): void {
    try {
      if (!this.storage) return;
      const saved = read(this.storage); // throws: what other tabs saved is unknown, so nothing is written over it
      if (!change(saved)) return;
      const saves = Object.fromEntries(saved.saves);
      this.storage.setItem(BACKLOG_COLLAPSED_SAVES_KEY, JSON.stringify({ v: VIEW_STATE_VERSION, saves }));
      this.storage.setItem(BACKLOG_COLLAPSED_KEY, JSON.stringify({ v: VIEW_STATE_VERSION, collapsed: [...saved.slugs] }));
    } catch {
      // Private mode or a full quota: the view works, it just does not remember.
    }
  }
}
