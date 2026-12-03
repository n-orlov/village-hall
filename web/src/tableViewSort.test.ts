import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { TABLE_VIEW_SOURCES, rendersSortControl } from './lib/columnSort.ts';

// R11: a table sorts through its column headers (and the Sort select below 768 px), never through the shared sort control,
// which only the card views (Now, Timeline) still render.
describe('no table view renders the shared sort control', () => {
  it('names the six table views', () => {
    expect(TABLE_VIEW_SOURCES).toEqual(['Tasks.svelte', 'Initiatives.svelte', 'InitiativePage.svelte', 'Archive.svelte', 'Actors.svelte', 'ApiKeys.svelte']);
  });

  it.each(TABLE_VIEW_SOURCES)('%s renders no SortControl', (file) => {
    const source = readFileSync(join(import.meta.dirname, file), 'utf8');
    expect(source.length).toBeGreaterThan(0);
    expect(rendersSortControl(source)).toBe(false);
  });

  it('fails when a view imports or renders SortControl', () => {
    expect(rendersSortControl("import SortControl from './SortControl.svelte';")).toBe(true);
    expect(rendersSortControl('<div><SortControl columns={c} {sort} onsort={f} /></div>')).toBe(true);
    expect(rendersSortControl('<SortControl\n  columns={c}\n/>')).toBe(true);
  });

  it('passes a view that sorts through the headers and the Sort select', () => {
    expect(rendersSortControl("import SortHeader from './SortHeader.svelte';\nimport SortSelect from './SortSelect.svelte';\n<SortHeader />")).toBe(false);
  });
});
