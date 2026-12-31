<script lang="ts">
  import type { Component } from 'svelte';
  import Actors from './Actors.svelte';
  import Archive from './Archive.svelte';
    import ApiKeys from './ApiKeys.svelte';
  import NoticeBanner from './NoticeBanner.svelte';
  import Notes from './Notes.svelte';
  import InitiativePage from './InitiativePage.svelte';
  import Initiatives from './Initiatives.svelte';
  import SessionCard from './SessionCard.svelte';
  import Shell from './Shell.svelte';
  import TaskPage from './TaskPage.svelte';
  import { needsMeTotal } from './lib/attention';
  import { live } from './lib/live';
  import { watchLiveTasks } from './lib/liveTasks';
  import { readNotices, watchNotices, type Notice } from './lib/notices';
  import { TasksApi } from './lib/tasks';
  import { loginUrl, currentBrowser, SessionController, type SessionState } from './lib/session';
  import { replaceHash } from './lib/historyEntry';
  import { pageVisit } from './lib/visit';
  import { ROUTES, navEntries, redirectHash, resolveRoute, routeParam, type RouteId } from './lib/routes';

  // The component of each view; the table in lib/routes.ts decides which one is on screen.
  type ViewComponent = Component<{ csrf: string; param: string }>;
  type LazyId = 'timeline' | 'now' | 'backlog' | 'tasks';
  const VIEWS: Record<Exclude<RouteId, LazyId>, ViewComponent> = {
    initiatives: Initiatives,
    initiative: InitiativePage,
    task: TaskPage,
    actors: Actors,
    archive: Archive,
    notes: Notes,
    keys: ApiKeys,
  };

  // Four views are loaded on demand, the first time their route is shown: the Timeline (vis-timeline, vis-data and moment,
  // and the vis stylesheet) and Now, Tasks and the Backlog (the bulk-action code: BulkBar, the batch runner and the confirm
  // dialogs). They stay out of the entry chunk (web/src/bundle.test.ts). A view whose code cannot be loaded (after a deploy
  // the running page names files that are gone) shows an alert with Reload: only a new page has the new names, so the
  // import is not tried again here, and the page never reloads by itself.
  const LOADERS: Record<LazyId, () => Promise<{ default: unknown }>> = {
    timeline: () => import('./Timeline.svelte'),
    now: () => import('./Now.svelte'),
    backlog: () => import('./Backlog.svelte'),
    tasks: () => import('./Tasks.svelte'),
  };
  let lazyViews: Partial<Record<LazyId, ViewComponent>> = $state({});
  let lazyFailed: Partial<Record<LazyId, true>> = $state({});
  const requested = new Set<LazyId>();
  function loadLazy(id: LazyId) {
    if (requested.has(id)) return;
    requested.add(id);
    void LOADERS[id]().then(
      (m) => (lazyViews[id] = m.default as ViewComponent),
      () => (lazyFailed[id] = true),
    );
  }

  // The root and `#/attention` land on `#/now`, in place (no history entry), keeping the query of the fragment.
  function land() {
    const to = redirectHash(window.location.hash);
    if (to !== undefined) replaceHash(to);
  }
  land();

  const browser = currentBrowser();
  let auth: SessionState = $state({ kind: 'loading' });
  let route = $state(resolveRoute(window.location.hash, ROUTES));
  let param = $state(routeParam(window.location.hash, ROUTES));
  let signOutFailed = $state(false);

  // The Needs me badge in the navigation: the total of the stream's latest `attention` message, less its conflicts.
  let attentionTotal = $state(0);
  // The green badge: how many open tasks hold a live lease, read when the shell is up and on every task_* or lease_* live event.
  let liveTasks = $state(0);
  // The live notices of every actor, shown in a banner above the view (the view is drawn once the first read has ended): read when the shell is up and on every lease_* live event.
  let notices: Notice[] = $state([]);
  // False until the first read of the notices has ended: the view is drawn under a banner that is already there, so it never moves.
  let noticesSettled = $state(false);

  const session = new SessionController(browser, (s) => (auth = s), window.location.hash);

  $effect(() => {
    void session.start();
  });

  $effect(() => live().onAttention((counts) => (attentionTotal = needsMeTotal(counts))));

  $effect(() => {
    if (auth.kind !== 'signed-in') return;
    const csrf = auth.session.csrf_token;
    const api = new TasksApi(browser, () => csrf);
    return watchLiveTasks(live(), api, (count) => (liveTasks = count));
  });

  $effect(() => {
    if (auth.kind !== 'signed-in') return;
    return watchNotices(live(), () => readNotices(browser), (list) => (notices = list), () => (noticesSettled = true));
  });

  async function signOut() {
    signOutFailed = (await session.signOut()) === 'failed';
  }

  function hashChanged() {
    land();
    route = resolveRoute(window.location.hash, ROUTES);
    param = routeParam(window.location.hash, ROUTES);
    void session.hashChanged(window.location.hash);
  }

  $effect(() => {
    if (route.id in LOADERS) loadLazy(route.id as LazyId);
  });

  const View = $derived(route.id in LOADERS ? lazyViews[route.id as LazyId] : VIEWS[route.id as Exclude<RouteId, LazyId>]);
  const loadFailed = $derived(lazyFailed[route.id as LazyId] === true);
