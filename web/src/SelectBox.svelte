<script lang="ts">
  // The checkbox of a bulk list (PRD R3): a real `input type=checkbox` covering a 44 px hit area on the phone (smaller from 768 px),
  // with a drawn box beside it for the look. The header's select-all passes `ariaChecked` so its mixed state is announced. A click
  // hands the shift key to the view, which asks the shared selection store to toggle (a range with shift).
  import type { AriaChecked } from './lib/selection';

  let {
    label,
    checked,
    mixed = false,
    ariaChecked,
    disabled = false,
    testid,
    onpick,
  }: { label: string; checked: boolean; mixed?: boolean; ariaChecked?: AriaChecked; disabled?: boolean; testid?: string; onpick: (shift: boolean) => void } = $props();
</script>

<label
  class="relative inline-flex size-11 shrink-0 cursor-pointer items-center justify-center md:size-8 has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-accent"
>
  <input
    type="checkbox"
    class="peer absolute inset-0 size-full cursor-pointer text-base opacity-0 disabled:cursor-not-allowed"
    aria-label={label}
    aria-checked={ariaChecked}
    {checked}
    indeterminate={mixed}
    {disabled}
    data-testid={testid}
    onclick={(event) => onpick(event.shiftKey)}
  />
  <span
    aria-hidden="true"
    class="inline-flex size-5 items-center justify-center rounded border border-border text-xs peer-disabled:opacity-50 {checked || mixed ? 'border-accent bg-accent text-surface-raised' : ''}"
    >{mixed ? '–' : checked ? '✓' : ''}</span
  >
</label>
