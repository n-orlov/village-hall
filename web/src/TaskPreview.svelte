<script lang="ts">
  import Dialog from './Dialog.svelte';
  import { CloseGuard } from './lib/closeGuard';
  import TaskBody from './TaskBody.svelte';
  import TaskEditForm from './TaskEditForm.svelte';
  import { InitiativesApi } from './lib/initiatives';
  import { currentBrowser } from './lib/session';
  import { initiativeClosed, readOnlyReason } from './lib/taskEditSession';
  import { affectsTaskPage, taskHref, TaskPageStore, type TaskPageState } from './lib/taskPage';
  import { TasksApi } from './lib/tasks';
  import { live } from './lib/live';

  // A task opened over a list or the Timeline, without leaving it (the shared task dialog): the task page's body, read-only
  // (no action buttons), with the shared editor beside it (a bottom sheet on the phone, one column). It reads the task like the
  // task page does and follows the live stream the same way. A closed task, or one of a closed initiative, shows the editor
  // read-only with the reason.
  // Every way out asks the `guard` first (the host's, so Back is asked too): a form with unsaved changes is asked "Discard changes".
  let { csrf, ref, onclose, guard = new CloseGuard() }: { csrf: string; ref: string; onclose: () => void; guard?: CloseGuard } = $props();

  let view: TaskPageState = $state({ task: undefined, events: [], expired: [], live: [], loading: true, error: undefined, actionError: undefined, candidates: [], asks: [], notes: [], bodies: {} });
  let closedInitiative = $state(false);
  // The tags typing a new one suggests; a failed read leaves no suggestion.
  let inUse: string[] = $state([]);
  const api = new TasksApi(currentBrowser(), () => csrf);
  const initiatives = new InitiativesApi(currentBrowser(), () => csrf);
  const store = new TaskPageStore(api, (s) => (view = s));
  const slug = $derived(view.task?.initiative);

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
      <TaskBody {view} headingId="preview-heading" testid="task-preview" onexpand={(noteRef) => void store.loadBody(noteRef)} />
    </div>
    {#if view.task !== undefined}
      {#key view.task.ref}
        <div class="min-w-0" data-testid="task-dialog-editor">
          <TaskEditForm task={view.task} {api} {inUse} readOnly={readOnlyReason(view.task, closedInitiative)} onsaved={() => void store.refresh(ref)} oncancel={onclose} {guard} />
        </div>
      {/key}
    {/if}
  </div>
</Dialog>
