<script lang="ts">
  // The confirm of a bulk close on Now's Done, not closed band (PRD R4): the one resolution of the batch and the refs and titles
  // that will close, as they were when it opened. The model is `lib/nowBulk.ts`; Cancel closes it and changes nothing.
  import { CLOSE_RESOLUTIONS, confirmLabel, type CloseConfirm } from './lib/nowBulk';
  import type { Resolution } from './lib/tasks';

  let {
    confirm,
    onchoose,
    onconfirm,
    oncancel,
  }: { confirm: CloseConfirm; onchoose: (resolution: Resolution) => void; onconfirm: () => void; oncancel: () => void } = $props();

  const input = 'mt-1 block min-h-11 w-full rounded-md border border-border bg-surface px-3 py-2 text-base text-text';
  const button = 'min-h-11 rounded-md border px-4 text-sm font-medium disabled:opacity-60';
</script>

<div class="flex flex-col gap-4" data-testid="bulk-close-confirm">
  <h2 class="text-lg font-bold">Close {confirm.rows.length} {confirm.rows.length === 1 ? 'task' : 'tasks'}</h2>
  <p class="text-sm">Each task below is closed with the resolution you pick. A closed task can be reopened later.</p>
  <div class="text-sm font-medium">
    <label for="bulk-close-resolution">Resolution</label>
    <select
      id="bulk-close-resolution"
      name="resolution"
      class={input}
      value={confirm.resolution}
      onchange={(event) => onchoose(event.currentTarget.value as Resolution)}
    >
      {#each CLOSE_RESOLUTIONS as option (option.value)}<option value={option.value}>{option.label}</option>{/each}
    </select>
  </div>
  <ul class="flex flex-col gap-1 text-sm wrap-anywhere" aria-label="Tasks to close" data-testid="bulk-close-rows">
    {#each confirm.rows as row (row.ref)}
      <li data-testid="bulk-close-row" data-ref={row.ref}><span class="font-mono">{row.ref}</span> {row.title}</li>
    {/each}
  </ul>
  <div class="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
    <button type="button" class="{button} border-border text-text" data-testid="bulk-close-cancel" onclick={oncancel}>Cancel</button>
    <button type="button" class="{button} border-danger text-danger" data-testid="bulk-close-confirm-button" onclick={onconfirm}>{confirmLabel(confirm)}</button>
  </div>
</div>
