// The Backlog view's grouping and chips (PRD R5, SPEC 11): the rank-ordered tasks the server returns, grouped by initiative
// in the order they come, and the chip that says why a tile is not ready.
import { chipsToParams, type ChipState } from './chipFilter';
import { errorText, Fetches } from './fetches';
import { applyMove, planMove, replayMoves, type MoveRequest } from './backlogOrder';
import { DEFAULT_BACKLOG_VIEW, type BacklogViewState } from './backlogView';
import type { TaskListItem } from './initiatives';
import type { Live, LiveState } from './live';
import type { Tone } from './presentation';
import { affectsTasks, type TasksApi } from './tasks';

/** The page size of the backlog read: as large as the API allows, so a refresh of a long backlog is one call. */
const BACKLOG_PAGE = '1000';

/**
 * The read of the Backlog under a view state: the open tasks that are ready, in backlog order (initiative creation order, then rank),
 * the chip filter sent to the server. Show not ready asks for `status=open&kind=work&sort=rank` instead (no `ready` limit); Show watch
 * drops the `kind=work` limit too. Show watch alone cannot ask the server for `ready=true` (a watch task is never ready), so it reads
 * the open tasks and `shownInBacklog` keeps the ready ones and the watch ones.
 */
export function backlogQuery(view: BacklogViewState = DEFAULT_BACKLOG_VIEW): URLSearchParams {
  const params = new URLSearchParams({ status: 'open', sort: 'rank', limit: BACKLOG_PAGE });
  if (view.notReady && !view.watch) params.set('kind', 'work');
  if (!view.notReady && !view.watch) params.set('ready', 'true');
  chipsToParams(params, view.chips);
  return params;
}

/**
 * Whether a task the read returned is drawn. The server already limited every read but one: Show watch alone reads the open tasks of
 * either kind, so there only the ready ones and the watch ones are kept.
 */
export function shownInBacklog(task: TaskListItem, view: BacklogViewState): boolean {
  if (!view.watch || view.notReady) return true;
  return task.ready === true || task.kind === 'watch';
}

/** An initiative as `GET /initiatives` lists it, as much as the Backlog needs: its ULID and its slug. */
export interface InitiativeKey {
  id: string;
  slug: string;
}

/** Go's per-rune `strings.ToUpper`/`ToLower`: a rune whose case mapping is more than one rune stays as it is, but U+0130 lowers to `i`. */
function goCase(text: string, upper: boolean): string {
  return [...text]
    .map((rune) => {
      if (!upper && rune === '\u0130') return 'i';
      const mapped = upper ? rune.toUpperCase() : rune.toLowerCase();
      return [...mapped].length === 1 ? mapped : rune;
    })
    .join('');
}

/**
 * The slug of the initiative an `initiative` filter value names, as the server reads it (SPEC 6.4, `domain.RefLookups`): a slug or
 * a ULID in either letter case, tried as the slug given, the ULID given, the ULID upper-cased, then the slug lower-cased, the first
 * that names an initiative of `catalog` winning. A value the catalog does not hold is taken as a slug in lower case, so a filter on
 * an initiative made after the catalog was read still keeps its tasks.
 */
export function initiativeSlugOf(ref: string, catalog: readonly InitiativeKey[]): string {
  const lower = goCase(ref, false);
  const lookups: [keyof InitiativeKey, string][] = [
    ['slug', ref],
    ['id', ref],
    ['id', goCase(ref, true)],
    ['slug', lower],
  ];
  for (const [field, value] of lookups) {
    const found = catalog.find((initiative) => initiative[field] === value);
    if (found !== undefined) return found.slug;
  }
  return lower;
}

/**
 * Whether a task passes the chip filter, as the server's `tag` and `initiative` filters read it: its initiative is one chosen (when
 * any is, each chosen value resolved by slug or ULID in either letter case, `initiativeSlugOf`), and every tag chosen is one of its
 * own tags or one it shows from its initiative (`tag_marks`).
 */
function fitsChips(task: TaskListItem, chips: ChipState, catalog: readonly InitiativeKey[]): boolean {
  if (chips.initiatives.length > 0 && !chips.initiatives.some((ref) => initiativeSlugOf(ref, catalog) === task.initiative)) return false;
  const shown = new Set([...task.tags, ...(task.tag_marks ?? []).map((mark) => mark.tag)]);
  return chips.tags.every((tag) => shown.has(tag));
}