</script>

<svelte:window onhashchange={hashChanged} onstorage={() => pageVisit.storageChanged()} />
<svelte:document onvisibilitychange={() => pageVisit.shown()} />

{#if auth.kind === 'loading' || auth.kind === 'redirecting'}
  <SessionCard title={auth.kind === 'loading' ? 'Signing in' : 'Redirecting to sign in'}>
    <div
      class="mx-auto mb-3 size-8 animate-spin rounded-full border-4 border-border border-t-accent"
      role="status"
      aria-label={auth.kind === 'loading' ? 'Signing in' : 'Redirecting to sign in'}
      data-testid="spinner"
    ></div>
    <p class="text-text-muted">{auth.kind === 'loading' ? 'Signing in…' : 'Redirecting to sign in…'}</p>
  </SessionCard>
{:else if auth.kind === 'error'}
  <SessionCard title="Session error">
    <p role="alert" class="mb-4" data-testid="session-error">{auth.message}</p>
    <button
      type="button"
      class="min-h-11 rounded-md border border-accent px-4 font-semibold text-accent hover:bg-surface"
      onclick={() => void session.retry()}>Retry</button
    >
  </SessionCard>
{:else if auth.kind === 'signed-out'}
  <SessionCard title="Signed out">
    <p class="mb-4" data-testid="signed-out">You are signed out.</p>
    <a class="inline-flex min-h-11 items-center rounded-md border border-accent px-4 font-semibold text-accent hover:bg-surface" href={loginUrl(browser.pathname)}
      >Sign in</a
    >
  </SessionCard>
{:else}
  <Shell title={route.title} entries={navEntries(route, ROUTES, attentionTotal, liveTasks)} email={auth.session.email} actor={auth.session.actor} onsignout={signOut}>
    {#if signOutFailed}
      <p role="alert">Sign out failed. Try again.</p>
    {/if}
    <NoticeBanner {notices} />
    {#if noticesSettled}
      {#key param}
        {#if View}
          <View csrf={auth.session.csrf_token} {param} />
        {:else if loadFailed}
          <div class="flex flex-col items-start gap-3">
            <p role="alert" class="rounded-md border border-danger px-3 py-2 text-sm text-danger" data-testid="view-load-error">
              This view could not be loaded. The app may have been updated. Reload the page to try again.
            </p>
            <button
              type="button"
              class="min-h-11 rounded-md border border-accent px-4 font-semibold text-accent hover:bg-surface"
              data-testid="view-reload"
              onclick={() => window.location.reload()}>Reload</button
            >
          </div>
        {/if}
      {/key}
    {/if}
  </Shell>
{/if}
