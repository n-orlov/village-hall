// The Backlog view's own state (PRD R5, R16, SPEC 11): the two toggles and the chip filter, in one fragment query
// (`#/backlog?initiative=a&tag=x&notready=1&watch=1`), which the shared view-state helper (lib/viewState.ts) saves and
// restores under `vh.view.v1.backlog`. Only what differs from the defaults (both toggles off, no chip) is written.
import { chipsFromQuery, chipsToParams, mergeChoices, NO_CHIPS, type ChipState, type TagChoice } from './chipFilter';
import type { TaskListItem } from './initiatives';

/** The name of the view's saved state: the key is `vh.view.v1.backlog`. */
export const BACKLOG_VIEW = 'backlog';

/** Everything a Backlog fragment holds. */
export interface BacklogViewState {
  /** Show not ready: the open work tasks that are held up are drawn too, each with its reason chip. */
  notReady: boolean;
  /** Show watch: the open watch tasks are drawn too, each with a `watch` chip. */
  watch: boolean;
  chips: ChipState;
}

export const DEFAULT_BACKLOG_VIEW: BacklogViewState = { notReady: false, watch: false, chips: NO_CHIPS };

/** A toggle is on only for the exact text `1`: any other value is off. */
function flag(params: URLSearchParams, name: string): boolean {
  return params.get(name) === '1';
}

/** The state a query names: an unknown or absent value is the default. */
export function viewFromQuery(query: string): BacklogViewState {
  const params = new URLSearchParams(query);
  return { notReady: flag(params, 'notready'), watch: flag(params, 'watch'), chips: chipsFromQuery(query) };
}

/** The query of a state: the repeated `initiative` and `tag` first, then `notready=1` and `watch=1` for a toggle that is on. */
export function viewToQuery(state: BacklogViewState): string {
  const params = new URLSearchParams();
  chipsToParams(params, state.chips);
  if (state.notReady) params.set('notready', '1');
  if (state.watch) params.set('watch', '1');
  return params.toString();
}

/** The fragment of the view for a state: `#/backlog`, or `#/backlog?...`. */
export function backlogViewHash(state: BacklogViewState): string {
  const query = viewToQuery(state);
  return query === '' ? '#/backlog' : `#/backlog?${query}`;
}

/** The query a fragment carries: everything after its first `?`. */
export function queryOfHash(hash: string): string {
  const at = hash.indexOf('?');
  return at < 0 ? '' : hash.slice(at + 1);
}

/** Whether the state differs from the default, so the view offers Clear filters. */
export function backlogFiltered(state: BacklogViewState): boolean {
  return viewToQuery(state) !== '';
}

/** The tag chips on offer after a read: those known, the tags the tasks and the initiatives carry (every source) and the chosen ones. */
export function backlogTagChoices(
  known: readonly TagChoice[],
  tasks: readonly Pick<TaskListItem, 'tag_marks'>[],
  initiatives: readonly { tags: readonly string[] }[],
  chosen: readonly string[],
): TagChoice[] {
  const marks = [
    ...tasks.flatMap((t) => t.tag_marks ?? []),
    ...initiatives.flatMap((i) => i.tags.map((tag) => ({ tag, source: 'initiative' as const }))),
  ];
  return mergeChoices(known, marks, chosen);
}
