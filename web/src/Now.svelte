<script lang="ts">
  import { replaceHash } from './lib/historyEntry';
  import AnswerForm from './AnswerForm.svelte';
  import ChipFilter from './ChipFilter.svelte';
  import Dialog from './Dialog.svelte';
  import { CloseGuard } from './lib/closeGuard';
  import NowDock from './NowDock.svelte';
  import NowItemTitle from './NowItemTitle.svelte';
  import BulkBar from './BulkBar.svelte';
  import NowAckConfirm from './NowAckConfirm.svelte';
  import NowCloseConfirm from './NowCloseConfirm.svelte';
  import SelectBox from './SelectBox.svelte';
  import InitiativeConfirm from './InitiativeConfirm.svelte';
  import TaskCloseForm from './TaskCloseForm.svelte';
  import TaskNoteForm from './TaskNoteForm.svelte';
  import SegmentedRadio from './SegmentedRadio.svelte';
  import SortControl from './SortControl.svelte';
  import Toast from './Toast.svelte';
  import { clear as clearToast, quiet, say, type ToastSignal } from './lib/toastSignal';
  import {
    ActionsApi,
    AttentionActions,
    NO_ACTIONS,
    actionLabel,
    actionName,
    actionsFor,
    initiativeHref,
    type ActionInput,
    type ActionKind,
    type ActionsState,
  } from './lib/attentionActions';
  import { onDestroy, tick, untrack } from 'svelte';
  import { nowHash, type AttentionFilter } from './lib/attention';
  import { chipsActive, initiativeChoices, withCurrentSources, withFreshSources, withoutSource, type ChipState, type TagChoice } from './lib/chipFilter';
  import {
    AttentionApi,
    AttentionStore,
    affectsAttention,
    affectsInitiativeCatalog,
    affectsTagSources,
    copyLabel,
    currentMarks,
    nowFragment,
    nowTagChoices,
    openAttention,
    saveAttention,
    startFilter,
    type Attention,
    type AttentionState,
    type ItemActor,
  } from './lib/attentionView';
  import { CatalogReads } from './lib/catalogReads';
  import { copyText } from './lib/clipboard';
  import { BatchRunner } from './lib/batch';
  import { refocusAfterBatch } from './lib/focustrap';
  import { Selection } from './lib/selection';
  import {
    bulkDisabled,
    closeAllLabel,
    headerShown,
    closeItems,
    closeSelectedLabel,
    closeStep,
    openCloseConfirm,
    readState,
    withResolution,
    type CloseConfirm,
  } from './lib/nowBulk';
  import { ackAllLabel, ackDisabled, ackHeading, ackItems, ackSelectedLabel, ackStep, openAckConfirm, type AckConfirm } from './lib/nowAck';
  import { InitiativesApi } from './lib/initiatives';
  import { TasksApi } from './lib/tasks';
  import { SourceReads, SourceRefresh, type SourceRead } from './lib/tagCarry';
  import {
    BANDS,
    WIDE_QUERY,
    bandCount,
    bandRows,
    isOpen,
    layoutOf,
    loadBandPrefs,
    saveBandPrefs,
    withChoice,
    type BandInfo,
    type FoldKey,
    type Layout,
  } from './lib/nowBands';
  import {
    DOCK_QUERY,
    isDefaultLayout,
    loadLayout,
    resetLayout,
    saveLayout,
    setOpen,
    widgetOpen,
    type NowLayout,
    type WidgetKey,
  } from './lib/nowLayout';
  import { live } from './lib/live';
  import { NOW_CHOICES, NOW_COLUMNS, loadOrder, orderToSort, saveOrder, sortByOrder, sortToOrder, type NowOrder } from './lib/nowSort';
  import { WINDOWS, conflictRows, flightRows, loadWindow, recentEmptyText, recentRows, saveWindow, withoutClosed, type NowWindow } from './lib/nowFlight';
  import { absoluteTime } from './lib/format';
  import { resolveRoute, ROUTES } from './lib/routes';
  import { currentBrowser } from './lib/session';
  import type { Resolution } from './lib/tasks';
  import TagChips from './TagChips.svelte';
  import type { TagMark } from './lib/chipFilter';
  import { marksOf, taskOfHref } from './lib/nowTags';
  import type { SortState } from './lib/tableSort';
  import { currentViewEnv, FilterTurns } from './lib/viewState';

  let { csrf }: { csrf: string; param?: string } = $props();

  const browser = currentBrowser();
  const viewEnv = currentViewEnv();
  // A fragment with a query wins and is saved; a bare one restores the saved filter (in place, before the first fetch).
  const opened = openAttention(viewEnv, window.location.hash);
  const initial = opened.filter;
  const initialWindow = loadWindow(viewEnv.storage);
  // "Exclude closed" on Recently touched: in the fragment and the saved query with the filter, applied in the browser.
  let excludeClosed = $state(opened.excludeClosed);
  // The filter the rows drawn were read under: the bulk buttons are off while the filter now set is another one (see `readState`).
  let answered: AttentionFilter | undefined = $state();
  let drawn: Attention | undefined;
  let view: AttentionState = $state({ attention: undefined, flight: undefined, recent: undefined, marks: {}, marksAt: 0, filter: initial, window: initialWindow, loading: true, error: undefined });
  let known: { slug: string; tags: string[] }[] = $state([]);
  // The lookup's answer, or undefined until it answers (or when it failed): an empty answer still drops restored values.
  let looked: { slug: string; tags: string[] }[] | undefined;
  let toast = $state<ToastSignal>(quiet);

  // Every event that can change a tag's sources, counted as it arrives (a reset or a reconnect counts too: events may have
  // been missed): a board answer read before one of them does not give the chips sources (see `seen`).
  let sourceEpoch = 0;
  const store = new AttentionStore(
    new AttentionApi(browser),
    (s) => {
      // A new answer (not a loading flag, not an error) is a new set of rows, read under the filter set when it landed.
      if (s.attention !== drawn) {
        drawn = s.attention;
        answered = s.filter;
      }
      view = s;
    },
    initial, initialWindow,
    () => sourceEpoch,
  );
  let acting: ActionsState = $state(NO_ACTIONS);
  const actionsApi = new ActionsApi(browser, () => csrf);
  const actions = new AttentionActions(actionsApi, (s) => (acting = s));
  // The Answer dialog's ways out ask it: locked while the answer is sent, and a draft asks "Discard changes".
  const answerGuard = new CloseGuard();

  // A restored filter may name an initiative or a tag the board no longer has: the first fetch waits for the list to drop them.
  // A link, an applied filter or Clear filters while the check runs is newer and wins: the late answer is dropped.
  const turns = new FilterTurns();
  // Leaving the view drops a check still running: its late answer must not rewrite the view navigated to, nor read.
  onDestroy(() => turns.end());
  // The restored tags no initiative lists are valid when some task carries them (own, or a derived actor kind): the server says.
  const tasksApi = new TasksApi(browser, () => csrf);
  // Every read of a tag's sources (a link's, a restoration's) shares one order: an older answer never overwrites a newer one.
  const sources = new SourceReads((tags) => tasksApi.tagSources(tags));
  // The lookup runs while the catalog may be read again (an initiative event): once it answers, the restored tags are checked
  // against the newest catalog (every read begun by then has landed), so a tag a task confirms stays valid after an event took
  // it off its last initiative, and the initiative sources the answer predates are not offered for it.
  let catalogReads = 0;
  interface Restored {
    read: SourceRead;
    tags: ReadonlySet<string>;
    moved: boolean;
  }
  async function carriedOf(filter: AttentionFilter, current: () => boolean): Promise<Restored | undefined> {
    if (looked === undefined) return undefined;
    const began = catalogReads;
    const read = await sources.read(filter.tags, looked, current);
    await catalog.settled();
    const moved = catalogReads !== began;
    return { read, moved, tags: read.carriedAgainst(looked, moved) };
  }
  // A link's own tags are kept as they are, but their chips still name the sources the tasks give them: read in the background,
  // so the board's first read does not wait for it. A failed read leaves the chip as the view's own rows name it.
  function offerSources(tags: readonly string[], current: () => boolean) {
    if (tags.length === 0) return;
    const began = catalogReads;
    const at = tagEvents;
    void sources.read(tags, [], current).then((read) => {
      // A navigation superseded by the time it lands names nothing: the current one owns the chips.
      if (!current()) return;
      // An event since the read began may have changed what it answered (a source it names can be gone): its answer is dropped
      // and the tags are read again after the event.
      if (tagEvents !== at) return refresh.poke(tags);
      // The answer is what each tag carries now: a source an earlier read showed and the server no longer reports goes.
      const c = read.fresh(catalogReads !== began);
      seen = withFreshSources(seen, c.answered, c.marks);
    });
  }
  // A live event that can change a tag's sources (an initiative's tags, a task's tags, a lease's holder) reads the sources of the
  // tags on offer again, in place: the chosen ones (whether or not the filter still returns a row for them) and every one kept
  // from an earlier read with a task or actor source. What the answer no longer reports goes, and a reply that began before
  // the event is dropped, so no source an event removed comes back. A failed read keeps the chips as they were.
  let tagEvents = 0;
  const refresh = new SourceRefresh(async (extra, stale) => {
    const began = catalogReads;
    const offered = untrack(() => seen).filter((c) => c.sources.some((s) => s !== 'initiative')).map((c) => c.tag);
    const tags = [...new Set([...view.filter.tags, ...offered, ...extra])];
    if (tags.length === 0) return;
    const read = await sources.read(tags);
    if (stale()) return;
    const c = read.fresh(catalogReads !== began);
    seen = withCurrentSources(seen, c.answered, c.marks, view.filter.tags);
  });
  function tagSourcesChanged() {
    tagEvents += 1;
    refresh.poke();
  }
  // An initiative made, edited, closed or reopened while the page is open: the catalog the chips offer is read again in place.
  // The initiative source of the chips kept from earlier reads is dropped first, so a tag an initiative no longer carries
  // goes; the new list offers every tag still carried. A failed read keeps the choices as they were.
  // The first read and every live one share one sequence: a read landing after a newer one was applied is dropped.
  // An event while the first read is still out (a saved filter is being checked against it) reads again too: that first
  // answer may predate the event, and the restore then checks the filter against whichever answer is the newest.
  const catalog = new CatalogReads(() => new InitiativesApi(browser, () => csrf).list('all'));
  async function refreshCatalog() {
    // Failed or stale: the choices stay as they were.
    await catalog.next((list) => {
      looked = list;
      known = list;
      catalogReads += 1;
      seen = withoutSource(seen, 'initiative');
    });
  }
  async function start() {
    const current = turns.begin();
    // A failed first read: the chips then offer only what the URL names; the sections show the error.
    void catalog.next((list) => {
      looked = list;
      known = list;
      catalogReads += 1;
    });
    let carried: Restored | undefined;
    const at = tagEvents;
    if (opened.restored) {
      sources.claim(opened.filter.tags);
      await catalog.settled();
      // A restore that a newer navigation has superseded reads nothing: a read it began now would be the newest for its tags and
      // invalidate the answer of the navigation that is current.
      if (!current()) return;
      carried = await carriedOf(opened.filter, current);
    } else {
      offerSources(opened.filter.tags, current);
    }
    if (!current()) return;
    // The restored chips name the sources the tasks give them, whatever the combined filter then returns.
    if (carried !== undefined) {
      const c = carried.read.fresh(carried.moved);
      seen = withFreshSources(seen, c.answered, c.marks);
      // An event while the lookup was out may have changed what it answered: the chosen tags are read again after it.
      if (tagEvents !== at) refresh.poke(opened.filter.tags);
    }
    turns.reading();
    const kept = startFilter(opened, looked, carried?.tags);
    if (kept === initial) {
      void store.load();
    } else {
      persist(kept);
      void store.setFilter(kept);
    }
  }

  $effect(() => {
    // Read nothing reactive here: a filter change must not run the first load again.
    void untrack(start);
    const rows = live().subscribe(affectsAttention, () => (turns.hasRead() ? store.load() : undefined));
    const choices = live().subscribe(affectsInitiativeCatalog, refreshCatalog);
    const tagSources = live().subscribe(affectsTagSources, tagSourcesChanged);
    const arrivals = live().onArrival((event) => {
      if (event === undefined || affectsTagSources(event)) sourceEpoch += 1;
    });
    return () => {
      arrivals();
      rows();
      choices();
      tagSources();
    };
  });

  // The filter (and "Exclude closed") lives in the fragment and in the saved query: a change rewrites both in place (no history
  // entry per choice).
  function persist(filter: AttentionFilter) {
    replaceHash(nowFragment(filter, excludeClosed));
    saveAttention(viewEnv.storage, filter, excludeClosed);
  }

  // "Exclude closed": the fragment and the saved query follow; the rows are filtered in the browser, so nothing is read again.
  function chooseExcludeClosed(on: boolean) {
    excludeClosed = on;
    persist(view.filter);
  }

  // A change is the newest navigation: it reads as its own the sources of every chosen tag whose newest read a superseded one
  // had not applied.
  function apply(filter: AttentionFilter) {
    const current = turns.begin();
    turns.reading();
    offerSources(sources.owed(filter.tags), current);
    persist(filter);
    void store.setFilter(filter);
  }

  // A chip change: the chips as the fragment and the saved query, and the board read again under them. No chip left is Clear
  // chips: the defaults, and nothing saved.
  function setChips(next: ChipState) {
    if (chipsActive(next)) apply(next);
    else clear();
  }

  // Clear chips: the default filter, and nothing saved but "Exclude closed" when it is on (it is not a chip).
  function clear() {
    turns.begin();
    turns.reading();
    const filter = { initiatives: [], tags: [] };
    persist(filter);
    void store.setFilter(filter);
  }

  // The fragment edited by hand, or the back button after a link with another query. A bare fragment restores the saved filter.
  async function hashChanged() {
    if (resolveRoute(window.location.hash, ROUTES).id !== 'now') return;
    const next = openAttention(viewEnv, window.location.hash);
    excludeClosed = next.excludeClosed;
    const current = turns.begin();
    // A restored filter waits for the board's list like the first one does; a link's own query does not.
    let carried: Restored | undefined;
    const at = tagEvents;
    if (next.restored) {
      sources.claim(next.filter.tags);
      await catalog.settled();
      // A restore that a newer navigation has superseded reads nothing: a read it began now would be the newest for its tags and
      // invalidate the answer of the navigation that is current.
      if (!current()) return;
      carried = await carriedOf(next.filter, current);
    } else {
      offerSources(next.filter.tags, current);
    }
    if (!current()) return; // the fragment (or the filter) changed again while the list was read
    if (carried !== undefined) {
      const c = carried.read.fresh(carried.moved);
      seen = withFreshSources(seen, c.answered, c.marks);
      if (tagEvents !== at) refresh.poke(next.filter.tags);
    }
    const filter = startFilter(next, looked, carried?.tags);
    if (filter !== next.filter) persist(filter);
    if (!turns.mustRead(nowHash(filter) === nowHash(view.filter))) return;
    turns.reading();
    void store.setFilter(filter);
  }

  async function copy(actor: ItemActor) {
    const ok = await copyText(navigator.clipboard, actor.wayBack ?? '');
    toast = say(toast, ok ? `Copied the way back of ${actor.handle}` : 'Copying failed. Select the way back and copy it by hand.');
  }

  // An action's success shows a toast; the item itself leaves its section when the stream's event refreshes the view.
  async function perform(kind: ActionKind, target: string, input: ActionInput = '') {
    const done = await actions.run(kind, target, input);
    if (done !== undefined) toast = say(toast, done);
  }

  // The bands' open state: remembered apart for wide and narrow screens, and followed live as the window is resized.
  let prefs = $state(loadBandPrefs(viewEnv.storage));
  const wideQuery = typeof window.matchMedia === 'function' ? window.matchMedia(WIDE_QUERY) : undefined;
  let layout: Layout = $state(layoutOf(wideQuery?.matches ?? true));
  $effect(() => {
    if (wideQuery === undefined) return;
    const follow = () => (layout = layoutOf(wideQuery.matches));
    wideQuery.addEventListener('change', follow);
    return () => wideQuery.removeEventListener('change', follow);
  });

  // From lg (1024 px) the widgets are docked in columns the person arranges (the layout, saved under its own key, with its own
  // open states); below it they are stacked, the bands as an accordion that keeps the open state above. The stored layout is
  // never touched on a narrow screen.
  const dockQuery = typeof window.matchMedia === 'function' ? window.matchMedia(DOCK_QUERY) : undefined;
  let docked = $state(dockQuery?.matches ?? true);
  $effect(() => {
    if (dockQuery === undefined) return;
    const follow = () => (docked = dockQuery.matches);
    dockQuery.addEventListener('change', follow);
    return () => dockQuery.removeEventListener('change', follow);
  });
  let dock: NowLayout = $state(loadLayout(viewEnv.storage));
  function arrange(next: NowLayout, final: boolean) {
    dock = next;
    if (final) saveLayout(viewEnv.storage, next);
  }
  function toggleWidget(key: WidgetKey, open: boolean) {
    arrange(setOpen(dock, key, open), true);
  }
  function reset() {
    arrange(resetLayout(), true);
  }
  const arranged = $derived(!isDefaultLayout(dock));

  // The window of Recently touched: remembered under its own key, and a change reads the board again.
  function chooseWindow(next: NowWindow) {
    saveWindow(viewEnv.storage, next);
    void store.setWindow(next);
  }

  // The one sort of the page: it orders the rows inside every band and both right-hand lists, and is remembered per browser.
  let order: NowOrder = $state(loadOrder(viewEnv.storage));
  function chooseOrder(sort: SortState) {
    order = sortToOrder(sort);
    saveOrder(viewEnv.storage, order);
  }

  function toggle(key: FoldKey, open: boolean) {
    prefs = withChoice(prefs, key, layout, open);
    saveBandPrefs(viewEnv.storage, prefs);
  }

  const ACK_BODY = 'The lease ran out without being ended. Acknowledging it records that you have seen it and takes it off Expired leases.';
  // The tag chips: the initiatives' tags and every tag of the tasks the board read shows, kept while a narrower read follows.
  // An answer read before an event that can change a tag's sources gives none (it may name a source the event removed, which
  // the live read of the sources took off): every such event reads the board again, and that answer gives them.
  let seen: TagChoice[] = $state([]);
  $effect(() => {
    const read = currentMarks(view, untrack(() => sourceEpoch));
    const chosen = view.filter.tags;
    seen = untrack(() => nowTagChoices([], chosen, read, seen));
  });
  const tagChoices = $derived(nowTagChoices(known, view.filter.tags, {}, seen));
  const initiativeSlugs = $derived(initiativeChoices(known.map((i) => i.slug), view.filter.initiatives));
  // The ages and the time left on a lease are phrased against this instant: it moves with every answer and every half minute.
  let now = $state(new Date());
  $effect(() => {
    void view.attention;
    now = new Date();
  });
  $effect(() => {
    const timer = setInterval(() => (now = new Date()), 30_000);
    return () => clearInterval(timer);
  });
  // The tags of every task shown come with the board read (`task_marks`): Now makes no read of the tasks for them.
  const marks = $derived(view.marks);
  const flightList = $derived(sortByOrder(flightRows(view.flight ?? [], now), order, (r) => r));
  const recentList = $derived(sortByOrder(recentRows(withoutClosed(view.recent ?? [], excludeClosed), now), order, (r) => r));
  // Conflicts are for information only: their own panel after In flight, drawn only while there are some, in no band's count.
  const conflictList = $derived(sortByOrder(conflictRows(view.attention?.conflicts ?? []), order, (r) => r));
  const NO_HIDDEN: ReadonlySet<WidgetKey> = new Set();
  const CONFLICTS_HIDDEN: ReadonlySet<WidgetKey> = new Set(['conflicts']);
  const hiddenWidgets = $derived(conflictList.length === 0 ? CONFLICTS_HIDDEN : NO_HIDDEN);
  function widgetCount(key: WidgetKey, data: Attention): number {
    if (key === 'flight') return flightList.length;
    if (key === 'conflicts') return conflictList.length;
    if (key === 'recent') return recentList.length;
    return bandCount(data.counts, BANDS.find((band) => band.key === key)!);
  }
  // Bulk close of Done, not closed (PRD R4) and bulk acknowledge of Expired leases (PRD R6): one selection per band (keyed by task
  // ref and by lease ref), one runner for both bands (a running batch turns the other band's actions off), and a confirm each.
  const selection = new Selection();
  const leaseSelection = new Selection();
  const runner = new BatchRunner();
  const DONE = BANDS.find((band) => band.key === 'done')!;
  const EXPIRED = BANDS.find((band) => band.key === 'expired')!;
  let closing: CloseConfirm | undefined = $state.raw();
  let acking: AckConfirm | undefined = $state.raw();
  let doneBarHeight = $state(0);
  let expiredBarHeight = $state(0);
  const orderOf = (r: { row: { at?: string; actors: { handle: string }[] } }) => ({ at: r.row.at, by: r.row.actors[0]?.handle });
  const doneRows = $derived(view.attention === undefined ? [] : sortByOrder(bandRows(DONE, view.attention, now), order, orderOf));
  const expiredRows = $derived(view.attention === undefined ? [] : sortByOrder(bandRows(EXPIRED, view.attention, now), order, orderOf));
  const read = $derived(readState(view.filter, answered, view.loading));
  const bulkOff = $derived(bulkDisabled(read, false));
  const ackOff = $derived(ackDisabled(read, false));
  function bandOpen(band: BandInfo): boolean {
    return docked ? widgetOpen(dock, band.key) : isOpen(prefs, band.key, layout, view.attention === undefined ? 0 : bandCount(view.attention.counts, band));
  }
  const doneOpen = $derived(bandOpen(DONE));
  const expiredOpen = $derived(bandOpen(EXPIRED));
  $effect(() => selection.setStale(bulkOff));
  $effect(() => selection.setVisible(doneRows.map((r) => r.row.id)));
  $effect(() => leaseSelection.setStale(ackOff));
  $effect(() => leaseSelection.setVisible(expiredRows.map((r) => r.row.id)));

  // The button that opened the confirm: the batch disables it, so focus is handed back to it when the batch ends.
  let closeOpener: HTMLElement | null = null;
  let ackOpener: HTMLElement | null = null;
  function openClose(refs: ReadonlySet<string> | undefined) {
    if (!doneOpen || bulkOff || runner.running) return;
    const rows = doneRows.filter((r) => refs === undefined || refs.has(r.row.id)).map((r) => r.row);
    if (rows.length === 0) return;
    closeOpener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    closing = openCloseConfirm(rows);
  }
  async function afterBatch(opener: HTMLElement | null) {
    await tick();
    const idle = document.activeElement === null || document.activeElement === document.body;
    refocusAfterBatch<HTMLElement>(opener, (el) => el.isConnected && !el.matches(':disabled'), idle)?.focus();
  }
  async function closeBatch() {
    const confirm = closing;
    closing = undefined;
    if (confirm === undefined) return;
    const opener = closeOpener;
    const result = await runner.run(closeItems(confirm), closeStep(actionsApi, confirm), { selection, verb: 'Closed' });
    if (result !== undefined) toast = say(toast, result.summary);
    await afterBatch(opener);
  }
  function openAck(leases: ReadonlySet<string> | undefined) {
    if (!expiredOpen || ackOff || runner.running) return;
    const rows = expiredRows.filter((r) => leases === undefined || leases.has(r.row.id)).map((r) => r.row);
    if (rows.length === 0) return;
    ackOpener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    acking = openAckConfirm(rows);
  }
  async function ackBatch() {
    const confirm = acking;
    acking = undefined;
    if (confirm === undefined) return;
    const opener = ackOpener;
    const result = await runner.run(ackItems(confirm), ackStep(actionsApi), { selection: leaseSelection, verb: 'Acknowledged' });
    if (result !== undefined) toast = say(toast, result.summary);
    await afterBatch(opener);
  }

  const action = 'min-h-11 min-w-11 rounded-md border border-border bg-surface-raised px-3 text-sm font-medium text-text';