/**
 * Whether a task just created would be in the server's read under `view`: open, passing the chip filter, a work task unless Show
 * watch is on, and ready unless Show not ready is on. A flag the response leaves out is not held against it.
 */
function readsAsShown(task: TaskListItem, view: BacklogViewState, catalog: readonly InitiativeKey[]): boolean {
  if (task.status !== 'open' || !fitsChips(task, view.chips, catalog)) return false;
  if (task.kind === 'watch') return view.watch;
  return view.notReady || task.ready !== false;
}

/** Whether `a` comes before `b` in an initiative's backlog as `sort=rank` reads it: the lower `backlog_rank`, then the lower id. */
function ranksBefore(a: TaskListItem, b: TaskListItem): boolean {
  return a.backlog_rank < b.backlog_rank || (a.backlog_rank === b.backlog_rank && a.id < b.id);
}

/**
 * Where a new task goes in its initiative's group (the indexes of `tasks` that hold it, at least one): just after the last task of
 * the group that ranks before it (`ranksBefore`), or first in the group when none does. Placed by its stored rank, not by when its
 * create response came, so two creates whose responses are drawn out of order still read as `sort=rank` gives them.
 */
function groupIndex(tasks: readonly TaskListItem[], group: readonly number[], task: TaskListItem): number {
  const earlier = group.filter((i) => ranksBefore(tasks[i]!, task));
  return earlier.length > 0 ? earlier[earlier.length - 1]! + 1 : group[0]!;
}

/**
 * Where a group a new initiative opens goes: among the others in initiative creation order (`order`, the slugs oldest first, as
 * `sort=rank` reads them), before the first group of a later initiative; an initiative `order` does not name goes last.
 */
function newGroupIndex(tasks: readonly TaskListItem[], initiative: string, order: readonly string[]): number {
  const mine = order.indexOf(initiative);
  if (mine < 0) return tasks.length;
  const later = tasks.findIndex((t) => {
    const theirs = order.indexOf(t.initiative);
    return theirs < 0 || theirs > mine;
  });
  return later < 0 ? tasks.length : later;
}

/**
 * Where a new task goes in the list: in its initiative's group by rank (`groupIndex`), or in a new group (`newGroupIndex`). With
 * `ranked` false the ranks held for the group are not the server's any more (a move may have renumbered them), so the task is not
 * compared with them: a new task is last in its initiative, and it goes at the end of the group.
 */
export function insertionIndex(tasks: readonly TaskListItem[], task: TaskListItem, order: readonly string[], ranked = true): number {
  const group = tasks.flatMap((t, i) => (t.initiative === task.initiative ? [i] : []));
  if (group.length === 0) return newGroupIndex(tasks, task.initiative, order);
  return ranked ? groupIndex(tasks, group, task) : group[group.length - 1]! + 1;
}

/**
 * The tasks with a new one in the place the authoritative read would give it, or as they were when the task is already in the list
 * (the stream got there first) or the read under `view` would leave it out (`readsAsShown`). `catalog` is the board's initiatives
 * in creation order (`GET /initiatives`, by id): it resolves the initiative chips and places a new group. `ranked` false puts the
 * task last in its group without comparing ranks (`insertionIndex`).
 */
export function withAdded(
  tasks: readonly TaskListItem[],
  task: TaskListItem,
  view: BacklogViewState,
  catalog: readonly InitiativeKey[] = [],
  ranked = true,
): TaskListItem[] {
  if (tasks.some((t) => t.id === task.id) || !readsAsShown(task, view, catalog)) return [...tasks];
  const at = insertionIndex(
    tasks,
    task,
    catalog.map((initiative) => initiative.slug),
    ranked,
  );
  return [...tasks.slice(0, at), task, ...tasks.slice(at)];
}

/** The chip on a tile that is not ready: why it is not, or `watch` for a watch task. */
export type BacklogChip = 'active' | 'asking' | 'stranded' | 'blocked' | 'watch';

/** The tasks of one initiative, in the order the server gave them. */
export interface BacklogGroup {
  /** The initiative's slug, which the group heading links to. */
  initiative: string;
  tasks: TaskListItem[];
}

