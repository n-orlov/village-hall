<script lang="ts">
  // The confirm of a bulk action on the Tasks list (PRD R7): the rows the action changes and the rows it skips with the reason, as
  // they were when it opened; for Close the one resolution and a line under each row whose live lease it ends; for Add tag and Remove
  // tag the tag field, checked by the rule of `lib/taskTags.ts` before anything is sent. The model is `lib/tasksBulkRun.ts`;
  // Cancel closes it and changes nothing.
  import { CLOSE_RESOLUTIONS } from './lib/nowBulk';
  import type { Resolution } from './lib/tasks';
  import {
    confirmBody,
    confirmButton,
    confirmHeading,
    confirmLeaseLines,
    confirmPlan,
    isTagAction,
    tagMessage,
    tagOffers,
    type TasksConfirm,
  } from './lib/tasksBulkRun';

  let {
    confirm,
    inUse,
    onresolution,
    ontag,
    onconfirm,
    oncancel,
  }: {
    confirm: TasksConfirm;
    inUse: readonly string[];
    onresolution: (resolution: Resolution) => void;
    ontag: (text: string) => void;
    onconfirm: () => void;
    oncancel: () => void;
  } = $props();

  // Whether Confirm was pressed with a tag the rule refuses: the refusal then shows even over an empty field.
  let tried = $state(false);
  const plan = $derived(confirmPlan(confirm));
  const change = $derived(plan.kind === 'ready' ? plan.plan.change : []);
  const skipped = $derived(plan.kind === 'ready' ? plan.plan.skipped : []);
  const lines = $derived(new Map(confirmLeaseLines(confirm).map((entry) => [entry.ref, entry.lines])));
  const message = $derived(tagMessage(confirm, tried));

  function submit(event: SubmitEvent) {
    event.preventDefault();
    tried = true;
    if (plan.kind === 'ready') onconfirm();
  }

  const input = 'mt-1 block min-h-11 w-full rounded-md border border-border bg-surface px-3 py-2 text-base text-text';
  const button = 'min-h-11 rounded-md border px-4 text-sm font-medium disabled:opacity-60';
</script>

<form class="flex flex-col gap-4" data-testid="tasks-bulk-confirm" data-action={confirm.action} onsubmit={submit}>
  <h2 class="text-lg font-bold">{confirmHeading(confirm)}</h2>
  <p class="text-sm">{confirmBody(confirm.action)}</p>
  {#if confirm.action === 'close'}
    <div class="text-sm font-medium">
      <label for="bulk-close-resolution">Resolution</label>
      <select id="bulk-close-resolution" name="resolution" class={input} value={confirm.resolution} onchange={(event) => onresolution(event.currentTarget.value as Resolution)}>
        {#each CLOSE_RESOLUTIONS as option (option.value)}<option value={option.value}>{option.label}</option>{/each}
      </select>
    </div>
  {:else if isTagAction(confirm.action)}
    <div class="text-sm font-medium">
      <label for="bulk-tag">Tag</label>
      <input
        id="bulk-tag"
        name="tag"
        type="text"
        list="bulk-tag-options"
        autocomplete="off"
        autocapitalize="none"
        spellcheck="false"
        class={input}
        value={confirm.tagText}
        aria-invalid={message === '' ? undefined : 'true'}
        aria-describedby={message === '' ? undefined : 'bulk-tag-error'}
        oninput={(event) => ontag(event.currentTarget.value)}
      />
      <datalist id="bulk-tag-options">
        {#each tagOffers(confirm, inUse) as tag (tag)}<option value={tag}></option>{/each}
      </datalist>
      {#if message !== ''}
        <p id="bulk-tag-error" role="alert" class="mt-1 text-sm font-normal text-danger" data-testid="bulk-tag-error">{message}</p>
      {/if}
    </div>
  {/if}
  {#if plan.kind === 'ready'}
    <ul class="flex flex-col gap-2 text-sm wrap-anywhere" aria-label="Tasks it changes" data-testid="bulk-confirm-rows">
      {#each change as row (row.ref)}
        <li data-testid="bulk-confirm-row" data-ref={row.ref}>
          <span class="font-mono">{row.ref}</span> {row.title}
          {#each lines.get(row.ref) ?? [] as line (line)}
            <p class="ml-4 text-text-muted" data-testid="bulk-lease-line">{line}</p>
          {/each}
        </li>
      {/each}
    </ul>
    {#if skipped.length > 0}
      <div class="text-sm">
        <h3 class="font-medium">Skipped ({skipped.length})</h3>
        <ul class="mt-1 flex flex-col gap-1 text-text-muted wrap-anywhere" aria-label="Tasks it skips" data-testid="bulk-confirm-skipped">
          {#each skipped as row (row.ref)}
            <li data-testid="bulk-confirm-skip" data-ref={row.ref}><span class="font-mono">{row.ref}</span> {row.title}: {row.reason}</li>
          {/each}
        </ul>
      </div>
    {/if}
  {/if}
  <div class="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
    <button type="button" data-cancel class="{button} border-border text-text" data-testid="bulk-confirm-cancel" onclick={oncancel}>Cancel</button>
    <button type="submit" class="{button} {confirm.action === 'close' ? 'border-danger text-danger' : 'border-accent text-accent'}" data-testid="bulk-confirm-button">{confirmButton(confirm)}</button>
  </div>
</form>