</script>

<svelte:window onhashchange={hashChanged} />

{#snippet bandItems(band: BandInfo, data: Attention)}
  {@const isDone = band.key === 'done'}
  {@const bulk = isDone || band.key === 'expired'}
  {@const barHeight = isDone ? doneBarHeight : expiredBarHeight}
  {@const rows = isDone ? doneRows : band.key === 'expired' ? expiredRows : sortByOrder(bandRows(band, data, now), order, orderOf)}
  {#if rows.length === 0}
    <p class="rounded-md border border-dashed border-border px-4 py-4 text-text-muted" data-testid="band-empty">{band.empty}</p>
  {:else}
    <div class="pb-(--bar-h) md:pb-0" style:--bar-h={bulk && (isDone ? $selection : $leaseSelection).count > 0 && (isDone ? doneOpen : expiredOpen) ? `${barHeight}px` : '0px'} data-testid="band-rows">
    <ul class="flex flex-col gap-3">
      {#each rows as { section, row } (`${section}:${row.id}`)}
        {@const initiative = row.initiative}
        <li class="vh-card flex flex-col gap-2 rounded-md border border-border bg-surface-raised p-4 wrap-anywhere" data-testid="attention-item" data-section={section}>
          {#if bulk}
            <div class="flex items-start gap-1">
              <SelectBox
                label="Select {row.title}"
                checked={(isDone ? $selection : $leaseSelection).has(row.id)}
                disabled={(isDone ? $selection : $leaseSelection).isStale || (isDone ? bulkOff : ackOff)}
                testid="select-row"
                onpick={(shift) => (isDone ? selection : leaseSelection).toggle(row.id, { shift })}
              />
              <div class="min-w-0 flex-1"><NowItemTitle {row} /></div>
            </div>
          {:else}
            <NowItemTitle {row} />
          {/if}
          {#if marksOf(marks, taskOfHref(row.href)).length > 0}
            <TagChips marks={marksOf(marks, taskOfHref(row.href))} ref={taskOfHref(row.href) ?? ''} />
          {/if}
          {#if row.details.length > 0}
            <p class="text-sm text-text-muted" data-testid="item-details">{row.details.join(' · ')}</p>
          {/if}
          <ul class="flex flex-col gap-2">
            {#each row.actors as actor, n (n)}
              <li class="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm" data-testid="item-actor">
                <span class="text-text-muted">{actor.role}</span>
                <span class="font-medium" data-testid="actor-handle">{actor.handle}</span>
                {#if actor.wayBack !== undefined}
                  <code class="font-mono text-text-muted" data-testid="actor-way-back">{actor.wayBack}</code>
                  <button type="button" class={action} aria-label={copyLabel(actor)} data-testid="copy-way-back" onclick={() => void copy(actor)}>Copy way back</button>
                {:else}
                  <span class="text-text-muted">no way back on record</span>
                {/if}
              </li>
            {/each}
          </ul>
          {#if initiative !== undefined}
            <p class="text-sm">
              <a class="inline-flex min-h-11 items-center text-accent hover:underline" href={initiativeHref(initiative)} data-testid="initiative-link">Initiative {initiative}</a>
            </p>
          {/if}
          {#if acting.itemError?.target === row.id}
            <p role="alert" class="rounded-md border border-danger px-3 py-2 text-sm text-danger" data-testid="item-error">{acting.itemError.text}</p>
          {/if}
          {#if bulk && (isDone ? $selection : $leaseSelection).reason(row.id) !== undefined}
            <p role="alert" class="rounded-md border border-danger px-3 py-2 text-sm text-danger wrap-anywhere" data-testid="bulk-row-error">{(isDone ? $selection : $leaseSelection).reason(row.id)}</p>
          {/if}
          {#if actionsFor(section).length > 0}
            <div class="flex flex-wrap gap-2" data-testid="item-actions">
              {#each actionsFor(section) as kind (kind)}
                <button type="button" class={action} aria-label={actionName(kind, row.id)} data-testid="action-{kind}" onclick={() => void actions.open(kind, row.id)}>{actionLabel(kind)}</button>
              {/each}
            </div>
          {/if}
        </li>
      {/each}
    </ul>
    {#if isDone}
      <BulkBar
        {selection}
        {runner}
        verb="Closing"
        label="Close tasks"
        collapsed={!doneOpen}
        bind:height={doneBarHeight}
        actions={[{ label: closeSelectedLabel($selection.count), testid: 'bulk-close-selected', run: () => openClose(new Set(selection.keys)) }]}
      />
    {:else if band.key === 'expired'}
      <BulkBar
        selection={leaseSelection}
        {runner}
        verb="Acknowledging"
        label="Acknowledge leases"
        collapsed={!expiredOpen}
        bind:height={expiredBarHeight}
        actions={[{ label: ackSelectedLabel($leaseSelection.count), testid: 'bulk-ack-selected', run: () => openAck(new Set(leaseSelection.keys)) }]}
      />
    {/if}
    </div>
  {/if}
{/snippet}

{#snippet headerExtra(key: WidgetKey)}
  {#if key === 'done' && headerShown(doneOpen, doneRows.length)}
    <SelectBox
      label="Select all Done, not closed"
      checked={$selection.checked}
      mixed={$selection.indeterminate}
      ariaChecked={$selection.ariaChecked}
      disabled={bulkOff || $runner.running}
      testid="select-all"
      onpick={() => selection.headerClick()}
    />
    <button
      type="button"
      class="min-h-11 shrink-0 rounded-md border border-border px-3 text-sm font-medium text-text disabled:cursor-not-allowed disabled:opacity-60"
      disabled={bulkOff || $runner.running}
      data-testid="close-all"
      onclick={() => openClose(undefined)}>{closeAllLabel(doneRows.length)}</button
    >
  {:else if key === 'expired' && headerShown(expiredOpen, expiredRows.length)}
    <SelectBox
      label="Select all Expired leases"
      checked={$leaseSelection.checked}
      mixed={$leaseSelection.indeterminate}
      ariaChecked={$leaseSelection.ariaChecked}
      disabled={ackOff || $runner.running}
      testid="select-all"
      onpick={() => leaseSelection.headerClick()}
    />
    <button
      type="button"
      class="min-h-11 shrink-0 rounded-md border border-border px-3 text-sm font-medium text-text disabled:cursor-not-allowed disabled:opacity-60"
      disabled={ackOff || $runner.running}
      data-testid="ack-all"
      onclick={() => openAck(undefined)}>{ackAllLabel(expiredRows.length)}</button
    >
  {/if}
{/snippet}

{#snippet flightBody()}
  {#if flightList.length === 0}
    <p class="rounded-md border border-dashed border-border px-4 py-4 text-text-muted" data-testid="flight-empty">Nothing is in flight. No task has a live lease.</p>
  {:else}
    <ul class="flex flex-col gap-3" data-testid="flight-list">
      {#each flightList as row (row.task)}
        <li class="vh-card flex flex-col gap-2 rounded-md border border-border bg-surface p-4 wrap-anywhere" data-testid="flight-row" data-task={row.task}>
          <p class="font-medium">
            <a class="inline-flex min-h-11 items-center text-accent hover:underline" href={row.href} data-testid="flight-task">{row.task} {row.title}</a>
          </p>
          {#if marksOf(marks, row.task).length > 0}
            <TagChips marks={marksOf(marks, row.task)} ref={row.task} />
          {/if}
          <ul class="flex flex-col gap-2">
            {#each row.leases as lease (lease.lease)}
              <li class="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-sm" data-testid="flight-lease" data-lease={lease.lease}>
                <span class="font-medium" data-testid="lease-holder">{lease.holder}</span>
                <span data-testid="lease-intent">{lease.intent}</span>
                <span class="text-text-muted" data-testid="lease-ttl">{lease.ttl}</span>
              </li>
            {/each}
          </ul>
        </li>
      {/each}
    </ul>
  {/if}
{/snippet}

{#snippet conflictsBody()}
  <p class="text-sm text-text-muted">Two or more live leases hold each of these resources. Nothing needs doing: a conflict is a warning, never a lock.</p>
  <ul class="flex flex-col gap-3" aria-labelledby="band-toggle-conflicts" data-testid="conflict-list">
    {#each conflictList as row (row.resource)}
      <li class="vh-card flex flex-col gap-2 rounded-md border border-border bg-surface p-4 wrap-anywhere" data-testid="conflict-row" data-resource={row.resource}>
        <p class="font-mono font-medium" data-testid="conflict-resource">{row.resource}</p>
        <ul class="flex flex-col gap-1">
          {#each row.holders as holder (holder.lease)}
            <li class="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-sm" data-testid="conflict-holder" data-lease={holder.lease}>
              <span class="font-medium" data-testid="holder-handle">{holder.holder}</span>
              <span data-testid="holder-intent">{holder.intent}</span>
              <a class="inline-flex min-h-11 min-w-11 items-center text-accent hover:underline" href={holder.href} data-testid="holder-task">{holder.task}</a>
            </li>
          {/each}
        </ul>
      </li>
    {/each}
  </ul>
{/snippet}

{#snippet recentBody()}
  <div class="flex flex-wrap items-end gap-3">
    <SegmentedRadio legend="Window" name="now-window" options={WINDOWS} value={view.window} onchoose={chooseWindow} testid="now-window" />
    <!-- The checkbox itself covers the whole 44 px pill (invisible, as in SegmentedRadio), so it is its own hit area. -->
    <label
      class="relative mb-4 flex min-h-11 cursor-pointer items-center gap-2 rounded-md border border-border px-3 text-sm text-text has-[:checked]:border-accent has-[:checked]:bg-surface has-[:checked]:font-semibold has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-accent"
      data-testid="exclude-closed-control"
    >
      <input
        type="checkbox"
        class="absolute -inset-px h-[calc(100%+2px)] w-[calc(100%+2px)] cursor-pointer text-base opacity-0"
        data-testid="exclude-closed"
        checked={excludeClosed}
        onchange={(event) => chooseExcludeClosed(event.currentTarget.checked)}
      />
      <span aria-hidden="true" class="inline-flex h-5 w-5 items-center justify-center rounded border border-border text-xs {excludeClosed ? 'border-accent bg-accent text-surface-raised' : ''}">{excludeClosed ? '✓' : ''}</span>
      Exclude closed
    </label>
  </div>
  {#if recentList.length === 0}
    <p class="rounded-md border border-dashed border-border px-4 py-4 text-text-muted" data-testid="recent-empty">{recentEmptyText((view.recent ?? []).length - recentList.length)}</p>
  {:else}
    <ul class="flex flex-col gap-3" aria-labelledby="band-toggle-recent" data-testid="recent-list">
      {#each recentList as row (row.task)}
        <li class="vh-card flex flex-col gap-1 rounded-md border border-border bg-surface p-4 wrap-anywhere" data-testid="recent-row" data-task={row.task}>
          <p class="font-medium">
            <a class="inline-flex min-h-11 items-center text-accent hover:underline" href={row.href} data-testid="recent-task">{row.task} {row.title}</a>
          </p>
          {#if marksOf(marks, row.task).length > 0}
            <TagChips marks={marksOf(marks, row.task)} ref={row.task} />
          {/if}
          <p class="text-sm text-text-muted" title={absoluteTime(row.at)} data-testid="recent-last">{row.last}</p>
          <p class="text-sm" data-testid="recent-summary">{row.summary}</p>
        </li>
      {/each}
    </ul>
  {/if}
{/snippet}

{#snippet widgetBody(key: WidgetKey)}
  {#if key === 'flight'}
    {@render flightBody()}
  {:else if key === 'conflicts'}
    {@render conflictsBody()}
  {:else if key === 'recent'}
    {@render recentBody()}
  {:else if view.attention !== undefined}
    {@render bandItems(BANDS.find((band) => band.key === key)!, view.attention)}
  {/if}
{/snippet}

<!-- One card of the narrow accordion: a Needs me band, In flight, Conflicts or Recently touched. Its heading is one 44 px button that
     opens and closes the panel; the open state is the person's choice for narrow screens, else the default. -->
{#snippet fold(key: FoldKey, title: string, count: number, testid: string, toggleId: string, countId: string, level: 'h3' | 'h4')}
  {@const open = isOpen(prefs, key, layout, count)}
  <section class="min-w-0 rounded-lg border border-border bg-surface" data-testid={testid} data-open={open}>
    <div class="flex items-center gap-1 pr-2">
    <svelte:element this={level} class="min-w-0 flex-1">
      <button
        type="button"
        id="band-toggle-{key}"
        class="flex min-h-11 w-full items-center gap-2 rounded-lg px-4 py-2 text-left text-base font-semibold"
        aria-expanded={open}
        aria-controls="band-panel-{key}"
        data-testid={toggleId}
        onclick={() => toggle(key, !open)}
      >
        <svg viewBox="0 0 24 24" class="size-4 shrink-0 transition-transform {open ? 'rotate-90' : ''}" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path d="M9 6l6 6-6 6" /></svg>
        <span>{title}</span>
        <span class="text-sm font-normal text-text-muted" data-testid={countId}>{count}</span>
      </button>
    </svelte:element>
    {@render headerExtra(key)}
    </div>
    <div id="band-panel-{key}" role="region" aria-labelledby="band-toggle-{key}" hidden={!open} class="flex flex-col gap-3 px-4 pb-4" data-testid="band-panel">
      {@render widgetBody(key)}
    </div>
  </section>
{/snippet}

<section aria-labelledby="now-heading" class="vh-dense mx-auto w-full max-w-[2560px] pb-16 md:pb-0" data-testid="now-view">
  <h2 id="now-heading" class="mb-4 text-xl font-bold">Now</h2>

  <div class="mb-4" data-testid="now-filters">
    <ChipFilter tags={tagChoices} initiatives={initiativeSlugs} value={view.filter} onchange={setChips} />
  </div>

  <div class="mb-4 flex flex-wrap items-end gap-3">
    <div data-testid="now-sort">
      <SortControl columns={NOW_COLUMNS} choices={NOW_CHOICES} sort={orderToSort(order)} onsort={chooseOrder} />
    </div>
    {#if docked}
      <button
        type="button"
        class="min-h-11 rounded-md border border-border bg-surface-raised px-3 text-sm font-medium text-text disabled:cursor-not-allowed disabled:opacity-60"
        disabled={!arranged}
        data-testid="reset-layout"
        onclick={reset}>Reset layout</button
      >
    {/if}
  </div>

  {#if view.error !== undefined}
    <p role="alert" class="mb-4 rounded-md border border-danger px-3 py-2 text-sm text-danger">{view.error}</p>
  {/if}

  {#if view.attention === undefined}
    {#if view.error === undefined}
      <div aria-busy="true" class="flex flex-col gap-3" data-testid="now-skeleton">
        <span class="sr-only">Loading what needs attention…</span>
        {#each [0, 1, 2] as n (n)}
          <div class="h-16 animate-pulse rounded-md bg-border"></div>
        {/each}
      </div>
    {/if}
  {:else}
    {@const data = view.attention}
    {#if docked}
      <NowDock layout={dock} hidden={hiddenWidgets} count={(key) => widgetCount(key, data)} open={(key) => widgetOpen(dock, key)} onchange={arrange} ontoggle={toggleWidget} body={widgetBody} {headerExtra} />
    {:else}
      <div class="grid gap-6">
        <section aria-labelledby="needs-heading" class="min-w-0" data-testid="now-needs">
          <h3 id="needs-heading" class="mb-3 text-lg font-semibold">Needs me</h3>
          <div class="flex flex-col gap-3" data-testid="now-bands">
            {#each BANDS as band (band.key)}
              {@const count = bandCount(data.counts, band)}
              {@render fold(band.key, band.title, count, `band-${band.key}`, 'band-toggle', 'band-count', 'h4')}
            {/each}
          </div>
        </section>
        <section aria-label="In flight and recently touched" class="flex min-w-0 flex-col gap-3" data-testid="now-activity">
          {@render fold('flight', 'In flight', flightList.length, 'now-flight', 'widget-toggle', 'flight-count', 'h3')}
          {#if conflictList.length > 0}
            {@render fold('conflicts', 'Conflicts', conflictList.length, 'now-conflicts-panel', 'widget-toggle', 'conflicts-count', 'h3')}
          {/if}
          {@render fold('recent', 'Recently touched', recentList.length, 'now-recent', 'widget-toggle', 'recent-count', 'h3')}
        </section>
      </div>
    {/if}
  {/if}
</section>

<Toast message={toast.message} seq={toast.seq} onclear={() => (toast = clearToast(toast))} />

{#if closing !== undefined}
  {@const confirm = closing}
  <Dialog label="Close tasks" onclose={() => (closing = undefined)} initialFocus="select[name=resolution]">
    <NowCloseConfirm {confirm} onchoose={(resolution) => (closing = withResolution(confirm, resolution))} onconfirm={() => void closeBatch()} oncancel={() => (closing = undefined)} />
  </Dialog>
{/if}

{#if acking !== undefined}
  {@const confirm = acking}
  <Dialog label={ackHeading(confirm)} onclose={() => (acking = undefined)} initialFocus="[data-cancel]">
    <NowAckConfirm {confirm} onconfirm={() => void ackBatch()} oncancel={() => (acking = undefined)} />
  </Dialog>
{/if}

{#if acting.open !== undefined}
  {@const target = acting.open.target}
  {#if acting.open.kind === 'answer'}
    <Dialog label="Answer {target}" pinned guard={answerGuard} onclose={() => actions.cancel()}>
      <AnswerForm guard={answerGuard} ask={acting.ask} error={acting.error} onsubmit={(reply) => perform('answer', target, reply)} oncancel={() => actions.cancel()} />
    </Dialog>
  {:else if acting.open.kind === 'withdraw'}
    <Dialog label="Withdraw {target}" onclose={() => actions.cancel()} initialFocus="input[name=text]">
      <TaskNoteForm heading="Withdraw {target}" label="Reason (optional)" hint="Why the ask is withdrawn, in up to 200 characters." submitLabel="Withdraw ask" error={acting.error} onsubmit={(reason) => perform('withdraw', target, reason)} oncancel={() => actions.cancel()} />
    </Dialog>
  {:else if acting.open.kind === 'check'}
    <Dialog label="Record check" onclose={() => actions.cancel()} initialFocus="input[name=text]">
      <TaskNoteForm heading="Record check on {target}" label="Summary" hint="What the check found, in up to 200 characters. The next check is due one cadence from now." submitLabel="Record check" error={acting.error} onsubmit={(summary) => perform('check', target, summary)} oncancel={() => actions.cancel()} />
    </Dialog>
  {:else if acting.open.kind === 'acknowledge'}
    <Dialog label="Acknowledge {target}" onclose={() => actions.cancel()}>
      <InitiativeConfirm heading="Acknowledge {target}" body={ACK_BODY} confirm="Acknowledge lease" error={acting.error} onconfirm={() => perform('acknowledge', target)} oncancel={() => actions.cancel()} />
    </Dialog>
  {:else if acting.open.kind === 'close'}
    <Dialog label="Close task" onclose={() => actions.cancel()} initialFocus="select[name=resolution]">
      <TaskCloseForm ref={target} error={acting.error} onconfirm={(resolution: Resolution) => perform('close', target, resolution)} oncancel={() => actions.cancel()} />
    </Dialog>
  {/if}
{/if}