/** The initiatives of a task list in the order each first appears, each holding its tasks in list order. A group has at least one task. */
export function groupByInitiative(tasks: readonly TaskListItem[]): BacklogGroup[] {
  const groups = new Map<string, BacklogGroup>();
  for (const task of tasks) {
    let group = groups.get(task.initiative);
    if (group === undefined) {
      group = { initiative: task.initiative, tasks: [] };
      groups.set(task.initiative, group);
    }
    group.tasks.push(task);
  }
  return [...groups.values()];
}

/** Whether the task's attention list holds a reason. */
function attends(task: TaskListItem, reason: 'stranded' | 'asking'): boolean {
  return task.attention.some((entry) => entry.reason === reason);
}

/**
 * The chip of a tile: `watch` for a watch task; otherwise the first of active (a live lease), asking (an open ask), stranded
 * (an unacknowledged expired lease) and blocked that applies; none for a task with no reason.
 */
export function chipOf(task: TaskListItem): BacklogChip | undefined {
  if (task.kind === 'watch') return 'watch';
  if (task.active === true) return 'active';
  if (attends(task, 'asking')) return 'asking';
  if (attends(task, 'stranded')) return 'stranded';
  if (task.blocked === true) return 'blocked';
  return undefined;
}

const CHIP_TONES: Record<BacklogChip, Tone> = { active: 'success', asking: 'warning', stranded: 'danger', blocked: 'neutral', watch: 'neutral' };

/** The badge tone of a chip: a live lease is success, an ask a warning, a stranded lease danger, a blocker and a watch task neutral. */
export function chipTone(chip: BacklogChip): Tone {
  return CHIP_TONES[chip];
}

/** Whether `answered` (a move answer's `updated_at`) is earlier than `held` (the task's as `settled` holds it); unreadable is never earlier. */
export function committedBefore(answered: unknown, held: unknown): boolean {
  if (typeof answered !== 'string' || typeof held !== 'string') return false;
  return Date.parse(answered) < Date.parse(held);
}

/** The task with the stored rank and `updated_at` a move answer carries; a field the answer leaves out keeps the task's. */
function withAnswer(task: TaskListItem, answer: { backlog_rank?: unknown; updated_at?: unknown } | undefined): TaskListItem {
  const rank = answer?.backlog_rank;
  const at = answer?.updated_at;
  return { ...task, ...(typeof rank === 'number' ? { backlog_rank: rank } : {}), ...(typeof at === 'string' ? { updated_at: at } : {}) };
}

/** What the Backlog view shows: the ready tasks in server order, whether the first read is out, and why a read failed. */
export interface BacklogState {
  tasks: TaskListItem[];
  loading: boolean;
  error: string | undefined;
  /**
   * The tiles held were read under the toggles and chips now set. A read that is not a live refresh (the first, a filter change)
   * clears it when it starts; only a read that is drawn with tiles sets it, so it stays clear while that read is out, set aside for
   * a move, a batch or a drag, or failed. A live refresh that fails leaves it as it was: tiles that answer the filters keep answering.
   */
  answersFilter: boolean;
}

type BacklogApi = Pick<TasksApi, 'listQuery'>;

export class BacklogStore {
  private current: BacklogState = { tasks: [], loading: true, error: undefined, answersFilter: false };
  private readonly fetches = new Fetches();
  /** The ticket of the newest read begun. */
  private begun = 0;
  /** The ticket of the newest read whose tasks were drawn. */
  private drawn = 0;
  /** Who waits for the list to be up to date (`upToDate`), each with the ticket of the newest read begun when it asked. */
  private waiting: { after: number; done: () => void }[] = [];
  /**
   * The tasks the create response put in, each with the ticket of the newest read begun before it: a read begun no later than
   * that cannot hold the task, so its outcome gets the task again; the first read begun after it to land replaces it.
   */
  private added: { task: TaskListItem; after: number }[] = [];
  /**
   * The moves begun, and how many are out: a read that began before a move, or lands while one is out, would show the order from
   * before it. A read that lands while a drag is in progress is set aside the same way, so the tiles under the pointer never change.
   */
  private moves = 0;
  private moving = 0;
  /**
   * While a move is out: the order the server is known to hold (`settled`, every move that went through applied, every create drawn
   * meanwhile placed by its stored rank) and the moves still out in the order sent, each with the creates drawn while it was out.
   * The list shown is `settled` with the moves still out applied (`replayMoves`); both are dropped once no move is out.
   */
  private settled: TaskListItem[] | undefined;
  private out: { request: MoveRequest; drawn: string[] }[] = [];
  /**
   * A move went through since the last read that was drawn: the server may have renumbered the group, so the ranks held for the tasks
   * other than the moved one are not the server's. A create drawn meanwhile is not compared with them; it goes last in its group
   * and the backlog is read again.
   */
  private renumbered = false;
  /** A read was set aside for a move or held for a drag; it is made again once the moves are done and the drag is over. */
  private stale = false;
  /** A drag is in progress: live refreshes are held, and one is made when it ends. */
  private holding = false;
  /** A bulk batch is running: live refreshes are held the same way, and one read is made when it settles. */
  private batching = false;
  /** The block move of the batch running (`showBlock`), put in place again over any single move's redraw until the batch settles. */
  private block: ((tasks: readonly TaskListItem[]) => TaskListItem[]) | undefined;

