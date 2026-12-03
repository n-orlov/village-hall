// The wiring of a table's columns to its sort controls (PRD R11, SPEC 11): a header per column (SortHeader.svelte) from
// 768 px, and below it the Sort select (SortSelect.svelte), which offers the same choices. This module decides what each
// header shows and what a click, Enter or Space does, so the components only draw it. The comparators, the cycle and the
// `sort=<column>&dir=asc|desc` query are lib/tableSort.ts's and are unchanged; the saved view-state keys are
// lib/viewState.ts's. A view passes its own columns, so a table adopts column sorting by listing them.
import { ariaSort, choiceOf, nextSort, sortChoices, sortFromQuery, sortOfChoice, sortToQuery, type SortChoice, type SortState } from './tableSort';

/** A sortable column and the words the header and the Sort select use for it. */
export interface SortColumn {
  column: string;
  label: string;
}

/** The width from which a table shows its column headers; below it each row is a card and the Sort select is the control. */
export const HEADERS_FROM = 768;
/** The width from which a table that stays cards until the large breakpoint (the API keys table) shows its headers. */
export const HEADERS_FROM_LARGE = 1024;

export type SortSurface = 'headers' | 'select';

/** Which control sorts at a viewport width: the column headers from the breakpoint up, the Sort select below it. */
export function sortSurface(width: number, from: number = HEADERS_FROM): SortSurface {
  return width >= from ? 'headers' : 'select';
}

/** What a header shows: its `aria-sort` value, the direction mark, and the sort a click on it chooses. */
export interface HeaderState {
  column: string;
  label: string;
  ariaSort: 'ascending' | 'descending' | 'none';
  /** A text mark of the direction, so the order is never colour alone; empty when the column is not the sorted one. */
  mark: '▲' | '▼' | '';
  next: SortState;
}

const MARKS = { ascending: '▲', descending: '▼', none: '' } as const;

export function headerState(sort: SortState, { column, label }: SortColumn): HeaderState {
  const state = ariaSort(sort, column);
  return { column, label, ariaSort: state, mark: MARKS[state], next: nextSort(sort, column) };
}

/** The header of every column, in the table's order. */
export function headerStates(sort: SortState, columns: readonly SortColumn[]): HeaderState[] {
  return columns.map((c) => headerState(sort, c));
}

/** The input that activates a header: a click, or a key press. A button reports Enter and Space as a click itself. */
export type HeaderInput = { type: 'click' } | { type: 'key'; key: string };

/** Enter and Space activate a header; every other key leaves the sort alone. */
export function activatesHeader(input: HeaderInput): boolean {
  return input.type === 'click' || input.key === 'Enter' || input.key === ' ' || input.key === 'Spacebar';
}

/** The sort after an input on a column's header: the next step of ascending, descending, default, or the same sort for a key that does nothing. */
export function activate(sort: SortState, column: string, input: HeaderInput): SortState {
  return activatesHeader(input) ? nextSort(sort, column) : sort;
}

/** The choices of the Sort select for the table's columns. */
export function selectChoices(columns: readonly SortColumn[]): SortChoice[] {
  return sortChoices(columns);
}

/** The sort a choice of the Sort select picks; a column the table does not have is the default order. */
export function chooseSort(value: string, columns: readonly SortColumn[]): SortState {
  const sort = sortOfChoice(value);
  return sort !== null && columns.some((c) => c.column === sort.column) ? sort : null;
}

/** The value the Sort select shows for a sort, so it agrees with the headers. */
export function selectValue(sort: SortState): string {
  return choiceOf(sort);
}

/** The sort a fragment or a saved query names: one from before this wiring reads the same, and an unknown column is the default order. */
export function restoreSort(query: string, columns: readonly SortColumn[]): SortState {
  return sortFromQuery(
    query,
    columns.map((c) => c.column),
  );
}

/** The query after a sort change: the view's other parameters stay, in their order, and `sort` and `dir` come last. */
export function queryWithSort(query: string, sort: SortState): string {
  const params = new URLSearchParams(query);
  params.delete('sort');
  params.delete('dir');
  return [params.toString(), sortToQuery(sort)].filter((part) => part !== '').join('&');
}

/** The fragment of a view for a sort: the route, then `?` and the query unless it is empty. */
export function sortedHash(route: string, query: string, sort: SortState): string {
  const next = queryWithSort(query, sort);
  return next === '' ? route : `${route}?${next}`;
}

/** The table views: each sorts through column headers from 768 px and the Sort select below it, never through the shared sort control. */
export const TABLE_VIEW_SOURCES: readonly string[] = ['Tasks', 'Initiatives', 'InitiativePage', 'Archive', 'Actors', 'ApiKeys'].map((name) => `${name}.svelte`);

/** True when a component's source uses the shared sort control: it imports SortControl.svelte or renders `<SortControl`. */
export function rendersSortControl(source: string): boolean {
  return /\bSortControl\.svelte\b/.test(source) || /<SortControl\b/.test(source);
}
