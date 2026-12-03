<script lang="ts">
  import { onMount } from 'svelte';
  import { BacklogStore, groupByInitiative, watchBacklog, type BacklogState } from './lib/backlog';
  import { live } from './lib/live';
  import { currentBrowser } from './lib/session';
  import { TasksApi } from './lib/tasks';
  import { taskHref } from './lib/taskPage';

  // The shell hands every view `csrf` and `param`; the Backlog only reads.
  let { csrf }: { csrf?: string; param?: string } = $props();

  let view: BacklogState = $state({ tasks: [], loading: true, error: undefined });
  const store = new BacklogStore(new TasksApi(currentBrowser(), () => csrf ?? ''), (s) => (view = s));
  const groups = $derived(groupByInitiative(view.tasks));
  const empty = $derived(!view.loading && view.error === undefined && groups.length === 0);

  onMount(() => {
    void store.load();
    // A change elsewhere refreshes the tiles in place: no skeleton, so scroll and an open dialog stay.
    return watchBacklog(live(), () => store.refresh());
  });
</script>

<section aria-labelledby="backlog-heading" class="vh-dense mx-auto w-full max-w-[1280px] pb-16 md:pb-0" data-testid="backlog-view">
  <h2 id="backlog-heading" class="mb-4 text-xl font-bold">Backlog</h2>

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
      Nothing is ready to start. Add a task with the quick-add box.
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
              <li class="min-w-0 rounded-md border border-border bg-surface-raised p-4" data-testid="backlog-tile" data-ref={task.ref}>
                <p class="font-medium wrap-anywhere" data-testid="backlog-tile-title">{task.title}</p>
                <a class="inline-flex min-h-11 min-w-11 items-center font-mono text-sm text-accent hover:underline" href={taskHref(task.ref)} data-testid="backlog-tile-ref">{task.ref}</a>
              </li>
            {/each}
          </ul>
        </section>
      {/each}
    </div>
  {/if}
</section>
