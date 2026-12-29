<script lang="ts">
  import { tick } from 'svelte';
  import AnswerOptions from './AnswerOptions.svelte';
  import { noteLabel, orderChoices, recommendedPicks, togglePick, type AskReply } from './lib/asks';
  import { initiativeHref } from './lib/attentionActions';
  import type { Ask } from './lib/attentionActions';
  import { linksInNewTab } from './lib/newTab';
  import { renderMarkdown } from './lib/markdown';

  // The Answer dialog's body: the question, its details as safe Markdown, a card per option and a note. A refusal comes in
  // as `error`; the dialog stays open and the picks and the text stay.
  let {
    ask,
    error,
    onsubmit,
    oncancel,
  }: { ask: Ask | undefined; error: string | undefined; onsubmit: (reply: AskReply) => Promise<void>; oncancel: () => void } = $props();

  let note = $state('');
  let busy = $state(false);
  // The picks once the person has changed them; until then, the recommended options of the ask as it was loaded.
  let chosen = $state.raw<string[] | undefined>(undefined);

  const multi = $derived(ask?.multi ?? false);
  const choices = $derived(orderChoices(ask?.choices ?? []));
  const picks = $derived(chosen ?? recommendedPicks(choices, multi));

  const input = 'mt-1 block min-h-11 w-full rounded-md border border-border bg-surface px-3 py-2 text-base text-text';
  const button = 'min-h-11 rounded-md border px-4 text-sm font-medium disabled:opacity-60';

  let middle: HTMLElement;
  let placed = false;
  // Set while the first focus is put in place, which is not a move to scroll after.
  let placing = false;

  // Once the ask is there: the top of the dialog, with the focus on the first picked card, else the first card, else the
  // note, and no scroll to it. It waits for the Dialog's own focus on mount.
  $effect(() => {
    if (ask === undefined || placed) return;
    placed = true;
    void tick().then(() => {
      const first = ['input[name=pick]:checked', 'input[name=pick]', 'textarea[name=answer]']
        .map((selector) => middle.querySelector<HTMLElement>(selector))
        .find((element) => element !== null);
      placing = true;
      first?.focus({ preventScroll: true });
      placing = false;
      middle.scrollTop = 0;
    });
  });

  // A card focused from the keyboard is scrolled into view, all of it; one taller than the middle from its top.
  function reveal(event: FocusEvent) {
    const input = event.target as Element;
    if (placing || !input.matches('input[name=pick]:focus-visible')) return;
    const card = input.closest<HTMLElement>('.answer-card')!;
    card.scrollIntoView({ block: card.offsetHeight > middle.clientHeight ? 'start' : 'nearest' });
  }

  async function submit(event: Event) {
    event.preventDefault();
    busy = true;
    try {
      await onsubmit({ picks, note });
    } finally {
      busy = false;
    }
  }
</script>

<!-- In a `pinned` Dialog: the question and the footer stay put, and only what is between them scrolls. Where too little
     is visible (a phone on its side with the on-screen keyboard up), a long question is cut off so the footer stays. -->
<form onsubmit={submit} class="flex min-h-0 flex-auto flex-col" data-testid="answer-form">
  <h2 class="max-h-[max(3.8125rem,calc(var(--visible-height,100dvh)-14rem))] shrink-0 overflow-hidden border-b border-border p-4 text-lg font-bold wrap-anywhere" data-testid="answer-question">{ask === undefined ? 'Answer the ask' : `${ask.ref}: ${ask.question}`}</h2>

  <div class="min-h-0 flex-auto space-y-4 overflow-y-auto overscroll-contain p-4" data-dialog-scroll data-testid="answer-scroll" bind:this={middle} onfocusin={reveal} use:linksInNewTab>
    {#if ask !== undefined}
      {#if ask.details !== ''}
        <!-- renderMarkdown escapes the source first and writes only its own markup (lib/markdown.ts). -->
        <div class="description wrap-anywhere" data-testid="answer-details">{@html renderMarkdown(ask.details)}</div>
      {/if}
      {#if choices.length > 0}
        <AnswerOptions {choices} {multi} {picks} onpick={(label) => (chosen = togglePick(picks, label, multi))} />
      {/if}
    {/if}

    <label class="block text-sm font-medium">{noteLabel(picks)} <textarea name="answer" rows="4" class={input} aria-required={picks.length === 0} bind:value={note}></textarea></label>

    {#if ask?.initiative !== undefined}
      <a class="flex min-h-11 w-fit max-w-full items-center text-sm text-accent wrap-anywhere hover:underline" href={initiativeHref(ask.initiative)} data-testid="answer-initiative">Initiative {ask.initiative}</a>
    {/if}
  </div>

  <div class="shrink-0 space-y-2 border-t border-border px-4 py-3" data-testid="answer-footer">
    {#if error !== undefined}
      <p role="alert" class="rounded-md border border-danger px-3 py-2 text-sm text-danger wrap-anywhere" data-testid="dialog-error">{error}</p>
    {/if}
    <div class="flex justify-end gap-2">
      <button type="button" class="{button} border-border text-text" onclick={oncancel}>Cancel</button>
      <button type="submit" class="{button} border-accent text-accent" disabled={busy || ask === undefined}>Send answer</button>
    </div>
  </div>
</form>
