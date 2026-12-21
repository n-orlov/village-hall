<script lang="ts">
  // The one polite live region of the page. It is in the DOM before it has anything to say, so a
  // screen reader announces the message when it appears; the message clears itself after a while. On the phone it sits above
  // the tab bar and above the tallest bulk bar the page shows (`--bulk-bar-room`, kept by BulkBar), never over a bar's buttons.
  let { message, onclear, ms = 5000, seq = 0 }: { message: string; onclear: () => void; ms?: number; seq?: number } = $props();

  $effect(() => {
    if (message === '') return;
    void seq; // the same text said again restarts the clock
    const timer = setTimeout(onclear, ms);
    return () => clearTimeout(timer);
  });
</script>

<div
  aria-live="polite"
  data-testid="toast-region"
  class="pointer-events-none fixed inset-x-4 bottom-[calc(max(8.5rem,3.5rem+var(--bulk-bar-room,0px)+0.75rem)+env(safe-area-inset-bottom))] z-40 flex justify-center md:inset-x-auto md:bottom-6 md:right-6"
>
  {#if message !== ''}
    {#key seq}
      <p data-testid="toast" class="rounded-md border border-success bg-surface-raised px-4 py-3 text-sm text-text shadow-lg">{message}</p>
    {/key}
  {/if}
</div>
