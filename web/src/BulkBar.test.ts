// Renders the bulk bar (BulkBar.svelte, server-side through svelte/server: the unit tier has no DOM) for a real selection
// store and batch runner, so the count, the progress and the disabling are checked in the markup the views show.
import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';
import BulkBar from './BulkBar.svelte';
import { BatchRunner } from './lib/batch';
import { clearSelection } from './lib/bulkBar';
import { Selection } from './lib/selection';

const noop = () => {};
const actions = [
  { label: 'Close selected', run: noop, testid: 'bulk-close' },
  { label: 'Mark done', run: noop },
];

function three(): Selection {
  const s = new Selection();
  s.setVisible(['a', 'b', 'c', 'd']);
  for (const k of ['a', 'b', 'c']) s.toggle(k);
  return s;
}

// The server render's hydration markers (`<!--[-->`) are not part of what the view shows.
const markup = (selection: Selection, runner = new BatchRunner(), collapsed = false) =>
  render(BulkBar, { props: { selection, runner, verb: 'Closing', actions, collapsed } }).body.replace(/<!--.*?-->/g, '');

// The opening tag of the button with this label.
const tagOf = (html: string, label: string) => html.match(new RegExp(`<button[^>]*>${label}</button>`))?.[0] ?? '';
// The text of the polite live region, tags dropped and spans joined by one space.
const live = (html: string) =>
  (html.match(/<p[^>]*aria-live="polite"[^>]*>([\s\S]*?)<\/p>/)?.[1] ?? '')
    .replace(/<\/span><span/g, '</span> <span')
    .replace(/<[^>]+>/g, '')
    .replace(/\s+/g, ' ')
    .trim();
const isDisabled = (tag: string) => /\sdisabled(=|\s|>)/.test(tag);

// A runner that is mid-batch: the step waits until released.
async function running(selection: Selection): Promise<{ runner: BatchRunner; release: () => void }> {
  const runner = new BatchRunner();
  let release = noop;
  const gate = new Promise<void>((resolve) => (release = resolve));
  const items = [{ key: 'a', ref: 'a' }, { key: 'b', ref: 'b' }, { key: 'c', ref: 'c' }];
  void runner.run(items, () => gate, { selection, verb: 'Closed' });
  await Promise.resolve();
  return { runner, release };
}

describe('BulkBar markup', () => {
  it('renders nothing at 0 ticked keys', () => {
    const s = new Selection();
    s.setVisible(['a', 'b']);
    expect(markup(s)).not.toContain('bulk-bar');
    expect(markup(s)).not.toContain('Clear selection');
  });

  it('renders nothing while its band is collapsed, whatever is ticked', () => {
    expect(markup(three(), new BatchRunner(), true)).not.toContain('bulk-bar');
  });

  it('shows 3 selected inside the polite live region, the actions and Clear selection', () => {
    const html = markup(three());
    expect(live(html)).toBe('3 selected');
    expect(html).toContain('Close selected');
    expect(html).toContain('Mark done');
    expect(html).toContain('Clear selection');
    expect(isDisabled(tagOf(html, 'Close selected'))).toBe(false);
    expect(isDisabled(tagOf(html, 'Mark done'))).toBe(false);
    expect(isDisabled(tagOf(html, 'Clear selection'))).toBe(false);
    expect(html).not.toContain('bulk-progress');
  });

  it('is sticky at the bottom with 44 px buttons', () => {
    const html = markup(three());
    expect(html).toContain('sticky');
    expect(html).toContain('bottom-[calc(3.5rem');
    expect(tagOf(html, 'Clear selection')).toContain('min-h-11');
    expect(tagOf(html, 'Close selected')).toContain('min-h-11');
  });

  it('disables the buttons and shows the progress while a batch runs', async () => {
    const s = three();
    const { runner, release } = await running(s);
    const html = markup(s, runner);
    // The count stays announced in the live region through the batch; the progress shows beside it.
    expect(live(html)).toBe('3 selected Closing 1 of 3');
    expect(html).toMatch(/data-testid="bulk-count"[^>]*>3 selected<\/span>/);
    expect(html).toMatch(/data-testid="bulk-progress"[^>]*>Closing 1 of 3<\/span>/);
    expect(isDisabled(tagOf(html, 'Close selected'))).toBe(true);
    expect(isDisabled(tagOf(html, 'Mark done'))).toBe(true);
    expect(isDisabled(tagOf(html, 'Clear selection'))).toBe(true);
    release();
  });

  it('keeps the live count following the selection while a batch runs', async () => {
    const s = three();
    const { runner, release } = await running(s);
    s.succeed('a');
    expect(live(markup(s, runner))).toBe('2 selected Closing 1 of 3');
    release();
  });

  it('disables the action buttons and Clear selection while stale, keeping the count', () => {
    const s = three();
    s.setStale(true);
    const html = markup(s);
    expect(live(html)).toBe('3 selected');
    expect(html).not.toContain('bulk-progress');
    expect(isDisabled(tagOf(html, 'Close selected'))).toBe(true);
    expect(isDisabled(tagOf(html, 'Mark done'))).toBe(true);
    expect(isDisabled(tagOf(html, 'Clear selection'))).toBe(true);
  });

  it('leaves the ticked keys unchanged when the clear handler runs while stale', () => {
    const s = three();
    s.setStale(true);
    clearSelection(s, false);
    expect(s.keys).toEqual(['a', 'b', 'c']);
    s.setStale(false);
    expect(s.keys).toEqual(['a', 'b', 'c']);
  });
});
