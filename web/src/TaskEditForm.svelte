<script lang="ts">
  import { onDestroy, onMount, tick, untrack } from 'svelte';
  import { tagStyle } from './lib/chipFilter';
  import type { CloseGuard } from './lib/closeGuard';
  import { addEditLink, removeEditLink } from './lib/taskEdit';
  import { addTag, buttonStates, closeAction, fieldsLocked, hasUnsaved, holdsDialog, onTaskChanged, reload, removeTag, runSave, shownError, startSession, takeTypedTag, type EditedTask, type EditReader, type EditSession, type EditWriter, CONFLICT_MESSAGE, RELOAD_NOTE } from './lib/taskEditSession';
  import { removeLabel, suggestTags } from './lib/taskTags';

  // The one task editor, in the task dialog beside the body and in the task page's Edit dialog. It holds a session of lib/taskEditSession.ts:
  // the fields, the task's own tags as chips, the If-Match of the last answer. A save sends one PATCH of the changed fields and then one
  // PUT or DELETE per tag change; each answer re-bases the form, and a failure stays in the form with the steps that succeeded. The cadence
  // and the next check are for a watch task only; the links are replaced as a whole; the initiative and the kind are shown, never edited.
  // Three buttons: Apply saves and stays open on the re-based form, Save and close closes only when every step succeeded, Cancel closes.
  // Apply and Save and close are disabled while the form is clean or a save is in flight. Every way out of the dialog (Cancel, the close
  // button, Escape, the backdrop, Back) goes through the `guard`: a dirty form is asked "Discard changes" (Keep editing, Discard) here.
  // A `readOnly` reason (a closed task, or one of a closed initiative) disables every field and says why. While a save is in flight
  // the fields are locked too, so nothing is typed into a form the save's answers then replace; focus comes back when it ends.
  // The task prop follows the live stream: a later state of the task than the form's takes a clean form silently, and on a dirty form shows
  // the conflict banner (the same one a 409 from If-Match shows) and changes nothing else. The banner's Reload reads the task again and replaces
  // the form, so the edits are lost; the banner says so. A save in flight is not interrupted: the task is compared when it ends.
  // A tag typed and not yet added counts as unsaved. `onhold` tells the dialog whether the form holds it still (something unsaved, or
  // the banner shown): while it does, the dialog keeps its body as it was, so a live event changes nothing but the banner.
  let {
    task,
    api,
    inUse,
    readOnly,
    onsaved,
    oncancel,
    guard,
    onhold,
  }: {
    task: EditedTask & { ref: string; initiative: string };
    api: EditWriter & EditReader;
    /** The tags in use anywhere, for the suggestions typing a tag offers. */
    inUse: readonly string[];
    /** Why the task cannot be edited; empty when it can. */
    readOnly: string;
    /** Runs after a save of which at least one step succeeded (the task changed), whether or not the rest did. */
    onsaved: () => void;
    /** Closes the dialog, after the form let it (clean, or Discard). */
    oncancel: () => void;
    /** The dialog's close guard, which this form attaches to; the dialog and its host ask it before closing. */
    guard?: CloseGuard;
    /** Told whether the form holds the dialog (lib holdsDialog) each time that changes, and false when the form goes. */
    onhold?: (holding: boolean) => void;
  } = $props();

  // The form is mounted per task, so the session takes its starting values once.
  // svelte-ignore state_referenced_locally
  let session: EditSession = $state(startSession(task));
  let busy = $state(false);
  let tagText = $state('');
  let tagError = $state('');
  let confirming = $state(false);
  let keepEditing: HTMLButtonElement | undefined = $state(undefined);
  // The task as the stream reads it again: compared with the form's last answer once no save is in flight (the save's own answers re-base the form).
  $effect(() => {
    const seen = task;
    void seen.updated_at;
    if (busy) return;
    untrack(() => (session = onTaskChanged(session, seen, tagText)));
  });
  const holding = $derived(holdsDialog(session, tagText));
  $effect(() => {
    const now = holding;
    untrack(() => onhold?.(now));
  });
  onDestroy(() => onhold?.(false));
  const states = $derived(buttonStates(session, busy, readOnly, tagText));
  const watch = $derived(session.kind === 'watch');
  const suggestions = $derived(readOnly === '' ? suggestTags(inUse, session.tags, tagText) : []);

  const input = 'mt-1 block min-h-11 w-full rounded-md border border-border bg-surface px-3 py-2 text-base text-text';
  const button = 'min-h-11 rounded-md border px-4 text-sm font-medium disabled:opacity-60';
  const small = 'min-h-11 rounded-md border border-border bg-surface-raised px-3 text-sm font-medium text-text disabled:opacity-60';

  async function reloadForm() {
    if (busy) return;
    busy = true;
    try {
      session = await reload(api, task.ref, session);
      if (!session.conflict) {
        tagText = '';
        tagError = '';
        confirming = false;
        onsaved();
      }
    } finally {
      busy = false;
    }
  }

  async function save(close: boolean) {
    if (busy || readOnly !== '') return;
    // A tag typed and not yet added is part of the form: add it first, and stop on a refusal. Blank text adds nothing, and a
    // refusal of text since cleared no longer stands.
    const typed = takeTypedTag(session, tagText);
    if (!typed.ok) {
      tagError = typed.error;
      return;
    }
    session = typed.session;
    tagText = '';
    tagError = '';
    confirming = false;
    const focused = document.activeElement;
    busy = true;
    try {
      const result = await runSave(api, task.ref, session);
      session = result.session;
      if (result.done.length > 0) onsaved();
      if (result.ok && close) oncancel();
    } finally {
      busy = false;
    }
    await refocus(focused);
  }

  // The field that had focus when the save began lost it to the lock: give it back, unless the person has moved on or it is gone.
  async function refocus(focused: Element | null) {
    await tick();
    const lost = document.activeElement === null || document.activeElement === document.body;
    if (lost && focused instanceof HTMLElement && focused.isConnected) focused.focus();
  }

  // Enter in a field applies (the form's default button is Apply, which a clean form disables).
  function submit(event: Event) {
    event.preventDefault();
    void save(false);
  }

  function cancel() {
    if (closeAction(session, readOnly, tagText) === 'confirm') void ask();
    else oncancel();
  }

  async function ask() {
    confirming = true;
    await tick();
    keepEditing?.focus();
  }

  onMount(() => guard?.attach({ dirty: () => readOnly === '' && hasUnsaved(session, tagText), ask: () => void ask() }));

  function typeTag(text: string) {
    const typed = addTag(session, text);
    if (typed.ok) {
      session = typed.session;
      tagText = '';
      tagError = '';
    } else {
      tagError = typed.error;
    }
  }

  function dropTag(tag: string) {
    session = removeTag(session, tag);
    tagError = '';
  }

  function onTagKey(event: KeyboardEvent) {
    if (event.key !== 'Enter') return;
    event.preventDefault();
    typeTag(tagText);
  }
