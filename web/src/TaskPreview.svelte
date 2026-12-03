<script lang="ts">
  import Dialog from './Dialog.svelte';
  import { CloseGuard } from './lib/closeGuard';
  import TaskBody from './TaskBody.svelte';
  import TaskEditForm from './TaskEditForm.svelte';
  import { InitiativesApi } from './lib/initiatives';
  import { currentBrowser } from './lib/session';
  import { dialogView, initiativeClosed, readOnlyReason } from './lib/taskEditSession';
  import { affectsTaskPage, taskHref, TaskPageStore, type TaskPageState } from './lib/taskPage';
  import { TasksApi } from './lib/tasks';
  import { live } from './lib/live';

  // A task opened over a list or the Timeline, without leaving it (the shared task dialog): the task page's body, read-only
  // (no action buttons), with the shared editor beside it (a bottom sheet on the phone, one column). It reads the task like the
  // task page does and follows the live stream the same way. A closed task, or one of a closed initiative, shows the editor
  // read-only with the reason.
  // Every way out asks the `guard` first (the host's, so Back is asked too): a form with unsaved changes is asked "Discard changes".
  // While the form holds something unsaved or shows the conflict banner, the body keeps the task as it was when the hold began: a
  // live event then shows the banner and changes nothing else. Reload or a save frees it and the body shows the task as it is; a save
  // that leaves something unsaved (a step failed) shows its own answers in the body and holds from there.
  let { csrf, ref, onclose, guard = new CloseGuard() }: { csrf: string; ref: string; onclose: () => void; guard?: CloseGuard } = $props();

  let view: TaskPageState = $state({ task: undefined, events: [], expired: [], live: [], loading: true, error: undefined, actionError: undefined, candidates: [], asks: [], notes: [], bodies: {} });
  let closedInitiative = $state(false);
  // The tags typing a new one suggests; a failed read leaves no suggestion.
  let inUse: string[] = $state([]);
  const api = new TasksApi(currentBrowser(), () => csrf);
  const initiatives = new InitiativesApi(currentBrowser(), () => csrf);
  const store = new TaskPageStore(api, (s) => (view = s));
  const slug = $derived(view.task?.initiative);
  let held: TaskPageState | undefined = $state(undefined);
  const shown = $derived(dialogView(held !== undefined, held, view).shown);
  const hold = (holding: boolean) => (held = dialogView(holding, held, view).held);
  // The person's own save (or Reload) is shown in the body: a hold that outlives it (a step failed) begins again from the task as read after it.
  const saved = () => void store.refresh(ref).then(() => (held = dialogView(held !== undefined, undefined, view).held));

  $effect(() => {
    void store.load(ref);
    return live().subscribe(affectsTaskPage(ref), () => store.refresh(ref));
  });

  $effect(() => {
    void api.tagsInUse().then(
      (tags) => (inUse = tags),
      () => undefined,
    );
  });

  // Whether the initiative is closed is read when the task is, and again when an initiative event says it changed.
  $effect(() => {
    const name = slug;
    if (name === undefined) return;
    const read = () => void initiativeClosed(initiatives, name).then((closed) => (closedInitiative = closed));
    read();
    return live().subscribe((event) => event.type === 'initiative_closed' || event.type === 'initiative_reopened', read);
  });

  const bar = 'inline-flex min-h-11 items-center rounded-md border border-border bg-surface-raised px-3 text-sm font-medium';
</script>

<Dialog label="Task {view.task?.ref ?? ref}" {onclose} {guard} initialFocus="[data-testid=preview-close]" wide wider>
  <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
    <a class="{bar} text-accent hover:underline" href={taskHref(view.task?.ref ?? ref)} data-testid="preview-open">Open full page</a>
    <button type="button" class="{bar} text-text" data-testid="preview-close" onclick={() => guard.request(onclose)}>Close</button>
  </div>
  <div class="grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,22rem)]">
    <div class="min-w-0">
      <TaskBody view={shown} headingId="preview-heading" testid="task-preview" onexpand={(noteRef) => void store.loadBody(noteRef)} />
    </div>
    {#if view.task !== undefined}
      {#key view.task.ref}
        <div class="min-w-0" data-testid="task-dialog-editor">
          <TaskEditForm task={view.task} {api} {inUse} readOnly={readOnlyReason(shown.task ?? view.task, closedInitiative)} onsaved={saved} oncancel={onclose} {guard} onhold={hold} />
        </div>
      {/key}
    {/if}
  </div>
</Dialog>
