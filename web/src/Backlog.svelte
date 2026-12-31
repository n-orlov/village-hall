<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';
  import ChipFilter from './ChipFilter.svelte';
  import { BacklogStore, chipOf, chipTone, groupByInitiative, watchBacklog, type BacklogState } from './lib/backlog';
  import { BACKLOG_VIEW, backlogFiltered, backlogTagChoices, backlogViewHash, openBacklog, queryOfHash, viewFromQuery, viewToQuery, withoutTask, type BacklogViewState } from './lib/backlogView';
  import { openSlugs, QUICK_ADD_INITIATIVE, quickAddOptions, QuickAddStore, type QuickAddState } from './lib/backlogQuickAdd';
  import { ownMarks, startCommand, startCopyToast, tileHint } from './lib/backlogTile';
  import { BacklogCollapse } from './lib/backlogCollapse';
  import { pageVisit } from './lib/visit';
  import { keyAction, keyTarget, moveControls, refocusAfterAnswer, type MoveAction, type MoveBody } from './lib/backlogOrder';
  import { DragController, type Box, type DragView, type Geometry } from './lib/backlogDrag';
  import { copyText } from './lib/clipboard';
  import { absoluteTime, relativeTime } from './lib/format';
  import { TaskDialogHost, taskFromQuery } from './lib/taskDialogHost';
  import BulkBar from './BulkBar.svelte';
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';
  import SelectBox from './SelectBox.svelte';
  import TagChips from './TagChips.svelte';
  import TaskPreview from './TaskPreview.svelte';
  import TasksBulkConfirm from './TasksBulkConfirm.svelte';
  import Toast from './Toast.svelte';
  import { BatchRunner, type Outcome } from './lib/batch';
  import {
    MOVE_PROGRESS,
    MOVE_VERB,
    backlogBulkDisabled,
    blockLabel,
    blockOrder,
    blockStep,
    moveMessage,
    groupAria,
    groupLabel,
    groupState,
    groupsToOpen,
    movableCount,
    pickGroup,
    pickTile,
    planBlockMove,
    tileLabel,
    type BlockAction,
  } from './lib/backlogBulk';
  import { refocusAfterBatch } from './lib/focustrap';
  import { Selection } from './lib/selection';
  import { actionLabel } from './lib/tasksBulk';
  import { confirmItems, confirmHeading, confirmStep, openTasksConfirm, progressVerb, summaryVerb, withTasksResolution, type TasksConfirm } from './lib/tasksBulkRun';
  import { clear as clearToast, quiet, say, type ToastSignal } from './lib/toastSignal';
  import type { ChipState, TagChoice } from './lib/chipFilter';
  import { replaceHash } from './lib/historyEntry';
  import { InitiativesApi } from './lib/initiatives';
  import { live } from './lib/live';
  import { toneClasses } from './lib/presentation';
  import { hashPath } from './lib/routes';
  import { currentBrowser } from './lib/session';
  import { showsSkeleton, TasksApi } from './lib/tasks';
  import { taskHref } from './lib/taskPage';
  import { clearViewQuery, currentViewEnv, openView, pageStorage, saveViewQuery } from './lib/viewState';

  // The shell hands every view `csrf` and `param`; the Backlog only reads.
  let { csrf }: { csrf?: string; param?: string } = $props();

  // The toggles and chips live in the fragment query and are saved under vh.view.v1.backlog: a fragment with a query wins and is
  // saved; a bare one restores the saved query (in place, before the first fetch). The data layer is lib/backlog.ts, the state
  // lib/backlogView.ts.
  const viewEnv = currentViewEnv();
  const found = openBacklog(viewEnv, window.location.hash);
  const opened = found.state;
  const browser = currentBrowser();
  let view: BacklogState = $state({ tasks: [], loading: true, error: undefined, answersFilter: false });
  let shown: BacklogViewState = $state(opened);
  // The task dialog (`task` in the fragment) opens on a new history entry, so Back closes it; its history is lib/taskDialogHost.ts's,
  // the same host the Timeline's preview uses, so the Backlog and the Timeline open the same dialog.
  let preview: string | undefined = $state(found.task);
  const dialog = new TaskDialogHost({ hashFor: (task) => backlogViewHash(shown, task), changed: (task) => (preview = task) }, found.task);
  let toast = $state<ToastSignal>(quiet);
  const store = new BacklogStore(new TasksApi(browser, () => csrf ?? ''), (s) => (view = s), opened);
  const tasksApi = new TasksApi(browser, () => csrf ?? '');
  const initiativesApi = new InitiativesApi(browser, () => csrf ?? '');
  // The quick-add box: the initiative stays chosen for the visit (it is not saved, so a reload goes back to the inbox), the title
  // clears once filed, and the new tile comes from the stream, or from the create response when the stream is down (store.created).
  let quick: QuickAddState = $state({ busy: false, titleError: undefined, error: undefined });
  const quickStore = new QuickAddStore(tasksApi, (s) => (quick = s));
  let quickTitle = $state('');
  let quickInitiative = $state(QUICK_ADD_INITIATIVE);
  let openInitiatives: string[] = $state([]);
  let quickInput: HTMLInputElement | undefined = $state();
  const quickChoices = $derived(quickAddOptions(openInitiatives, quickInitiative));
  // The chips on offer: the initiatives of the board, and every tag seen so far (tasks, initiatives) plus the chosen ones.
  let initiatives: string[] = $state([]);
  let tagChoices: TagChoice[] = $state([]);
  const groups = $derived(groupByInitiative(view.tasks));
  const empty = $derived(!view.loading && view.error === undefined && groups.length === 0);

  // The collapsed groups (lib/backlogCollapse.ts), loaded before the first draw and saved at each change. A collapsed group
  // draws its header only; its tasks stay in `groups`, so the counts, the ticks and the bulk actions still cover them.
  // They are saved only while the signed-in visit this view was opened in is running (lib/visit.ts).
  const collapse = new BacklogCollapse(pageStorage(), (slugs) => (collapsed = slugs), pageVisit.running(pageStorage()));
  let collapsed: ReadonlySet<string> = $state.raw(collapse.collapsed);
  const CHEVRON_DOWN = 'M6 9l6 6 6-6';
  const CHEVRON_RIGHT = 'M9 18l6-6-6-6';
  const drawnSlugs = () => groups.map((g) => g.initiative);
  // A saved slug goes once its initiative is not open and no group of it is drawn. While the skeleton shows, the groups
  // are still to be read, so none is reported.
  $effect(() => {
    if (!showsSkeleton(view.loading, view.tasks.length)) collapse.draw(drawnSlugs());
  });

  $effect(() => {
    // The tags the tiles carry join the choices; reading `tagChoices` untracked keeps the effect off its own write.
    const tasks = view.tasks;
    const chosen = shown.chips.tags;
    tagChoices = untrack(() => backlogTagChoices(tagChoices, tasks, [], chosen));
  });

  // Bulk actions (PRD R8): the one selection over the tiles by ref (groups in display order), the one runner, a confirm for Close.
  const selection = new Selection();
  const runner = new BatchRunner();
  let confirming: TasksConfirm | undefined = $state.raw();
  let runningVerb = $state(MOVE_PROGRESS);
  let barHeight = $state(0);
  let opener: HTMLElement | null = null;
  // The tiles shown answer the filters only when no read is out or failed; until then the ticks stay as they are.
  const bulkOff = $derived(backlogBulkDisabled(view));
  $effect(() => selection.setStale(bulkOff));
  $effect(() => selection.setVisible(groups.flatMap((g) => g.tasks.map((t) => t.ref))));
  const ticked = $derived(groups.flatMap((g) => g.tasks.filter((t) => $selection.has(t.ref))));
  const refsOf = (group: { tasks: { ref: string }[] }) => group.tasks.map((t) => t.ref);

  const movable = $derived(movableCount(groups, new Set($selection.keys)));
  const barActions = $derived([
    ...(['top', 'bottom'] as BlockAction[]).map((action) => {
      const count = movable;
      return { label: blockLabel(action, count), off: count === 0, testid: `bulk-${action}`, run: () => void runMove(action) };
    }),
    { label: actionLabel('close', ticked.length), off: ticked.length === 0, testid: 'bulk-close', run: () => openClose() },
  ]);

  // To top and To bottom: the new order shows at once, live refreshes wait, and the order is read once when the batch settles.
  async function runMove(action: BlockAction) {
    if (bulkOff || runner.running) return;
    const plan = planBlockMove(action, groups, new Set($selection.keys));
    const from = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    runningVerb = MOVE_PROGRESS;
    void store.holdBatch(true);
    store.showBlock((tasks) => blockOrder(tasks, plan));
    const step = blockStep(plan, (ref, _to, body) => sendMove(ref, body));
    const result = await runner.run(plan.items, step, { selection, verb: MOVE_VERB });
    if (result !== undefined) openMissed(result.outcomes);
    await store.holdBatch(false);
    if (result !== undefined) toast = say(toast, result.summary);
    await settleFocus(from);
  }

  // One request of a block move, sent as it is (the block is already drawn): a refusal or a failure is the item's message.
  const sendMove = (ref: string, body: MoveBody) => moveMessage(() => tasksApi.move(ref, body));

  function openClose() {
    if (bulkOff || runner.running || ticked.length === 0) return;
    opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    confirming = openTasksConfirm('close', ticked);
  }

  async function runClose() {
    const confirm = confirming;
    confirming = undefined;
    if (confirm === undefined) return;
    runningVerb = progressVerb('close');
    const result = await runner.run(confirmItems(confirm), confirmStep(tasksApi, confirm), { selection, verb: summaryVerb('close') });
    if (result !== undefined) {
      toast = say(toast, result.summary);
      openMissed(result.outcomes);
    }
    void store.refresh();
    await settleFocus(opener);
  }

  // A collapsed group with a failed or skipped tile is opened, and saved so, for the reason on the tile to be read, once the
  // list is up to date again. Called before the read that follows the batch is begun, so that read counts.
  function openMissed(outcomes: readonly Outcome[]) {
    void store.upToDate().then(async () => {
      await tick(); // the selection has taken the tiles drawn
      const slugs = groupsToOpen(outcomes, groups, collapsed, (ref) => selection.reason(ref));
      if (slugs.length > 0) collapse.expand(slugs);
    });
  }

  // The bar's button that started the batch was off while it ran: focus goes back to it if nothing else took it.
  async function settleFocus(from: HTMLElement | null) {
    await tick();
    const idle = document.activeElement === null || document.activeElement === document.body;
    refocusAfterBatch<HTMLElement>(from, (el) => el.isConnected && !el.matches(':disabled'), idle)?.focus();
  }

  // A change rewrites the fragment in place (no history entry per choice), saves the query and reads again.
  function apply(next: BacklogViewState) {
    shown = next;
    replaceHash(backlogViewHash(next));
    saveViewQuery(viewEnv.storage, BACKLOG_VIEW, viewToQuery(next));
    void store.navigate(next);
  }

  const setChips = (chips: ChipState) => apply({ ...shown, chips });

  // Clear filters: the defaults, and nothing saved.
  function clear() {
    shown = viewFromQuery('');
    replaceHash('#/backlog');
    clearViewQuery(viewEnv.storage, BACKLOG_VIEW);
    void store.navigate(shown);
  }

  // The fragment edited by hand, or Back after a link with another query. A bare '#/backlog' restores the saved query.
  function hashChanged() {
    if (hashPath(window.location.hash) !== '#/backlog') return;
    const query = queryOfHash(window.location.hash);
    dialog.follow(taskFromQuery(query)); // Back from the dialog's entry closes it; Forward opens it again
    const next = viewFromQuery(openView(viewEnv, BACKLOG_VIEW, '#/backlog', withoutTask(query)));
    if (viewToQuery(next) === viewToQuery(shown)) return;
    shown = next;
    void store.navigate(next);
  }

  async function quickAdd(event: Event) {
    event.preventDefault();
    const outcome = await quickStore.submit(quickInitiative, quickTitle);
    if (outcome.kind === 'filed') {
      quickTitle = '';
      // A collapsed group the task went into is opened, and saved so: the task's initiative, as the select may have changed
      // while the request was out. A group drawn expanded here is left as saved.
      if (collapsed.has(outcome.task.initiative)) collapse.expand([outcome.task.initiative]);
      // With the stream down the create response is drawn at once, among the groups in initiative creation order: an initiative
      // made behind the page is read first (best effort) so its group lands in the place `sort=rank` gives it.
      if (live().state !== 'live') await readInitiativeOrder();
      store.created(outcome.task, live().state);
    }
    quickInput?.focus();
  }

  // Copy vh start: the command for the task, on the clipboard, and the outcome in a toast.
  async function copyStart(task: { ref: string; title: string }) {
    const command = startCommand(task.ref, task.title);
    toast = say(toast, startCopyToast(command, await copyText(navigator.clipboard, command)));
  }

  // The four buttons of a tile in the order drawn; the names are what a screen reader hears.
  const MOVE_BUTTONS: { action: MoveAction; label: string }[] = [
    { action: 'top', label: 'To top' },
    { action: 'up', label: 'Move up' },
    { action: 'down', label: 'Move down' },
    { action: 'bottom', label: 'To bottom' },
  ];

  // A tile moved by a button or a key: one POST /move, the order shown at once, a refusal toasted with the order put back.
  async function moveTo(ref: string, to: number | undefined) {
    if (to === undefined) return;
    const failure = await store.move(ref, to, (request) => tasksApi.move(request.ref, request.body));
    if (failure !== undefined) toast = say(toast, failure);
  }

  // The handle of the tile `ref`: moving a tile in the list takes the focus off it.
  const handleOf = (ref: string) => document.querySelector<HTMLElement>(`[data-testid=backlog-tile][data-ref="${ref}"] [data-testid=backlog-tile-handle]`);

  // The handle of the tile `ref`, focused again.
  function focusHandle(ref: string, scroll = true) {
    handleOf(ref)?.focus({ preventScroll: !scroll });
  }

  // ArrowUp, ArrowDown, Home and End on the handle move its task; the handle keeps the focus though the tile moves in the list. The
  // focus comes back as soon as the new order is drawn, not when the request answers, so the next key reaches the handle; and again
  // once it answers, in case a refusal put the old order back, but only when the focus is nowhere or still on the handle: focus the
  // user moved elsewhere meanwhile is not taken from them (refocusAfterAnswer).
  async function handleKey(event: KeyboardEvent, ref: string, index: number, count: number) {
    const to = keyTarget(event.key, index, count);
    if (keyAction(event.key) === undefined) return;
    event.preventDefault();
    if (to === undefined) return;
    const moved = moveTo(ref, to);
    await tick();
    focusHandle(ref);
    await moved;
    await tick();
    const handle = handleOf(ref);
    if (refocusAfterAnswer(document.activeElement, document.body, handle)) handle?.focus();
  }

  // Dragging the handle (lib/backlogDrag.ts): pointer events, so a mouse, a finger and a pen all drag. The controller reads the group's
  // boxes from the page, shows a placeholder at the gap, scrolls at the edges and calls `dropped` once on a drop inside the group.
  let drag: DragView | undefined = $state();

  function box(element: Element): Box {
    const r = element.getBoundingClientRect();
    return { left: r.left, top: r.top, width: r.width, height: r.height };
  }

  function groupGeometry(initiative: string): Geometry | undefined {
    const sections = Array.from(document.querySelectorAll<HTMLElement>('[data-testid=backlog-group]'));
    const list = sections.find((s) => s.dataset.initiative === initiative)?.querySelector('[data-testid=backlog-tiles]');
    if (list === null || list === undefined) return undefined;
    return { group: box(list), tiles: Array.from(list.querySelectorAll(':scope > [data-testid=backlog-tile]')).map(box) };
  }

  async function dropped(ref: string, to: number) {
    const moved = moveTo(ref, to);
    await tick();
    focusHandle(ref, false); // the page stays where the drag left it
    await moved;
  }

  const dragger = new DragController({
    geometry: groupGeometry,
    viewportHeight: () => window.innerHeight,
    scrollBy: (dy) => window.scrollBy(0, dy),
    frame: (callback) => {
      const id = requestAnimationFrame(callback);
      return () => cancelAnimationFrame(id);
    },
    show: (view) => (drag = view),
    drop: (ref, to) => void dropped(ref, to),
    hold: (on) => store.hold(on),
  });

  function pressHandle(event: PointerEvent, task: { ref: string; initiative: string }, index: number) {
    if (!event.isPrimary || event.button !== 0) return;
    const accepted = dragger.down({ pointerId: event.pointerId, point: { x: event.clientX, y: event.clientY }, ref: task.ref, group: task.initiative, index });
    if (accepted) (event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
  }

  const moveHandle = (event: PointerEvent) => dragger.move(event.pointerId, { x: event.clientX, y: event.clientY });
  const releaseHandle = (event: PointerEvent) => dragger.up(event.pointerId, { x: event.clientX, y: event.clientY });

  // A collapse cancels a drag of a tile of the group, as Escape does: the tile leaves the page.
  function toggleGroup(initiative: string) {
    dragger.cancelIn([initiative]);
    collapse.toggle(initiative);
  }

  function collapseAll() {
    const slugs = drawnSlugs();
    dragger.cancelIn(slugs);
    collapse.collapse(slugs);
  }

  // Escape ends a drag with the order as it was.
  function escape(event: KeyboardEvent) {
    if (event.key !== 'Escape' || !dragger.following) return;
    event.preventDefault();
    dragger.cancel();
  }

  // The open initiatives, for the quick-add select and the collapsed groups: of overlapping reads the newest begun that
  // succeeds wins. A failed read changes nothing.
  async function readOpenInitiatives() {
    const started = collapse.beginRead();
    try {
      const open = openSlugs(await initiativesApi.list('open'));
      if (collapse.takeRead(started, open)) openInitiatives = open;
    } catch {
      // the select keeps what it has
    }
  }

  // The initiatives in creation order (the list is by id), which is where a group the create response opens goes among the others,
  // and what an initiative chip spelled as a ULID or in capitals names.
  async function readInitiativeOrder() {
    try {
      await store.readCatalog(() => initiativesApi.list('all'));
    } catch {
      // the order already known stays
    }
  }

  onMount(() => {
    void store.load();
    // The initiative chips: one read, the catalog as it is now; a failed read leaves the chips to the initiatives the fragment names.
    void readOpenInitiatives();
    void store
      .readCatalog(() => initiativesApi.list('all'))
      .then((list) => {
        initiatives = list.map((i) => i.slug);
        tagChoices = backlogTagChoices(tagChoices, [], list, shown.chips.tags);
      })
      .catch(() => undefined);
    // A change elsewhere refreshes the tiles in place: no skeleton, so scroll and an open dialog stay.
    return watchBacklog(live(), () => {
      void readOpenInitiatives();
      return store.refresh();
    });
  });
</script>

<svelte:window onhashchange={hashChanged} onkeydown={escape} />

<section aria-labelledby="backlog-heading" class="vh-dense mx-auto w-full max-w-[1280px] pb-16 md:pb-0 {drag === undefined ? '' : 'select-none'}" data-testid="backlog-view">
  <h2 id="backlog-heading" class="mb-4 text-xl font-bold">Backlog</h2>

  <form class="mb-4 flex flex-col gap-2 md:flex-row md:items-start" data-testid="backlog-quickadd" onsubmit={quickAdd} novalidate>
    <div class="min-w-0 flex-1">
      <label for="backlog-quickadd-title" class="sr-only">New task title</label>
      <input
        id="backlog-quickadd-title"
        bind:this={quickInput}
        bind:value={quickTitle}
        oninput={() => quickStore.edited()}
        class="block min-h-11 w-full rounded-md border bg-surface px-3 py-2 text-base text-text {quick.titleError === undefined ? 'border-border' : 'border-danger'}"
        placeholder="Add a task"
        autocomplete="off"
        aria-invalid={quick.titleError === undefined ? undefined : 'true'}
        aria-describedby={quick.titleError === undefined ? undefined : 'backlog-quickadd-title-error'}
        data-testid="backlog-quickadd-title"
      />
      {#if quick.titleError !== undefined}
        <p id="backlog-quickadd-title-error" class="mt-1 text-sm text-danger" data-testid="backlog-quickadd-title-error">{quick.titleError}</p>
      {/if}
    </div>
    <div>
      <label for="backlog-quickadd-initiative" class="sr-only">Initiative</label>
      <select id="backlog-quickadd-initiative" bind:value={quickInitiative} class="block min-h-11 w-full max-w-full rounded-md border border-border bg-surface px-3 py-2 text-base text-text md:w-56" data-testid="backlog-quickadd-initiative">
        {#each quickChoices as slug (slug)}<option value={slug}>{slug}</option>{/each}
      </select>
    </div>
    <button type="submit" class="min-h-11 rounded-md border border-accent px-4 text-sm font-medium text-accent" aria-busy={quick.busy} data-testid="backlog-quickadd-add">Add</button>
  </form>
  <div role="alert">
    {#if quick.error !== undefined}
      <p class="mb-4 rounded-md border border-danger px-3 py-2 text-sm text-danger" data-testid="backlog-quickadd-error">{quick.error}</p>
    {/if}
  </div>

  <div class="mb-4 flex flex-wrap items-center gap-2" data-testid="backlog-toggles">
    <!-- The checkbox itself covers the whole 44 px pill (invisible, as in Now's Exclude closed), so it is its own hit area. -->
    <label class="relative flex min-h-11 cursor-pointer items-center gap-2 rounded-md border border-border px-3 text-sm font-medium text-text has-[:checked]:border-accent has-[:checked]:bg-surface has-[:checked]:font-semibold has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-accent">
      <input type="checkbox" class="absolute -inset-px h-[calc(100%+2px)] w-[calc(100%+2px)] cursor-pointer text-base opacity-0" checked={shown.notReady} data-testid="backlog-notready" onchange={(e) => apply({ ...shown, notReady: e.currentTarget.checked })} />
      <span aria-hidden="true" class="inline-flex h-5 w-5 items-center justify-center rounded border border-border text-xs {shown.notReady ? 'border-accent bg-accent text-surface-raised' : ''}">{shown.notReady ? '✓' : ''}</span>
      Show not ready
    </label>
    <label class="relative flex min-h-11 cursor-pointer items-center gap-2 rounded-md border border-border px-3 text-sm font-medium text-text has-[:checked]:border-accent has-[:checked]:bg-surface has-[:checked]:font-semibold has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-accent">
      <input type="checkbox" class="absolute -inset-px h-[calc(100%+2px)] w-[calc(100%+2px)] cursor-pointer text-base opacity-0" checked={shown.watch} data-testid="backlog-watch" onchange={(e) => apply({ ...shown, watch: e.currentTarget.checked })} />
      <span aria-hidden="true" class="inline-flex h-5 w-5 items-center justify-center rounded border border-border text-xs {shown.watch ? 'border-accent bg-accent text-surface-raised' : ''}">{shown.watch ? '✓' : ''}</span>
      Show watch
    </label>
    <!-- Both act on the groups drawn: a group the filters hide keeps its state. -->
    {#if groups.length > 0}
      <button type="button" class="min-h-11 rounded-md border border-border px-4 text-sm font-medium text-text" data-testid="backlog-collapse-all" onclick={collapseAll}>Collapse all</button>
      <button type="button" class="min-h-11 rounded-md border border-border px-4 text-sm font-medium text-text" data-testid="backlog-expand-all" onclick={() => collapse.expand(drawnSlugs())}>Expand all</button>
    {/if}
    {#if backlogFiltered(shown)}
      <button type="button" class="min-h-11 rounded-md border border-border px-4 text-sm font-medium text-text" data-testid="clear-filters" onclick={clear}>Clear filters</button>
    {/if}
  </div>
  <div class="mb-4">
    <ChipFilter tags={tagChoices} {initiatives} value={shown.chips} onchange={setChips} />
  </div>

  {#if view.error !== undefined}
    <p role="alert" class="mb-4 rounded-md border border-danger px-3 py-2 text-sm text-danger" data-testid="backlog-error">{view.error}</p>
  {/if}

  {#if showsSkeleton(view.loading, view.tasks.length)}
    <div aria-busy="true" class="flex flex-col gap-3" data-testid="backlog-skeleton">
      <span class="sr-only">Loading the backlog…</span>
      {#each [0, 1, 2] as n (n)}
        <div class="flex flex-col gap-2 rounded-md border border-border bg-surface-raised p-4">
          <div class="h-4 w-2/3 animate-pulse rounded-md bg-border"></div>
          <div class="h-4 w-1/3 animate-pulse rounded-md bg-border"></div>
        </div>
      {/each}
    </div>
  {:else if empty}
    <p class="rounded-md border border-dashed border-border px-4 py-8 text-center text-text-muted" data-testid="backlog-empty">
      {backlogFiltered(shown) ? 'No task matches these filters.' : 'Nothing is ready to start. Add a task with the quick-add box.'}
    </p>
  {:else}
    <div class="flex flex-col gap-6" aria-busy={view.loading}>
      {#each groups as group (group.initiative)}
        {@const refs = refsOf(group)}
        {@const all = groupState(refs, (ref) => $selection.has(ref))}
        {@const folded = collapsed.has(group.initiative)}
        <section aria-labelledby="backlog-group-{group.initiative}" data-testid="backlog-group" data-initiative={group.initiative}>
          <div class="mb-2 flex items-center gap-1">
            <!-- size-11, not min-h-11: the toggle keeps 44 px in the compact density too. -->
            <button
              type="button"
              class="inline-flex size-11 shrink-0 items-center justify-center rounded-md text-text-muted"
              aria-label="Tasks in {group.initiative}"
              aria-expanded={!folded}
              data-testid="backlog-group-toggle"
              onclick={() => toggleGroup(group.initiative)}><Icon d={folded ? CHEVRON_RIGHT : CHEVRON_DOWN} class="size-5" /></button
            >
            <SelectBox label={groupLabel(group.initiative)} checked={all === 'all'} mixed={all === 'some'} ariaChecked={groupAria(all)} disabled={bulkOff || $runner.running} testid="select-group" onpick={() => pickGroup(selection, refs)} />
            <h3 id="backlog-group-{group.initiative}" class="flex min-w-0 flex-wrap items-center gap-x-2 text-lg font-semibold">
              <a class="inline-flex min-h-11 min-w-11 max-w-full items-center text-accent wrap-anywhere hover:underline" href="#/i/{group.initiative}" data-testid="backlog-group-link">{group.initiative}</a>
              <span class="text-sm font-medium text-text-muted" data-testid="backlog-group-count">{group.tasks.length}</span>
            </h3>
          </div>
          {#if !folded}
            <ul class="relative grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3" data-testid="backlog-tiles">
              {#each group.tasks as task, index (task.id)}
                {@const chip = chipOf(task)}
                {@const hint = tileHint(task.description)}
                {@const controls = moveControls(index, group.tasks.length)}
                <li class="min-w-0 rounded-md border bg-surface-raised p-4 {drag?.ref === task.ref ? 'border-dashed border-accent shadow-lg' : 'border-border'}" data-testid="backlog-tile" data-ref={task.ref} data-dragging={drag?.ref === task.ref ? 'true' : undefined}>
                  <div class="flex items-start gap-1">
                    <SelectBox label={tileLabel(task.title)} checked={$selection.has(task.ref)} disabled={bulkOff} testid="select-tile" onpick={(shift) => pickTile(selection, refs, task.ref, shift)} />
                    <button type="button" class="min-h-11 min-w-0 max-w-full text-left font-medium text-accent wrap-anywhere hover:underline" data-testid="backlog-tile-title" onclick={() => dialog.open(task.ref)}>{task.title}</button>
                  </div>
                  {#if $selection.reason(task.ref) !== undefined}
                    <p role="alert" class="mt-1 rounded-md border border-danger px-3 py-2 text-sm text-danger wrap-anywhere" data-testid="bulk-row-error">{$selection.reason(task.ref)}</p>
                  {/if}
                  {#if chip !== undefined}
                    <span class="mt-1 inline-block rounded-md border px-2 py-0.5 text-xs font-medium {toneClasses(chipTone(chip))}" data-testid="backlog-tile-chip" data-chip={chip}>{chip}</span>
                  {/if}
                  {#if hint !== ''}
                    <p class="mt-1 text-sm text-text-muted wrap-anywhere" data-testid="backlog-tile-hint">{hint}</p>
                  {/if}
                  {#if task.tags.length > 0}
                    <div class="mt-2" data-testid="backlog-tile-tags"><TagChips marks={ownMarks(task.tag_marks)} ref={task.ref} /></div>
                  {/if}
                  <div class="mt-1 flex flex-wrap items-center gap-x-4">
                    <a class="inline-flex min-h-11 min-w-11 items-center font-mono text-sm text-accent hover:underline" href={taskHref(task.ref)} data-testid="backlog-tile-ref">{task.ref}</a>
                    <time class="text-sm text-text-muted" datetime={task.created_at} title={absoluteTime(task.created_at)} data-testid="backlog-tile-age">{relativeTime(task.created_at, new Date())}</time>
                    <button type="button" class="min-h-11 rounded-md border border-border px-3 text-sm font-medium text-text" data-testid="backlog-tile-copy" onclick={() => copyStart(task)}>Copy vh start</button>
                  </div>
                  {#if task.kind === 'work'}
                    <div class="mt-1 flex flex-wrap items-center gap-2" role="group" aria-label="Order of {task.title}" data-testid="backlog-tile-order">
                      <button
                        type="button"
                        class="inline-flex min-h-11 min-w-11 touch-none items-center justify-center rounded-md border border-border px-3 text-lg leading-none text-text-muted"
                        aria-label="Reorder {task.title}"
                        aria-keyshortcuts="ArrowUp ArrowDown Home End"
                        data-testid="backlog-tile-handle"
                        onkeydown={(e) => handleKey(e, task.ref, index, group.tasks.length)}
                        onpointerdown={(e) => pressHandle(e, task, index)}
                        onpointermove={moveHandle}
                        onpointerup={releaseHandle}
                        onpointercancel={() => dragger.cancel()}
                        onlostpointercapture={() => dragger.cancel()}><span aria-hidden="true">⠿</span></button
                      >
                      {#each MOVE_BUTTONS as button (button.action)}
                        <button
                          type="button"
                          class="min-h-11 min-w-11 rounded-md border border-border px-3 text-sm font-medium text-text disabled:opacity-50"
                          disabled={controls[button.action].disabled}
                          data-testid="backlog-move-{button.action}"
                          onclick={() => moveTo(task.ref, controls[button.action].target)}>{button.label}</button
                        >
                      {/each}
                    </div>
                  {/if}
                </li>
              {/each}
              {#if drag?.placeholder !== undefined && drag.group === group.initiative}
                <li
                  aria-hidden="true"
                  class="pointer-events-none absolute rounded-full bg-accent"
                  style="left: {drag.placeholder.left}px; top: {drag.placeholder.top}px; width: {drag.placeholder.width}px; height: {drag.placeholder.height}px;"
                  data-testid="backlog-drop-placeholder"
                ></li>
              {/if}
            </ul>
          {/if}
        </section>
      {/each}
    </div>
  {/if}
  <BulkBar {selection} {runner} verb={runningVerb} label="Bulk actions on tiles" bind:height={barHeight} actions={barActions} />
</section>

{#if confirming !== undefined}
  {@const confirm = confirming}
  <Dialog label={confirmHeading(confirm)} onclose={() => (confirming = undefined)} initialFocus="select[name=resolution]">
    <TasksBulkConfirm
      {confirm}
      inUse={[]}
      onresolution={(resolution) => (confirming = withTasksResolution(confirm, resolution))}
      ontag={() => undefined}
      onconfirm={() => void runClose()}
      oncancel={() => (confirming = undefined)}
    />
  </Dialog>
{/if}

{#if preview !== undefined}
  <TaskPreview csrf={csrf ?? ''} ref={preview} onclose={() => dialog.close()} guard={dialog.guard} />
{/if}
<Toast message={toast.message} seq={toast.seq} onclear={() => (toast = clearToast(toast))} />
