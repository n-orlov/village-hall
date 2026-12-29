<script lang="ts">
  import Dialog from './Dialog.svelte';
  import { CloseGuard } from './lib/closeGuard';
  import InitiativeConfirm from './InitiativeConfirm.svelte';
  import TaskBody from './TaskBody.svelte';
  import TaskCloseForm from './TaskCloseForm.svelte';
  import TaskEditForm from './TaskEditForm.svelte';
  import { InitiativesApi } from './lib/initiatives';
  import { currentBrowser } from './lib/session';
  import { dialogView, initiativeClosed, readOnlyReason } from './lib/taskEditSession';
  import { affectsTaskPage, forceDoneBody, leaseHolders, taskHref, TaskPageStore, type TaskPageState } from './lib/taskPage';
  import { taskActions } from './lib/taskActions';
  import { TasksApi, type Resolution } from './lib/tasks';
  import { live } from './lib/live';

  // A task opened over a list or the Timeline, without leaving it (the shared task dialog): the task page's body, read-only
  // (no action buttons), with the shared editor beside it (a bottom sheet on the phone, one column). It reads the task like the
  // task page does and follows the live stream the same way. A closed task, or one of a closed initiative, shows the editor
  // read-only with the reason.
  // The dialog's actions are the task page's three status transitions, with the same calls and refusal messages: Open full page,
  // Done (over another actor's live lease it asks first, then sends `force`), Close task (asks the resolution) for an open task,
  // Reopen for a done or closed one. Leases, asks, notes, checks and dependencies stay on the full page.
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

  // The transition's own confirmation opens over the dialog (the task page's Close and force-Done dialogs); a refusal stays in it.
  let confirming: 'close' | 'force-done' | undefined = $state(undefined);
  const actions = $derived(view.task === undefined ? undefined : taskActions(view.task.status, view.task.kind));
  const taskRef = $derived(view.task?.ref ?? ref);
  const ask = (kind: 'close' | 'force-done') => {
    store.clearActionError();
    confirming = kind;
  };
  const finish = async (done: Promise<boolean>) => {
    if (await done) confirming = undefined;
  };
  const markDone = (force = false) => finish(store.done(taskRef, force));
  const pressDone = () => (leaseHolders(view.task ?? { live_leases: [] }).length > 0 ? ask('force-done') : void markDone());
  const reopen = () => {
    store.clearActionError();
    void finish(store.reopen(taskRef));
  };
  const closeIt = (resolution: Resolution) => finish(store.close(taskRef, resolution));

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
    <div class="flex flex-wrap items-center gap-2" role="group" aria-label="Task status" data-testid="task-dialog-actions">
      {#if actions?.done}<button type="button" class="{bar} border-accent text-accent" data-testid="preview-done" onclick={pressDone}>Done</button>{/if}
      {#if actions?.reopen}<button type="button" class="{bar} text-text" data-testid="preview-reopen" onclick={reopen}>Reopen</button>{/if}
      {#if actions?.close}<button type="button" class="{bar} text-text" data-testid="preview-close-task" onclick={() => ask('close')}>Close task</button>{/if}
      <button type="button" class="{bar} text-text" data-testid="preview-close" onclick={() => guard.request(onclose)}>Close</button>
    </div>
  </div>
  {#if view.actionError !== undefined && confirming === undefined}
    <p role="alert" class="mb-3 rounded-md border border-danger px-3 py-2 text-sm text-danger wrap-anywhere" data-testid="action-error">{view.actionError}</p>
  {/if}
  <div class="grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,22rem)]">
    <div class="min-w-0">
      <TaskBody view={shown} headingId="preview-heading" testid="task-preview" collapse onexpand={(noteRef) => void store.loadBody(noteRef)} />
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

{#if confirming === 'close' && view.task !== undefined}
  <Dialog label="Close task" onclose={() => (confirming = undefined)} initialFocus="select[name=resolution]">
    <TaskCloseForm ref={taskRef} error={view.actionError} onconfirm={closeIt} oncancel={() => (confirming = undefined)} />
  </Dialog>
{:else if confirming === 'force-done' && view.task !== undefined}
  <Dialog label="Mark {taskRef} done" onclose={() => (confirming = undefined)}>
    <InitiativeConfirm heading="Mark {taskRef} done" body={forceDoneBody(leaseHolders(view.task))} confirm="Mark done anyway" danger error={view.actionError} onconfirm={() => markDone(true)} oncancel={() => (confirming = undefined)} />
  </Dialog>
{/if}
