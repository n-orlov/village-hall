<script lang="ts" module>
  import { BAR_ROOM_PROPERTY, BarRoom, barRoomValue } from './lib/bulkBar';

  // Every bar on the page shares one room: the toast is lifted above the tallest bar shown (phone), so it never covers one.
  const room = new BarRoom((px) => document.documentElement.style.setProperty(BAR_ROOM_PROPERTY, barRoomValue(px)));
</script>

<script lang="ts">
  // The one bulk bar the Now bands, the Tasks list and the Backlog share (PRD R3): nothing at 0 ticked keys or while its band
  // is collapsed; otherwise `N selected` (kept in the live region throughout, a batch included), the view's action buttons and `Clear selection`, sticky at the bottom (above the phone
  // tab bar), and layered under the phone's top bar and tab bar (z-30), so a bar scrolled up with its band passes under the top bar. While a batch runs (in any view sharing the runner) the buttons are off, and the progress shows beside the count in the bar of the batch running only; while the selection is stale (a read pending or
  // failed) the buttons and `Clear selection` are off, so the ticked keys cannot change until the read lands.
  import type { BatchRunner } from './lib/batch';
  import { actionsDisabled, barProgress, barShown, clearDisabled, clearSelection, countLabel } from './lib/bulkBar';
  import type { Selection } from './lib/selection';

  /** One button of the bar: its label, what it does, and whether the view has it off (beyond running and stale). */
  interface BulkAction {
    label: string;
    run: () => void;
    off?: boolean;
    testid?: string;
  }

  let {
    selection,
    runner,
    verb,
    actions,
    collapsed = false,
    label = 'Bulk actions',
    height = $bindable(0),
  }: { selection: Selection; runner: BatchRunner; verb: string; actions: BulkAction[]; collapsed?: boolean; label?: string; height?: number } = $props();

  const progress = $derived(barProgress($runner, selection, verb));
  const shown = $derived(barShown($selection.count, collapsed));
  // This bar's height counts in the room above the bars while the bar shows.
  const self = {};
  $effect(() => {
    if (!shown) return;
    room.set(self, height);
    return () => room.drop(self);
  });
  const button = 'min-h-11 rounded-md border border-border px-4 text-sm font-medium text-text disabled:opacity-60';
</script>

{#if shown}
  <div
    bind:offsetHeight={height}
    role="region"
    aria-label={label}
    data-testid="bulk-bar"
    class="sticky bottom-[calc(3.5rem+env(safe-area-inset-bottom))] z-25 mt-4 flex flex-wrap items-center gap-2 rounded-md border border-border bg-surface-raised px-3 py-2 shadow-lg md:bottom-0"
  >
    <p aria-live="polite" class="mr-2 flex flex-wrap gap-x-3 text-sm font-medium text-text" data-testid="bulk-status">
      <span data-testid="bulk-count">{countLabel($selection.count)}</span>{#if progress !== ''}<span
          class="text-text-muted"
          data-testid="bulk-progress">{progress}</span
        >{/if}
    </p>
    {#each actions as action (action.label)}
      <button
        type="button"
        class={button}
        data-testid={action.testid}
        disabled={action.off === true || actionsDisabled($runner.running, $selection.isStale)}
        onclick={action.run}>{action.label}</button
      >
    {/each}
    <button
      type="button"
      class={button}
      data-testid="bulk-clear"
      disabled={clearDisabled($runner.running, $selection.isStale)}
      onclick={() => clearSelection(selection, $runner.running)}>Clear selection</button
    >
  </div>
{/if}
