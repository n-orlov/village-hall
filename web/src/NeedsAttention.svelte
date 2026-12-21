<script lang="ts">
  import { taskHref } from './lib/taskPage';
  import type { TaskRow } from './lib/initiativePage';
  import { moreText } from './lib/needsAttention';
  import { toneClasses } from './lib/presentation';
  import TagChips from './TagChips.svelte';
  import type { TagEditor } from './lib/taskTags';
  import type { Snippet } from 'svelte';

  // The Needs attention section (PRD R2): one card per task that needs a person, its attention badges and its flags, in the
  // order the caller gives; nothing at all when there are none. `showInitiative` adds the task's initiative (the Tasks view).
  // `lead` and `tail` draw what the Tasks list adds to a card (its bulk actions' checkbox, first, and the reason a batch left, last); the
  // initiative page passes neither, and no bulk code is imported here.
  let {
    rows,
    more,
    moreHref,
    showInitiative,
    editor,
    lead,
    tail,
  }: { rows: TaskRow[]; more: number; moreHref: string; showInitiative: boolean; editor?: (row: TaskRow) => TagEditor | undefined; lead?: Snippet<[TaskRow]>; tail?: Snippet<[TaskRow]> } = $props();

  const badge = 'inline-block rounded-md border px-2 py-0.5 text-xs font-medium';
</script>

{#if rows.length > 0}
  <section aria-labelledby="needs-attention-heading" class="mb-6" data-testid="needs-attention">
    <h3 id="needs-attention-heading" class="mb-3 text-lg font-bold">Needs attention <span class="font-normal text-text-muted" data-testid="needs-count">({rows.length + more})</span></h3>
    <ul class="flex flex-col gap-3">
      {#each rows as row (row.id)}
        <li
          data-testid="needs-row"
          data-ref={row.ref}
          class="vh-card flex flex-wrap items-center gap-x-3 gap-y-2 rounded-md border border-warning bg-surface-raised p-4"
        >
          {@render lead?.(row)}
          <a class="inline-flex min-h-11 max-w-full min-w-11 items-center font-mono text-sm wrap-anywhere text-accent hover:underline" href={taskHref(row.ref)} data-testid="needs-ref">{row.ref}</a>
          {#if showInitiative}
            <a class="inline-flex min-h-11 max-w-full min-w-11 items-center text-sm wrap-anywhere text-accent hover:underline" href="#/i/{row.initiative}" data-testid="needs-initiative">{row.initiative}</a>
          {/if}
          <span class="order-last w-full min-w-0 font-medium wrap-anywhere md:order-none md:w-auto md:flex-1" data-testid="needs-title">{row.title}</span>
          {#if row.marks.length > 0 || editor?.(row) !== undefined}
            <div class="order-last w-full min-w-0"><TagChips marks={row.marks} ref={row.ref} editor={editor?.(row)} /></div>
          {/if}
          <span class="flex max-w-full min-w-0 flex-wrap gap-1" data-testid="needs-badges">
            {#each row.attention as reason (reason.reason)}
              <span class="{badge} {toneClasses(reason.tone)}" data-testid="attention-{reason.reason}">
                <span aria-hidden="true">{reason.label}</span><span class="sr-only">{reason.name}</span>
              </span>
            {/each}
            {#each row.badges as flag (flag.key)}
              <span class="{badge} {toneClasses(flag.tone)}" data-testid="flag-{flag.key}">{flag.label}</span>
            {/each}
          </span>
          {#if row.holder !== ''}
            <span class="max-w-full min-w-0 text-sm wrap-anywhere text-text-muted" data-testid="needs-holder">{row.holder}</span>
          {/if}
          {@render tail?.(row)}
        </li>
      {/each}
    </ul>
    {#if more > 0}
      <p class="mt-3 text-sm">
        <a class="inline-flex min-h-11 items-center text-accent hover:underline" href={moreHref} data-testid="needs-more">{moreText(more)}</a>
      </p>
    {/if}
  </section>
{/if}
