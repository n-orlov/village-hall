<script lang="ts">
  import { onMount, tick } from 'svelte';
  import type { CloseGuard } from './lib/closeGuard';
  import { initiativeButtons, initiativeCloseAction, initiativeDirty, initiativeLocked, savedForm } from './lib/initiativeEdit';
  import type { InitiativeEdit } from './lib/initiatives';

  // The edit form inside the dialog/sheet. It starts from the initiative as it is now; a refusal comes in as `error` and the input
  // stays so it can be corrected. Three buttons: Apply saves and stays open on the saved values, Save and close closes once the save
  // went through, Cancel closes. Apply and Save and close are disabled while the form is clean or a save is in flight. Every way out
  // of the dialog goes through the `guard` (lib/closeGuard.ts): a dirty form is asked "Discard changes". An initiative has no
  // If-Match, so a save sends every field and the last save wins. The rules live in lib/initiativeEdit.ts.
  let {
    initial,
    error,
    onsave,
    oncancel,
    guard,
  }: {
    initial: InitiativeEdit;
    error: string | undefined;
    /** Saves the form; true when the server took it. */
    onsave: (form: InitiativeEdit) => Promise<boolean>;
    /** Closes the dialog, after the form let it (clean, or Discard). */
    oncancel: () => void;
    /** The dialog's close guard, which this form attaches to. */
    guard?: CloseGuard;
  } = $props();

  // The dialog is mounted per open, so the form takes its starting values once.
  // svelte-ignore state_referenced_locally
  let base: InitiativeEdit = $state({ ...initial });
  // svelte-ignore state_referenced_locally
  let form: InitiativeEdit = $state({ ...initial });
  let busy = $state(false);
  let confirming = $state(false);
  let keepEditing: HTMLButtonElement | undefined = $state(undefined);
  const states = $derived(initiativeButtons(base, form, busy));

  const input = 'mt-1 block min-h-11 w-full rounded-md border border-border bg-surface px-3 py-2 text-base text-text';
  const button = 'min-h-11 rounded-md border px-4 text-sm font-medium disabled:opacity-60';

  async function save(close: boolean) {
    if (busy) return;
    confirming = false;
    const sent = { ...form };
    const focused = document.activeElement;
    busy = true;
    let ok = false;
    try {
      ok = await onsave(sent);
    } finally {
      busy = false;
    }
    if (ok) {
      base = savedForm(sent);
      form = { ...base };
      if (close) {
        oncancel();
        return;
      }
    }
    await tick();
    const lost = document.activeElement === null || document.activeElement === document.body;
    if (lost && focused instanceof HTMLElement && focused.isConnected) focused.focus();
  }

  // Enter in a field applies (the form's default button is Apply, which a clean form disables).
  function submit(event: Event) {
    event.preventDefault();
    void save(false);
  }

  async function ask() {
    confirming = true;
    await tick();
    keepEditing?.focus();
  }

  function cancel() {
    if (initiativeCloseAction(base, form) === 'confirm') void ask();
    else oncancel();
  }

  onMount(() => guard?.attach({ dirty: () => initiativeDirty(base, form), ask: () => void ask() }));
</script>

<form onsubmit={submit} class="flex flex-col gap-4">
  <h2 class="text-lg font-bold">Edit initiative</h2>

  {#if error !== undefined}
    <p role="alert" class="rounded-md border border-danger px-3 py-2 text-sm text-danger" data-testid="dialog-error">{error}</p>
  {/if}

  <fieldset disabled={initiativeLocked(busy)} class="flex min-w-0 flex-col gap-4">
    <label class="block text-sm font-medium">Title <input name="title" class={input} bind:value={form.title} /></label>
    <label class="block text-sm font-medium">Description <textarea name="description" rows="5" class={input} bind:value={form.description}></textarea></label>
    <label class="block text-sm font-medium">Tags <input name="tags" class={input} bind:value={form.tags} placeholder="comma separated" /></label>
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
      <label class="block text-sm font-medium">Target start <input name="target_start" type="date" class={input} bind:value={form.targetStart} /></label>
      <label class="block text-sm font-medium">Target end <input name="target_end" type="date" class={input} bind:value={form.targetEnd} /></label>
    </div>
  </fieldset>

  {#if confirming}
    <div role="group" aria-label="Discard changes" class="flex flex-col gap-2 rounded-md border border-warning px-3 py-2" data-testid="discard-confirm">
      <p class="text-sm font-medium" data-testid="discard-message">Discard changes? What you changed in this initiative is not saved.</p>
      <div class="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
        <button type="button" class="{button} border-danger text-danger" data-testid="discard" onclick={oncancel}>Discard</button>
        <button type="button" bind:this={keepEditing} class="{button} border-accent text-accent" data-testid="keep-editing" onclick={() => (confirming = false)}>Keep editing</button>
      </div>
    </div>
  {:else}
    <div class="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
      <button type="button" class="{button} border-border text-text" data-testid="edit-cancel" onclick={cancel}>Cancel</button>
      <button type="submit" class="{button} border-accent text-accent" data-testid="edit-apply" disabled={!states.apply}>Apply</button>
      <button type="button" class="{button} border-accent text-accent" data-testid="edit-save-close" disabled={!states.saveAndClose} onclick={() => void save(true)}>Save and close</button>
    </div>
  {/if}
</form>
