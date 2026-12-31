// The collapsed groups of the Backlog (PRD R1, SPEC 11 Collapsed Backlog groups), remembered in this browser under
// `vh.view.v1.backlog-collapsed` as `{"v":1,"collapsed":["<slug>", …]}`. It is no filter: it is apart from the view's
// saved query, it does not expire and it is not synced. Signing out removes it with every other `vh.*` key.
//
// - What this tab holds is what it draws: it is loaded once and does not follow another tab live.
// - A change is written at once over a fresh read of the storage, so it keeps what another tab saved for other groups.
// - A slug goes only when the accepted read of the open initiatives lacks it and no group of it is drawn. Until the
//   view says which groups it draws (`draw`), none counts as not drawn.
// - Bad storage never breaks the view: a value that cannot be used and a storage that throws on reading mean that all
//   groups are expanded; when writing fails the changes hold until the view is left.

import { VIEW_STATE_VERSION, viewKey, type ViewStorage } from './viewState';

export const BACKLOG_COLLAPSED_KEY = viewKey('backlog-collapsed');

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

/** The saved slugs; throws what the storage throws. */
function read(storage: ViewStorage): Set<string> {
  return new Set(parseCollapsed(storage.getItem(BACKLOG_COLLAPSED_KEY)));
}

export class BacklogCollapse {
  /** Each collapsed slug, with how many initiative reads had started when this tab loaded or collapsed it. */
  private readonly since = new Map<string, number>();
  private begun = 0;
  private accepted = 0;
  private open: ReadonlySet<string> = new Set();
  private drawn: ReadonlySet<string> | undefined;

  constructor(
    private readonly storage: ViewStorage | undefined,
    private readonly onChange: (collapsed: ReadonlySet<string>) => void = () => undefined,
  ) {
    try {
      if (storage) for (const slug of read(storage)) this.since.set(slug, 0);
    } catch {
      // A storage that cannot be read: every group is expanded.
    }
  }

  /** The slugs of the collapsed groups, those of groups that are not drawn included. */
  get collapsed(): ReadonlySet<string> {
    return new Set(this.since.keys());
  }

  collapse(slugs: readonly string[]): void {
    for (const slug of slugs) if (!this.since.has(slug)) this.since.set(slug, this.begun);
    this.changed((saved) => slugs.forEach((slug) => saved.add(slug)));
  }

  expand(slugs: readonly string[]): void {
    for (const slug of slugs) this.since.delete(slug);
    this.changed((saved) => slugs.forEach((slug) => saved.delete(slug)));
  }

  toggle(slug: string): void {
    if (this.since.has(slug)) this.expand([slug]);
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
    const gone = [...this.since]
      .filter(([slug, since]) => this.accepted > since && !this.open.has(slug) && !drawn.has(slug))
      .map(([slug]) => slug);
    if (gone.length > 0) this.expand(gone);
  }

  private changed(change: (saved: Set<string>) => void): void {
    this.save(change);
    this.onChange(this.collapsed);
  }

  private save(change: (saved: Set<string>) => void): void {
    try {
      if (!this.storage) return;
      const saved = read(this.storage); // throws: what other tabs saved is unknown, so nothing is written over it
      change(saved);
      this.storage.setItem(BACKLOG_COLLAPSED_KEY, JSON.stringify({ v: VIEW_STATE_VERSION, collapsed: [...saved] }));
    } catch {
      // Private mode or a full quota: the view works, it just does not remember.
    }
  }
}
