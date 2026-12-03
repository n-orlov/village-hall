import { describe, expect, it } from 'vitest';
import {
  HEADERS_FROM,
  HEADERS_FROM_LARGE,
  activate,
  activatesHeader,
  chooseSort,
  headerState,
  headerStates,
  queryWithSort,
  restoreSort,
  selectChoices,
  selectValue,
  sortSurface,
  sortedHash,
  type SortColumn,
} from './columnSort';
import { sortFromQuery, sortToQuery, type SortState } from './tableSort';
import { VIEW_KEY_PREFIX, loadViewQuery, saveViewQuery, type ViewStorage } from './viewState';

const columns: SortColumn[] = [
  { column: 'ref', label: 'Ref' },
  { column: 'title', label: 'Title' },
];
const click = { type: 'click' } as const;

describe('the three-state cycle', () => {
  it('goes ascending, descending, then the default order, on a click', () => {
    let sort: SortState = null;
    sort = activate(sort, 'ref', click);
    expect(sort).toEqual({ column: 'ref', dir: 'asc' });
    sort = activate(sort, 'ref', click);
    expect(sort).toEqual({ column: 'ref', dir: 'desc' });
    sort = activate(sort, 'ref', click);
    expect(sort).toBeNull();
    expect(activate(sort, 'ref', click)).toEqual({ column: 'ref', dir: 'asc' });
  });

  it('cycles the same way on Enter and on Space', () => {
    for (const key of ['Enter', ' ']) {
      const input = { type: 'key', key } as const;
      const one = activate(null, 'title', input);
      const two = activate(one, 'title', input);
      expect(one).toEqual({ column: 'title', dir: 'asc' });
      expect(two).toEqual({ column: 'title', dir: 'desc' });
      expect(activate(two, 'title', input)).toBeNull();
    }
  });

  it('takes the old Spacebar name as Space and leaves the sort alone for any other key', () => {
    expect(activatesHeader({ type: 'key', key: 'Spacebar' })).toBe(true);
    const sort: SortState = { column: 'ref', dir: 'desc' };
    for (const key of ['Tab', 'a', 'ArrowDown', 'Escape', '', 'enter']) {
      expect(activatesHeader({ type: 'key', key })).toBe(false);
      expect(activate(sort, 'ref', { type: 'key', key })).toBe(sort);
    }
  });

  it('starts another column at ascending, whatever the sorted column was', () => {
    expect(activate({ column: 'ref', dir: 'desc' }, 'title', click)).toEqual({ column: 'title', dir: 'asc' });
    expect(activate({ column: 'ref', dir: 'asc' }, 'title', click)).toEqual({ column: 'title', dir: 'asc' });
  });
});

describe('what a header shows', () => {
  it('has aria-sort and a mark per state', () => {
    const ref = columns[0]!;
    expect(headerState(null, ref)).toEqual({ column: 'ref', label: 'Ref', ariaSort: 'none', mark: '', next: { column: 'ref', dir: 'asc' } });
    expect(headerState({ column: 'ref', dir: 'asc' }, ref)).toEqual({
      column: 'ref',
      label: 'Ref',
      ariaSort: 'ascending',
      mark: '▲',
      next: { column: 'ref', dir: 'desc' },
    });
    expect(headerState({ column: 'ref', dir: 'desc' }, ref)).toEqual({ column: 'ref', label: 'Ref', ariaSort: 'descending', mark: '▼', next: null });
  });

  it('shows only the sorted column as sorted', () => {
    const states = headerStates({ column: 'title', dir: 'desc' }, columns);
    expect(states.map((s) => s.column)).toEqual(['ref', 'title']);
    expect(states.map((s) => s.ariaSort)).toEqual(['none', 'descending']);
    expect(states.map((s) => s.mark)).toEqual(['', '▼']);
    expect(headerStates(null, columns).every((s) => s.ariaSort === 'none' && s.mark === '')).toBe(true);
    expect(headerStates({ column: 'gone', dir: 'asc' }, columns).every((s) => s.ariaSort === 'none')).toBe(true);
  });
});

describe('the surface', () => {
  it('is the Sort select below 768 px and the headers from it', () => {
    expect(HEADERS_FROM).toBe(768);
    expect(sortSurface(390)).toBe('select');
    expect(sortSurface(767)).toBe('select');
    expect(sortSurface(768)).toBe('headers');
    expect(sortSurface(1440)).toBe('headers');
  });

  it('moves to 1024 px for a table that stays cards until the large breakpoint', () => {
    expect(HEADERS_FROM_LARGE).toBe(1024);
    expect(sortSurface(800, HEADERS_FROM_LARGE)).toBe('select');
    expect(sortSurface(1024, HEADERS_FROM_LARGE)).toBe('headers');
  });
});