  constructor(
    private readonly api: BacklogApi,
    private readonly onChange: (state: BacklogState) => void,
    private shown: BacklogViewState = DEFAULT_BACKLOG_VIEW,
  ) {}

  /**
   * The board's initiatives in creation order, oldest first: where a new initiative's group goes among the others, and what an
   * initiative chip given as a ULID or in another letter case names.
   */
  private catalog: readonly InitiativeKey[] = [];

  /** Gives the initiatives as `GET /initiatives` lists them (by id, so in creation order). */
  setCatalog(initiatives: readonly InitiativeKey[]): void {
    this.catalog = initiatives;
  }

  /** The ticket of the newest catalog read begun, and of the newest one whose list was taken. */
  private catalogBegun = 0;
  private catalogTaken = 0;

  /**
   * Reads the initiatives through `read` (`GET /initiatives`) and takes the list unless a catalog read begun later has already been
   * taken: of overlapping reads the newest begun wins, so a slow older read never puts back a catalog without a newer initiative.
   * Returns what was read; a failed read keeps the catalog known and rejects.
   */
  async readCatalog<T extends InitiativeKey>(read: () => Promise<readonly T[]>): Promise<readonly T[]> {
    this.catalogBegun += 1;
    const ticket = this.catalogBegun;
    const list = await read();
    if (ticket > this.catalogTaken) {
      this.catalogTaken = ticket;
      this.setCatalog(list);
    }
    return list;
  }

  /** The toggles and chips the store reads under. */
  get view(): BacklogViewState {
    return this.shown;
  }

  get state(): BacklogState {
    return this.current;
  }

  private set(patch: Partial<BacklogState>): void {
    this.current = { ...this.current, ...patch };
    this.onChange(this.current);
  }

  private async read(quiet: boolean): Promise<void> {
    const ticket = this.fetches.begin(quiet);
    this.begun = ticket;
    if (!quiet) this.set({ loading: true, answersFilter: false });
    const view = this.shown;
    const moves = this.moves;
    const during = this.moving > 0;
    let outcome: Partial<BacklogState>;
    try {
      const tasks = await this.api.listQuery(backlogQuery(view));
      outcome = { tasks: this.withPending(ticket, tasks.filter((task) => shownInBacklog(task, view)), view), error: undefined };
    } catch (e) {
      outcome = { error: errorText(e) };
    }
    const newest = this.fetches.end(ticket);
    this.land(ticket, outcome, newest, during || this.setAside(moves));
  }

  /**
   * Draws a read's `outcome` when it is the newest and not set aside (`overtaken`); a read set aside is made again later. The tasks
   * of a drawn read are the server's order, ranks included, so they no longer need the care a move that went through asks.
   */
  private land(ticket: number, outcome: Partial<BacklogState>, newest: boolean, overtaken: boolean): void {
    if (overtaken) this.stale = true;
    const drawn = newest && !overtaken;
    const tiles = drawn && outcome.tasks !== undefined;
    if (tiles) {
      this.renumbered = false;
      this.drawn = ticket;
    }
    this.set({ ...(drawn ? outcome : {}), ...(tiles ? { answersFilter: true } : {}), loading: this.fetches.busy });
    this.release();
  }

  /**
   * Resolves once the list is up to date with what happened before this call: a read begun after it is drawn, and the tiles
   * answer the filters with no read out that would replace them. A read that fails or is set aside leaves it waiting for a
   * later one, so ask before the read that is to count is begun.
   */
  upToDate(): Promise<void> {
    const after = this.begun;
    return new Promise((done) => this.waiting.push({ after, done }));
  }

