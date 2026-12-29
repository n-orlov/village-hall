<script lang="ts">
  import type { Snippet } from 'svelte';
  import { onMount } from 'svelte';
  import type { CloseGuard } from './lib/closeGuard';
  import { dialogStack } from './lib/dialogStack';
  import { initialFocusIndex, keyAction, returnFocusTarget } from './lib/focustrap';
  import { followViewport } from './lib/visualViewport';

  // The one dialog/sheet: mounted while open (the parent wraps it in {#if}). Below 768 px it is a
  // bottom sheet, from 768 px up a centred dialog. The focus rules live in lib/focustrap.ts.
  let {
    label,
    onclose,
    initialFocus,
    wide = false,
    wider = false,
    pinned = false,
    guard,
    children,
  }: {
    label: string;
    onclose: () => void;
    /** CSS selector of the element to focus first; the first focusable element when absent or unmatched. */
    initialFocus?: string;
    /** From 768 px a wider dialog (a whole task to read) than the forms' one. */
    wide?: boolean;
    /** From 768 px the widest dialog: a whole task beside its editor. */
    wider?: boolean;
    /**
     * The Answer dialog's layout: the child is a column with a fixed top, a middle marked `data-dialog-scroll` that alone
     * scrolls, and a fixed footer. Full screen below `sm` (inside the safe areas), from `sm` up a centred box about 70ch
     * wide and as tall as its content, up to the viewport less a margin. The viewport is the visual one, so that all
     * this stays above the on-screen keyboard.
     */
    pinned?: boolean;
    /** A form's close guard: Escape and the backdrop ask it first, so a dirty form is asked "Discard changes" rather than lost. */
    guard?: CloseGuard;
    children: Snippet;
  } = $props();

  // The frame covers the viewport and places the panel in it; the panel's size and scrolling are the layout's.
  const layout = $derived(
    pinned
      ? {
          frame:
            'items-stretch sm:items-center sm:pt-[max(1rem,env(safe-area-inset-top))] sm:pr-[max(1rem,env(safe-area-inset-right))] sm:pb-[max(1rem,env(safe-area-inset-bottom))] sm:pl-[max(1rem,env(safe-area-inset-left))]',
          panel:
            'flex flex-col overflow-hidden pt-[env(safe-area-inset-top)] pr-[env(safe-area-inset-right)] pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)] sm:max-h-full sm:w-[calc(70ch+2rem+2px)] sm:max-w-full sm:rounded-md sm:border sm:p-0',
        }
      : {
          frame: 'items-end md:items-center',
          panel: `max-h-[85dvh] overflow-y-auto overscroll-contain rounded-t-md border p-4 md:rounded-md ${wider ? 'md:max-w-5xl' : wide ? 'md:max-w-2xl' : 'md:max-w-lg'}`,
        },
  );

  const requestClose = () => (guard === undefined ? onclose() : void guard.request(onclose));

  const FOCUSABLE =
    'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

  let panel: HTMLElement;
  // The element focused when the dialog opened is where focus goes back to on close.
  const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;

  const focusables = () =>
    [...panel.querySelectorAll<HTMLElement>(FOCUSABLE)].filter((el) => el.getClientRects().length > 0);

  // Dialogs can stack (a confirmation over the task dialog): only the newest answers the keys.
  const token = dialogStack.push();

  function onkeydown(event: KeyboardEvent) {
    if (!dialogStack.isTop(token)) return;
    const items = focusables();
    const action = keyAction(event.key, event.shiftKey, items.indexOf(document.activeElement as HTMLElement), items.length);
    if (action.kind === 'close') {
      event.preventDefault();
      requestClose();
    } else if (action.kind === 'focus') {
      event.preventDefault();
      (action.index < 0 ? panel : items[action.index]).focus();
    }
  }

  onMount(() => {
    const items = focusables();
    const wanted = initialFocus === undefined ? undefined : items.findIndex((el) => el.matches(initialFocus));
    const index = initialFocusIndex(items.length, wanted);
    (index < 0 ? panel : items[index]).focus();

    // The page behind does not scroll: hidden overflow on both roots (Safari scrolls the html one), and a touch drag
    // outside the panel is cancelled, since iOS scrolls the page under a fixed overlay regardless. The panel's own
    // scroll does not chain to the page (overscroll-contain).
    const overflow = [document.documentElement.style.overflow, document.body.style.overflow];
    document.documentElement.style.overflow = 'hidden';
    document.body.style.overflow = 'hidden';
    return () => {
      dialogStack.remove(token);
      [document.documentElement.style.overflow, document.body.style.overflow] = overflow;
      returnFocusTarget<HTMLElement>(opener, (el) => el.isConnected, null)?.focus();
    };
  });

  // The pinned layout's frame lies over the visual viewport. When that is resized (the on-screen keyboard opening), the
  // focused note is scrolled into what is left of the middle.
  function followVisualViewport(frame: HTMLElement) {
    if (!pinned) return;
    const stop = followViewport(window.visualViewport, (box, resized) => {
      Object.assign(frame.style, box);
      frame.style.setProperty('--visible-height', box.height);
      const focused = document.activeElement;
      if (resized && focused instanceof HTMLTextAreaElement && frame.contains(focused)) focused.scrollIntoView({ block: 'nearest' });
    });
    return { destroy: stop };
  }

  function blockOutside(node: HTMLElement) {
    const ontouchmove = (event: TouchEvent) => {
      // A pinned panel scrolls in its middle only: a drag on its question or footer would scroll the page behind.
      const scrolls = panel.querySelector('[data-dialog-scroll]') ?? panel;
      if (!(event.target instanceof Node) || !scrolls.contains(event.target)) event.preventDefault();
    };
    node.addEventListener('touchmove', ontouchmove, { passive: false });
    return { destroy: () => node.removeEventListener('touchmove', ontouchmove) };
  }
</script>

<svelte:window {onkeydown} />

<div class="fixed inset-0 z-50 flex justify-center {layout.frame}" use:blockOutside use:followVisualViewport>
  <button
    type="button"
    class="dialog-backdrop fixed inset-0 cursor-default bg-text/50"
    tabindex="-1"
    aria-hidden="true"
    data-testid="dialog-backdrop"
    onclick={requestClose}
  ></button>
  <div
    bind:this={panel}
    class="dialog-panel relative w-full border-border bg-surface-raised text-text shadow-lg {layout.panel}"
    role="dialog"
    aria-modal="true"
    aria-label={label}
    tabindex="-1"
    data-testid="dialog"
  >
    {@render children()}
  </div>
</div>