describe('the Sort select', () => {
  it('offers the default order and each column in both directions', () => {
    expect(selectChoices(columns).map((c) => c.value)).toEqual(['', 'ref:asc', 'ref:desc', 'title:asc', 'title:desc']);
  });

  it('shows the sort the headers show, and reads every choice back', () => {
    for (const choice of selectChoices(columns)) {
      expect(selectValue(chooseSort(choice.value, columns))).toBe(choice.value);
    }
    expect(selectValue({ column: 'title', dir: 'desc' })).toBe('title:desc');
    expect(selectValue(null)).toBe('');
  });

  it('reads a column the table lacks, or a broken value, as the default order', () => {
    expect(chooseSort('flags:asc', columns)).toBeNull();
    expect(chooseSort('title:up', columns)).toBeNull();
    expect(chooseSort('title', columns)).toBeNull();
  });
});

describe('the fragment round trip', () => {
  it('writes sort and dir and reads the same sort back, for every state of every column', () => {
    const states: SortState[] = [null, ...columns.flatMap(({ column }) => [{ column, dir: 'asc' as const }, { column, dir: 'desc' as const }])];
    for (const sort of states) {
      expect(restoreSort(queryWithSort('', sort), columns)).toEqual(sort);
    }
  });

  it('writes the query the other views write, and nothing for the default order', () => {
    expect(queryWithSort('', { column: 'ref', dir: 'desc' })).toBe('sort=ref&dir=desc');
    expect(queryWithSort('', { column: 'ref', dir: 'desc' })).toBe(sortToQuery({ column: 'ref', dir: 'desc' }));
    expect(queryWithSort('', null)).toBe('');
  });

  it('keeps the other parameters, in order, and puts the sort last', () => {
    expect(queryWithSort('status=all&sort=ref&dir=asc&tag=x', { column: 'title', dir: 'desc' })).toBe('status=all&tag=x&sort=title&dir=desc');
    expect(queryWithSort('status=all&sort=ref&dir=asc', null)).toBe('status=all');
  });

  it('builds the fragment of a route', () => {
    expect(sortedHash('#/settings/keys', '', null)).toBe('#/settings/keys');
    expect(sortedHash('#/settings/keys', '', { column: 'ref', dir: 'asc' })).toBe('#/settings/keys?sort=ref&dir=asc');
    expect(sortedHash('#/tasks', 'tag=x', { column: 'ref', dir: 'asc' })).toBe('#/tasks?tag=x&sort=ref&dir=asc');
    expect(sortedHash('#/tasks', 'sort=ref&dir=asc', null)).toBe('#/tasks');
  });

  it('reads an unknown column or a bad dir as the default order, and a missing dir as ascending', () => {
    expect(restoreSort('sort=nope&dir=desc', columns)).toBeNull();
    expect(restoreSort('sort=ref&dir=sideways', columns)).toBeNull();
    expect(restoreSort('sort=ref', columns)).toEqual({ column: 'ref', dir: 'asc' });
    expect(restoreSort('', columns)).toBeNull();
  });
});

describe('a saved query written before this wiring', () => {
  const memory = (): ViewStorage & { items: Map<string, string> } => {
    const items = new Map<string, string>();
    return {
      items,
      getItem: (key) => items.get(key) ?? null,
      setItem: (key, value) => void items.set(key, value),
      removeItem: (key) => void items.delete(key),
      key: (index) => [...items.keys()][index] ?? null,
      get length() {
        return items.size;
      },
    };
  };

  it('still restores: the stored value is the one the older code wrote, under the same key', () => {
    const storage = memory();
    storage.setItem(`${VIEW_KEY_PREFIX}keys`, JSON.stringify({ v: 1, query: 'status=all&sort=title&dir=desc' }));
    const saved = loadViewQuery(storage, 'keys');
    expect(saved).toBe('status=all&sort=title&dir=desc');
    expect(restoreSort(saved ?? '', columns)).toEqual({ column: 'title', dir: 'desc' });
    expect(restoreSort(saved ?? '', columns)).toEqual(sortFromQuery(saved ?? '', ['ref', 'title']));
  });

  it('reads a saved sort whose column the table no longer has as the default order', () => {
    expect(restoreSort('sort=flags&dir=asc', columns)).toBeNull();
  });

  it('writes under the same key and shape after a change, so the older code reads it too', () => {
    const storage = memory();
    saveViewQuery(storage, 'keys', queryWithSort('', { column: 'ref', dir: 'asc' }));
    expect(storage.items.get(`${VIEW_KEY_PREFIX}keys`)).toBe(JSON.stringify({ v: 1, query: 'sort=ref&dir=asc' }));
    expect(VIEW_KEY_PREFIX).toBe('vh.view.v1.');
  });
});