</script>

<form onsubmit={submit} class="flex flex-col gap-4" data-testid="edit-task-form">
  <h2 class="text-lg font-bold">Edit task</h2>

  {#if readOnly !== ''}
    <p role="status" class="rounded-md border border-warning px-3 py-2 text-sm text-warning" data-testid="edit-readonly">{readOnly}</p>
  {/if}
  {#if session.conflict}
    <div role="alert" class="flex flex-col gap-2 rounded-md border border-warning px-3 py-2 text-sm" data-testid="edit-conflict">
      <p class="font-medium" data-testid="edit-conflict-message">{CONFLICT_MESSAGE}</p>
      <p class="text-text-muted">{RELOAD_NOTE}</p>
      <button type="button" class="{button} self-start border-warning text-text" data-testid="edit-reload" disabled={busy} onclick={() => void reloadForm()}>Reload</button>
    </div>
  {/if}
  {#if shownError(session) !== ''}
    <p role="alert" class="rounded-md border border-danger px-3 py-2 text-sm text-danger" data-testid="dialog-error">{shownError(session)}</p>
  {/if}

  <dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
    <dt class="text-text-muted">Initiative</dt>
    <dd class="font-medium wrap-anywhere" data-testid="edit-initiative">{task.initiative}</dd>
    <dt class="text-text-muted">Kind</dt>
    <dd class="font-medium" data-testid="edit-kind">{task.kind}</dd>
  </dl>

  <fieldset disabled={fieldsLocked(busy, readOnly)} class="flex min-w-0 flex-col gap-4">
    <label class="block text-sm font-medium">Title <input name="title" class={input} bind:value={session.form.title} /></label>
    <label class="block text-sm font-medium">Description <textarea name="description" rows="5" class={input} bind:value={session.form.description}></textarea></label>
    {#if watch}
      <label class="block text-sm font-medium"
        >Cadence <input name="cadence" class={input} bind:value={session.form.cadence} placeholder="15m, 2h or 1d" autocomplete="off" spellcheck="false" />
      </label>
      <label class="block text-sm font-medium">Next check (UTC) <input name="next_check_at" type="datetime-local" class={input} bind:value={session.form.nextCheck} /></label>
    {/if}
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
      <label class="block text-sm font-medium">Planned start <input name="planned_start" type="date" class={input} bind:value={session.form.plannedStart} /></label>
      <label class="block text-sm font-medium">Planned end <input name="planned_end" type="date" class={input} bind:value={session.form.plannedEnd} /></label>
    </div>

    <div class="flex flex-col gap-2" role="group" aria-labelledby="edit-tags-label" data-testid="edit-tags">
      <span id="edit-tags-label" class="text-sm font-medium">Tags</span>
      <div class="flex min-w-0 flex-wrap items-center gap-1">
        {#each session.tags as tag (tag)}
          <span class="vh-tag" style={tagStyle(tag)} data-tag={tag} data-testid="edit-tag">
            {tag}
            <button
              type="button"
              class="inline-flex min-h-11 min-w-11 items-center justify-center rounded-full"
              aria-label={removeLabel(tag, task.ref)}
              data-testid="edit-tag-remove"
              onclick={() => dropTag(tag)}><span aria-hidden="true">×</span></button
            >
          </span>
        {:else}
          <span class="text-sm text-text-muted" data-testid="edit-tags-none">No tags of its own</span>
        {/each}
      </div>
      <div class="flex flex-wrap items-center gap-1">
        <input
          type="text"
          class="min-h-11 w-40 max-w-full rounded-md border border-border bg-surface px-3 text-base text-text"
          aria-label="New tag for {task.ref}"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          data-testid="edit-tag-input"
          bind:value={tagText}
          oninput={() => (tagError = '')}
          onkeydown={onTagKey}
        />
        <button type="button" class={small} data-testid="edit-tag-add" onclick={() => typeTag(tagText)}>Add tag</button>
      </div>
      {#if suggestions.length > 0}
        <ul class="flex flex-wrap gap-1" aria-label="Suggested tags" data-testid="edit-tag-suggestions">
          {#each suggestions as tag (tag)}
            <li>
              <button type="button" class="vh-tag min-h-11 cursor-pointer" style={tagStyle(tag)} data-testid="edit-tag-suggestion" data-tag={tag} onclick={() => typeTag(tag)}>{tag}</button>
            </li>
          {/each}
        </ul>
      {/if}
      {#if tagError !== ''}
        <p role="alert" class="text-sm text-danger" data-testid="edit-tag-error">{tagError}</p>
      {/if}
    </div>

    <fieldset class="flex flex-col gap-2">
      <legend class="text-sm font-medium">Links</legend>
      {#each session.form.links as link, n (n)}
        <div class="flex flex-col gap-2 sm:flex-row sm:items-end" data-testid="edit-link">
          <input name="link_label_{n}" class={input} bind:value={link.label} aria-label="Label of link {n + 1}" autocomplete="off" />
          <input name="link_url_{n}" type="url" class={input} bind:value={link.url} aria-label="URL of link {n + 1}" autocomplete="off" spellcheck="false" />
          <button type="button" class="{button} shrink-0 border-border text-text" aria-label="Remove link {n + 1}" onclick={() => (session.form = removeEditLink(session.form, n))}>Remove</button>
        </div>
      {/each}
      <input name="link_label" class={input} bind:value={session.form.linkLabel} placeholder="Label" aria-label="New link label" autocomplete="off" />
      <input name="link_url" type="url" class={input} bind:value={session.form.linkUrl} placeholder="https://" aria-label="New link URL" autocomplete="off" spellcheck="false" />
      <button type="button" class="{button} self-start border-border text-text" onclick={() => (session.form = addEditLink(session.form))}>Add link</button>
    </fieldset>
  </fieldset>

  {#if confirming}
    <div role="group" aria-label="Discard changes" class="flex flex-col gap-2 rounded-md border border-warning px-3 py-2" data-testid="discard-confirm">
      <p class="text-sm font-medium" data-testid="discard-message">Discard changes? What you changed in this task is not saved.</p>
      <div class="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
        <button type="button" class="{button} border-danger text-danger" data-testid="discard" onclick={oncancel}>Discard</button>
        <button type="button" bind:this={keepEditing} class="{button} border-accent text-accent" data-testid="keep-editing" onclick={() => (confirming = false)}>Keep editing</button>
      </div>
    </div>
  {:else}
    <div class="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
      <button type="button" class="{button} border-border text-text" data-testid="edit-cancel" onclick={cancel}>Cancel</button>
      {#if readOnly === ''}
        <button type="submit" class="{button} border-accent text-accent" data-testid="edit-apply" disabled={!states.apply}>Apply</button>
        <button type="button" class="{button} border-accent text-accent" data-testid="edit-save-close" disabled={!states.saveAndClose} onclick={() => void save(true)}>Save and close</button>
      {/if}
    </div>
  {/if}
</form>