  private release(): void {
    if (this.current.loading || !this.current.answersFilter) return;
    const met = this.waiting.filter((one) => this.drawn > one.after);
    this.waiting = this.waiting.filter((one) => !met.includes(one));
    for (const one of met) one.done();
  }

  /** Whether a read that landed now must not be drawn: a move began since it began or is out, or a drag is in progress. */
  private setAside(moves: number): boolean {
    return moves !== this.moves || this.moving > 0 || this.holding || this.batching;
  }

  /**
   * The tasks a read with `ticket` returned, plus those created after it began; the ones created before it began are forgotten, since
   * the server answered with them committed (and any read that lands after it began later still).
   */
  private withPending(ticket: number, tasks: TaskListItem[], view: BacklogViewState): TaskListItem[] {
    const later = this.added.filter((entry) => entry.after >= ticket);
    this.added = later;
    return later.reduce((list, entry) => withAdded(list, entry.task, view, this.catalog), tasks);
  }

  /**
   * Puts a task just created in its group by its rank (a new task is last in its initiative, but another create's response may be
   * drawn first), from the create response; a read begun before the create (the first load
   * still out) gets it again when it lands, and the first read begun after it replaces it.
   */
  add(task: TaskListItem): void {
    this.added.push({ task, after: this.begun });
    const ranked = !this.renumbered;
    if (this.settled !== undefined) {
      this.settled = withAdded(this.settled, task, this.shown, this.catalog, ranked);
      if (this.settled.includes(task)) this.out.forEach((entry) => entry.drawn.push(task.ref));
    }
    this.set({ tasks: withAdded(this.current.tasks, task, this.shown, this.catalog, ranked) });
    if (!ranked) this.readOrder();
  }

  /** Has the order read again from the server: once no move is out (its end makes the read), or now. */
  private readOrder(): void {
    if (this.moving > 0) this.stale = true;
    else void this.refresh();
  }

  /**
   * A task the quick-add box just filed. With the stream live its event's refresh brings the tile, so the create response is not
   * drawn; with the stream reconnecting or offline the create response is put in at once (`add`).
   */
  created(task: TaskListItem, stream: LiveState): void {
    if (stream !== 'live') this.add(task);
  }

  /**
   * Moves the task `ref` to index `to` of its initiative's group: the new order is shown at once and the request sent through `send`
   * (one request). A refusal or a failure returns the message to toast and draws the list again from the order the server is known to
   * hold with the moves still out applied (`replayMoves`): the tiles go back to their prior relative order, however many other moves of
   * the same group or another were made meanwhile, and every create drawn meanwhile stays, by its stored rank. Since answers can come
   * in another order than the server committed the moves in, a refusal, or an answer that comes while another move is out, also has
   * the backlog read again once no move is out: that read (`sort=rank` under the filters shown) is the order the server holds, with
   * every create it committed, stream or no stream. `undefined` when the move went through or changed nothing. The list is the
   * store's own, so the live refresh that follows a move only confirms it.
   */
  async move(ref: string, to: number, send: (request: MoveRequest) => Promise<unknown>): Promise<string | undefined> {
    const plan = planMove(this.current.tasks, ref, to);
    if (plan === undefined) return undefined;
    this.settled ??= this.current.tasks.slice();
    const entry = { request: plan.request, drawn: [] as string[] };
    this.out.push(entry);
    this.moves += 1;
    this.moving += 1;
    this.set({ tasks: plan.next });
    try {
      this.wentThrough(entry, await send(plan.request));
      return undefined;
    } catch (e) {
      this.stale = true;
      return errorText(e);
    } finally {
      this.leave(entry);
    }
  }

  /** A move's request ended (answered or failed): the list is drawn from the settled order with the moves still out, and the last one out reads again when anything made the drawn order doubtful. */
  private leave(entry: { request: MoveRequest; drawn: string[] }): void {
    if (this.out.length > 1) this.stale = true;
    this.out = this.out.filter((other) => other !== entry);
    const replayed = replayMoves(this.settled!, this.out.map((other) => other.request));
    this.set({ tasks: this.block === undefined ? replayed : this.block(replayed) });
    if (this.out.length === 0) this.settled = undefined;
    this.moving -= 1;
    if (this.moving === 0 && this.stale) {
      this.stale = false;
      void this.refresh();
    }
  }

