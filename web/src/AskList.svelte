<script lang="ts">
  import { blockingLabel, canAct, modeLabel, stateLabel, stateLine, type Ask } from './lib/asks';
  import { absoluteTime, relativeTime } from './lib/format';
  import LongDescription from './LongDescription.svelte';
  import { renderMarkdown } from './lib/markdown';
  import { taskHref } from './lib/taskPage';

  // A list of asks as the task page and the initiative page draw them (PRD R10): ref, state, blocking, question, who
  // asked and how, details as Markdown, the options (read-only, in the asker's order) and for an answered ask the note
  // under the picked options, or the answer when none was picked. An open ask carries Answer and Withdraw.
  // `showTask` names the task an ask is on (the initiative page lists the asks of all its tasks). Without `actions` the
  // list is read-only (the timeline's task preview): no Answer or Withdraw.
  let {
    asks,
    testid,
    showTask = false,
    actions,
  }: { asks: Ask[]; testid: string; showTask?: boolean; actions?: { onanswer: (ask: Ask) => void; onwithdraw: (ref: string) => void } } = $props();

  const now = new Date();
  const small = 'min-h-11 rounded-md border border-border bg-surface-raised px-3 text-sm font-medium text-text';
  const badge = 'inline-block rounded-md border px-2 py-0.5 text-xs font-medium';
</script>

<ul class="flex flex-col gap-2" data-testid={testid}>
  {#each asks as ask (ask.ref)}
    {@const picks = ask.picks ?? []}
    <li class="rounded-md border border-border bg-surface-raised p-3 text-sm wrap-anywhere" data-testid="ask" data-ref={ask.ref} data-state={ask.state}>
      <p>
        <code class="font-mono text-text-muted" data-testid="ask-ref">{ask.ref}</code>
        <span class="{badge} border-border text-text-muted" data-testid="ask-state">{stateLabel(ask.state)}</span>
        {#if blockingLabel(ask) !== ''}<span class="{badge} border-warning text-warning" data-testid="ask-blocking">{blockingLabel(ask)}</span>{/if}
        {#if showTask && ask.task !== undefined}<a class="inline-flex min-h-11 items-center text-accent hover:underline" href={taskHref(ask.task)} data-testid="ask-task">{ask.task}</a>{/if}
      </p>
      <p class="max-w-[75ch] font-medium" data-testid="ask-question">{ask.question}</p>
      <p class="text-text-muted">
        asked by <span data-testid="ask-asker">{ask.asker}</span>, <span data-testid="ask-mode">{modeLabel(ask.mode)}</span>,
        <time datetime={ask.created_at} title={absoluteTime(ask.created_at)}>{relativeTime(ask.created_at, now)}</time>
      </p>
      {#if ask.details !== ''}
        <LongDescription source={ask.details} testid="ask-details" />
      {/if}
      {#if ask.choices.length > 0}
        <ul class="my-2 flex max-w-[75ch] flex-col gap-2" aria-label="Options of {ask.ref}" data-testid="ask-options">
          {#each ask.choices as choice (choice.label)}
            {@const picked = picks.includes(choice.label)}
            <li class="rounded-md border px-3 py-2 {picked ? 'border-accent bg-accent/10' : 'border-border'}" data-testid="ask-option">
              <p class="flex flex-wrap items-center gap-x-2 gap-y-1">
                {#if picked}
                  <span class="font-bold text-accent" data-testid="ask-option-picked"><span aria-hidden="true">✓</span><span class="sr-only">Picked:</span></span>
                {/if}
                <span class="font-medium" data-testid="ask-option-label">{choice.label}</span>
                {#if choice.recommended}
                  <span class="rounded-full border border-accent px-2 text-xs font-semibold text-accent" data-testid="ask-option-recommended">Recommended</span>
                {/if}
              </p>
              {#if choice.description !== ''}
                <!-- renderMarkdown escapes the source first and writes only its own markup (lib/markdown.ts). -->
                <div class="description mt-1" data-testid="ask-option-description">{@html renderMarkdown(choice.description)}</div>
              {/if}
            </li>
          {/each}
        </ul>
      {/if}
      <p class="text-text-muted" data-testid="ask-line">{stateLine(ask)}</p>
      {#if picks.length > 0}
        {#if ask.note}
          <p class="max-w-[75ch]" data-testid="ask-note"><span class="text-text-muted">Note:</span> <span class="whitespace-pre-wrap">{ask.note}</span></p>
        {/if}
      {:else if ask.state === 'answered'}
        <p class="max-w-[75ch]" data-testid="ask-answer"><span class="text-text-muted">Answer:</span> {ask.answer ?? ''}</p>
      {/if}
      {#if actions !== undefined && canAct(ask)}
        {@const { onanswer, onwithdraw } = actions}
        <p class="mt-2 flex flex-wrap gap-2">
          <button type="button" class={small} aria-label="Answer {ask.ref}" onclick={() => onanswer(ask)}>Answer</button>
          <button type="button" class={small} aria-label="Withdraw {ask.ref}" onclick={() => onwithdraw(ask.ref)}>Withdraw</button>
        </p>
      {/if}
    </li>
  {/each}
</ul>
