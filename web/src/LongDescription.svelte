<script lang="ts">
  import { tick } from 'svelte';
  import { focusIsHidden, watchTall } from './lib/collapse';
  import { renderMarkdown } from './lib/markdown';

  // A rendered Markdown description that collapses when it runs past 12 lines (SPEC 11, Long descriptions): in the task
  // dialog and in asks lists. It stays as the person left it while its source is redrawn, so the parent keys it by the
  // task or ask it describes.
  let { source, testid }: { source: string; testid: string } = $props();

  let tall = $state(false);
  let expanded = $state(false);
  const collapsed = $derived(tall && !expanded);
  const id = $props.id();
  let box: HTMLElement;
  let button: HTMLButtonElement | undefined = $state();

  async function toggle() {
    expanded = !expanded;
    await tick();
    // Showing less takes the height from above the button: keep it, and so the description's end, on screen.
    // Showing more scrolls nothing, so the reader stays where the text was cut.
    if (!expanded) button?.scrollIntoView({ block: 'nearest' });
  }

  async function onfocusin(event: FocusEvent) {
    const target = event.target as Element;
    if (!collapsed || !focusIsHidden(target, box)) return;
    expanded = true;
    await tick();
    target.scrollIntoView({ block: 'nearest' });
  }
</script>

<div>
  <div bind:this={box} {id} class="description-clamp" class:is-collapsed={collapsed} {onfocusin}>
    <!-- renderMarkdown escapes the source first and writes only its own markup (lib/markdown.ts). -->
    <div class="description wrap-anywhere" data-testid={testid} use:watchTall={(measured) => (tall = measured)}>{@html renderMarkdown(source)}</div>
  </div>
  {#if tall}
    <button
      bind:this={button}
      type="button"
      class="mt-1 min-h-11 rounded-md border border-border bg-surface-raised px-3 text-sm font-medium text-text"
      aria-expanded={expanded}
      aria-controls={id}
      onclick={toggle}>{expanded ? 'Show less' : 'Show more'}</button
    >
  {/if}
</div>
