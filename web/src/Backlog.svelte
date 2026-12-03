<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import ChipFilter from './ChipFilter.svelte';
  import { BacklogStore, chipOf, chipTone, groupByInitiative, watchBacklog, type BacklogState } from './lib/backlog';
  import { BACKLOG_VIEW, backlogFiltered, backlogTagChoices, backlogViewHash, queryOfHash, viewFromQuery, viewToQuery, type BacklogViewState } from './lib/backlogView';
  import type { ChipState, TagChoice } from './lib/chipFilter';
  import { replaceHash } from './lib/historyEntry';
  import { InitiativesApi } from './lib/initiatives';
  import { live } from './lib/live';
  import { toneClasses } from './lib/presentation';
  import { hashPath } from './lib/routes';
  import { currentBrowser } from './lib/session';
  import { TasksApi } from './lib/tasks';
  import { taskHref } from './lib/taskPage';
  import { clearViewQuery, currentViewEnv, openView, saveViewQuery } from './lib/viewState';

  // The shell hands every view `csrf` and `param`; the Backlog only reads.
  let { csrf }: { csrf?: string; param?: string } = $props();

  // The toggles and chips live in the fragment query and are saved under vh.view.v1.backlog: a fragment with a query wins and is
  // saved; a bare one restores the saved query (in place, before the first fetch). The data layer is lib/backlog.ts, the state
  // lib/backlogView.ts.
  const viewEnv = currentViewEnv();
  const opened = viewFromQuery(openView(viewEnv, BACKLOG_VIEW, '#/backlog', queryOfHash(window.location.hash)));
  const browser = currentBrowser();
  let view: BacklogState = $state({ tasks: [], loading: true, error: undefined });
  let shown: BacklogViewState = $state(opened);
  const store = new BacklogStore(new TasksApi(browser, () => csrf ?? ''), (s) => (view = s), opened);
  const initiativesApi = new InitiativesApi(browser, () => csrf ?? '');
  // The chips on offer: the initiatives of the board, and every tag seen so far (tasks, initiatives) plus the chosen ones.
  let initiatives: string[] = $state([]);
  let tagChoices: TagChoice[] = $state([]);
  const groups = $derived(groupByInitiative(view.tasks));
  const empty = $derived(!view.loading && view.error === undefined && groups.length === 0);

  $effect(() => {
    // The tags the tiles carry join the choices; reading `tagChoices` untracked keeps the effect off its own write.
    const tasks = view.tasks;
    const chosen = shown.chips.tags;
    tagChoices = untrack(() => backlogTagChoices(tagChoices, tasks, [], chosen));
  });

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
    const next = viewFromQuery(openView(viewEnv, BACKLOG_VIEW, '#/backlog', queryOfHash(window.location.hash)));
    if (viewToQuery(next) === viewToQuery(shown)) return;
    shown = next;
    void store.navigate(next);
  }

  onMount(() => {
    void store.load();
    // The initiative chips: one read, the catalog as it is now; a failed read leaves the chips to the initiatives the fragment names.
    void initiativesApi
      .list('all')
      .then((list) => {
        initiatives = list.map((i) => i.slug);
        tagChoices = backlogTagChoices(tagChoices, [], list, shown.chips.tags);
      })
      .catch(() => undefined);
    // A change elsewhere refreshes the tiles in place: no skeleton, so scroll and an open dialog stay.
    return watchBacklog(live(), () => store.refresh());
  });
</script>

<svelte:window onhashchange={hashChanged} />

<section aria-labelledby="backlog-heading" class="vh-dense mx-auto w-full max-w-[1280px] pb-16 md:pb-0" data-testid="backlog-view">
  <h2 id="backlog-heading" class="mb-4 text-xl font-bold">Backlog</h2>

  <div class="mb-4 flex flex-wrap items-center gap-x-6 gap-y-1" data-testid="backlog-toggles">
    <label class="inline-flex min-h-11 items-center gap-2 text-sm font-medium">
      <input type="checkbox" class="size-5" checked={shown.notReady} data-testid="backlog-notready" onchange={(e) => apply({ ...shown, notReady: e.currentTarget.checked })} />
      Show not ready
    </label>
    <label class="inline-flex min-h-11 items-center gap-2 text-sm font-medium">
      <input type="checkbox" class="size-5" checked={shown.watch} data-testid="backlog-watch" onchange={(e) => apply({ ...shown, watch: e.currentTarget.checked })} />
      Show watch
    </label>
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

  {#if view.loading}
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
    <div class="flex flex-col gap-6">
      {#each groups as group (group.initiative)}
        <section aria-labelledby="backlog-group-{group.initiative}" data-testid="backlog-group" data-initiative={group.initiative}>
          <h3 id="backlog-group-{group.initiative}" class="mb-2 flex flex-wrap items-center gap-x-2 text-lg font-semibold">
            <a class="inline-flex min-h-11 min-w-11 max-w-full items-center text-accent wrap-anywhere hover:underline" href="#/i/{group.initiative}" data-testid="backlog-group-link">{group.initiative}</a>
            <span class="text-sm font-medium text-text-muted" data-testid="backlog-group-count">{group.tasks.length}</span>
          </h3>
          <ul class="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3" data-testid="backlog-tiles">
            {#each group.tasks as task (task.id)}
              {@const chip = chipOf(task)}
              <li class="min-w-0 rounded-md border border-border bg-surface-raised p-4" data-testid="backlog-tile" data-ref={task.ref}>
                <p class="font-medium wrap-anywhere" data-testid="backlog-tile-title">{task.title}</p>
                {#if chip !== undefined}
                  <span class="mt-1 inline-block rounded-md border px-2 py-0.5 text-xs font-medium {toneClasses(chipTone(chip))}" data-testid="backlog-tile-chip" data-chip={chip}>{chip}</span>
                {/if}
                <a class="inline-flex min-h-11 min-w-11 items-center font-mono text-sm text-accent hover:underline" href={taskHref(task.ref)} data-testid="backlog-tile-ref">{task.ref}</a>
              </li>
            {/each}
          </ul>
        </section>
      {/each}
    </div>
  {/if}
</section>