  /**
   * A move the server took: `settled` gets it, with the moved task's stored rank and `updated_at` from the answer (`answer`, the task
   * after the move) when it carries them, and the creates drawn while it was out are placed again by their stored rank, since the
   * server ranked each against the order on the side of the move it committed on. An answer older than the one `settled` already holds
   * for the task (`committedBefore`: every move of a task advances its `updated_at`) committed first and was overtaken by that one, so
   * it changes nothing.
   */
  private wentThrough(entry: { request: MoveRequest; drawn: string[] }, answer: unknown): void {
    const after = answer as { backlog_rank?: unknown; updated_at?: unknown } | undefined;
    const known = this.settled!.find((t) => t.ref === entry.request.ref);
    if (committedBefore(after?.updated_at, known?.updated_at)) return;
    const ranked = (t: TaskListItem) => (t.ref === entry.request.ref ? withAnswer(t, after) : t);
    const settled = applyMove(this.settled!, entry.request).map(ranked);
    const drawn = settled.filter((t) => entry.drawn.includes(t.ref));
    const order = this.catalog.map((initiative) => initiative.slug);
    this.renumbered = true;
    if (drawn.length > 0) this.stale = true;
    this.settled = drawn.reduce(
      (list, task) => {
        const at = insertionIndex(list, task, order, false);
        return [...list.slice(0, at), task, ...list.slice(at)];
      },
      settled.filter((t) => !drawn.includes(t)),
    );
  }

  /** Reads the backlog, showing the skeleton until it lands; of overlapping reads the newest outcome to land is shown. */
  load(): Promise<void> {
    return this.read(false);
  }

  /** Reads under another state of the toggles and chips, showing the skeleton; the newest read to land is the one shown. */
  navigate(view: BacklogViewState): Promise<void> {
    this.shown = view;
    return this.read(false);
  }

  /**
   * Reads it again for a live event: the tiles stay on screen (no `loading`, so scroll and focus hold), a task that left the
   * backlog just goes, and a failed read keeps what was shown and says why in the inline error. While a drag is in progress
   * (`hold`) nothing is read and a read already out is set aside when it lands: the refresh waits, and one read is made when the
   * drag ends however many events came.
   */
  refresh(): Promise<void> {
    if (this.holding || this.batching) {
      this.stale = true;
      return Promise.resolve();
    }
    return this.read(true);
  }

  /**
   * A drag began (`true`) or ended (`false`): the tiles under the pointer must not change meanwhile. When it ends, the refreshes
   * that came meanwhile are applied with one read, unless a move is still out (its end makes that read).
   */
  hold(on: boolean): void {
    this.holding = on;
    if (on || !this.stale || this.moving > 0 || this.batching) return;
    this.stale = false;
    void this.refresh();
  }

  /**
   * A bulk block move begins: `arrange` (`blockOrder` of lib/backlogBulk.ts) draws every block in its new place at once, before any
   * of its requests goes out, and the requests are then sent without drawing anything more. A read begun before this is set aside
   * when it lands (the read made when the batch settles draws the order the server holds). Until the batch settles a single move
   * that answers meanwhile draws its replay with the blocks put in place again after it, so its answer does not take them back.
   */
  showBlock(arrange: (tasks: readonly TaskListItem[]) => TaskListItem[]): void {
    this.moves += 1;
    this.block = arrange;
    this.set({ tasks: arrange(this.current.tasks) });
  }

  /**
   * A bulk batch began (`true`) or settled (`false`). While it runs live refreshes only note that one is due and the tiles show the
   * moves made; when it settles the backlog is read once, whatever came meanwhile, and that read is the order the server holds (no
   * move is taken back). A drag still in progress keeps the read for its own end.
   */
  holdBatch(on: boolean): Promise<void> {
    this.batching = on;
    if (on) return Promise.resolve();
    this.block = undefined;
    this.stale = this.holding;
    return this.holding ? Promise.resolve() : this.refresh();
  }
}

/** Whether a live event can change the backlog: any event that names a task or an initiative, but a note, a milestone or a recorded check. */
export function affectsBacklog(event: { type: string; task?: string }): boolean {
  return affectsTasks(event);
}

/** Refreshes the Backlog on each burst of events `affectsBacklog` admits (and on a reset or reconnect); returns the unsubscribe. */
export function watchBacklog(live: Pick<Live, 'subscribe'>, refresh: () => unknown): () => void {
  return live.subscribe(affectsBacklog, refresh);
}
