<script lang="ts">
  // The light confirm of a bulk acknowledge on Now's Expired leases band (PRD R6): the leases that will be acknowledged, as they
  // were when it opened. The model is `lib/nowAck.ts`; Cancel closes it and changes nothing.
  import { ackHeading, type AckConfirm } from './lib/nowAck';

  let { confirm, onconfirm, oncancel }: { confirm: AckConfirm; onconfirm: () => void; oncancel: () => void } = $props();

  const button = 'min-h-11 rounded-md border px-4 text-sm font-medium disabled:opacity-60';
</script>

<div class="flex flex-col gap-4" data-testid="bulk-ack-confirm">
  <h2 class="text-lg font-bold">{ackHeading(confirm)}</h2>
  <p class="text-sm">Acknowledging a lease records that you have seen it ran out without being ended, and takes it off Expired leases.</p>
  <ul class="flex flex-col gap-1 text-sm wrap-anywhere" aria-label="Leases to acknowledge" data-testid="bulk-ack-rows">
    {#each confirm.rows as row (row.lease)}
      <li data-testid="bulk-ack-row" data-lease={row.lease}><span class="font-mono">{row.lease}</span> on <span class="font-mono">{row.task}</span> {row.title}</li>
    {/each}
  </ul>
  <div class="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
    <button type="button" data-cancel class="{button} border-border text-text" data-testid="bulk-ack-cancel" onclick={oncancel}>Cancel</button>
    <button type="button" class="{button} border-accent text-accent" data-testid="bulk-ack-confirm-button" onclick={onconfirm}>Acknowledge</button>
  </div>
</div>
