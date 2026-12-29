<script lang="ts">
  import { arrowTarget, type AskChoice } from './lib/asks';
  import { renderMarkdown } from './lib/markdown';

  // The options of an ask in the Answer dialog, a full-width card each: a radio on a single choice, a checkbox on a
  // `multi` ask. The whole card picks its option, but for a link in a description, which is only opened. From the keyboard
  // the arrows move between the cards, picking on a single choice, and Space toggles. A `locked` card takes no pick.
  let {
    choices,
    multi,
    picks,
    locked,
    onpick,
  }: { choices: AskChoice[]; multi: boolean; picks: string[]; locked: boolean; onpick: (label: string) => void } = $props();

  function click(event: MouseEvent, label: string) {
    if (!locked && (event.target as Element).closest('a') === null) onpick(label);
  }

  // Both keys are taken from the browser: its arrows move within radios only, and its Space does not clear a picked radio.
  function keydown(event: KeyboardEvent, index: number) {
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    const next = arrowTarget(event.key, index, choices.length);
    if (next === undefined && event.key !== ' ') return;
    event.preventDefault();
    if (next === undefined) {
      if (!event.repeat) onpick(choices[index].label);
      return;
    }
    const cards = (event.currentTarget as Element).closest('[data-testid=answer-options]')!;
    cards.querySelectorAll<HTMLInputElement>('input[name=pick]')[next].focus();
    if (!multi && !picks.includes(choices[next].label)) onpick(choices[next].label);
  }

  // Firefox clicks a checkbox when Space comes up, whatever was done as it went down.
  function keyup(event: KeyboardEvent) {
    if (event.key === ' ') event.preventDefault();
  }
</script>

<div class="space-y-2" role={multi ? 'group' : 'radiogroup'} aria-label="Suggested answers" data-testid="answer-options">
  {#each choices as choice, i (choice.label)}
    {@const selected = picks.includes(choice.label)}
    <!-- The keyboard works the input. -->
    <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
    <div
      class="answer-card scroll-my-2 flex {locked ? 'cursor-default opacity-60' : 'cursor-pointer'} items-start gap-1 rounded-md border-2 py-1 pr-3 pl-1 {selected || choice.recommended ? 'border-accent' : 'border-border'} {selected ? 'bg-accent/10' : ''}"
      data-testid="answer-option"
      onclick={(event) => click(event, choice.label)}
    >
      <span class="relative flex h-11 w-11 shrink-0 items-center justify-center">
        <input
          type={multi ? 'checkbox' : 'radio'}
          name="pick"
          value={choice.label}
          class="absolute inset-0 m-0 h-full w-full enabled:cursor-pointer appearance-none rounded-md"
          checked={selected}
          disabled={locked}
          aria-labelledby="answer-option-{i}-label{choice.recommended ? ` answer-option-${i}-pill` : ''}"
          aria-describedby={choice.description === '' ? undefined : `answer-option-${i}-description`}
          onkeydown={(event) => keydown(event, i)}
          onkeyup={keyup}
        />
        <span class="answer-control" aria-hidden="true" data-testid="answer-control"></span>
      </span>
      <div class="min-w-0 flex-auto space-y-1 py-2.5">
        <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span id="answer-option-{i}-label" class="font-medium wrap-anywhere" data-testid="answer-option-label">{choice.label}</span>
          {#if choice.recommended}
            <span id="answer-option-{i}-pill" class="rounded-full border border-accent px-2 text-xs font-semibold text-accent" data-testid="answer-recommended">Recommended</span>
          {/if}
        </div>
        {#if choice.description !== ''}
          <!-- renderMarkdown escapes the source first and writes only its own markup (lib/markdown.ts). -->
          <div id="answer-option-{i}-description" class="description text-sm wrap-anywhere" data-testid="answer-option-description">{@html renderMarkdown(choice.description)}</div>
        {/if}
      </div>
      <span class="mt-2.5 w-5 shrink-0 text-center text-lg leading-6 font-bold text-accent {selected ? '' : 'invisible'}" aria-hidden="true" data-testid="answer-check">✓</span>
    </div>
  {/each}
  {#if multi}
    <p class="text-sm text-text-muted" aria-live="polite" data-testid="answer-selected">{picks.length} selected</p>
  {/if}
</div>
