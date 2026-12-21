import { describe, expect, it } from 'vitest';
import { MAX_TAGS } from './taskTags';
import { readNeeds, withoutNeeds, type NeedsAttention, type PageReader } from './needsAttention';
import {
  actionCount,
  actionLabel,
  appliesTo,
  closeLeaseLines,
  leaseLine,
  planSimple,
  planTag,
  removableTags,
  selectLabel,
  skipReason,
  TASKS_ACTIONS,
  tasksBulkDisabled,
  nextShown,
  drawnRows,
  shownEmpty,
  visibleOrder,
  type BulkRow,
  type SideRead,
  type TasksAction,
} from './tasksBulk';

type Lease = BulkRow['live_leases'][number];
const lease = (ref: string, actor: string, intent = 'work'): Lease => ({ ref, actor, intent }) as Lease;
const own = (...tags: string[]) => tags.map((tag) => ({ tag, source: 'task' as const }));
const row = (ref: string, status: string, extra: Partial<Record<'leases' | 'marks', unknown[]>> = {}): BulkRow =>
  ({ ref, title: `Title of ${ref}`, status, tag_marks: extra.marks ?? [], live_leases: extra.leases ?? [] }) as BulkRow;

// the six row kinds of the criteria: open, done and closed, each without and with a live lease, each with an own tag so that
// Remove tag's rule is decided by status and lease alone (the server never leaves a live lease on a done or closed task, but
// the rules must not depend on that)
const mark = { marks: own('x') };
const open = row('aa-1', 'open', mark);
const openLeased = row('aa-2', 'open', { ...mark, leases: [lease('L3', 'alice')] });
const done = row('aa-3', 'done', mark);
const doneLeased = row('aa-4', 'done', { ...mark, leases: [lease('L5', 'bob')] });
const closed = row('aa-5', 'closed', mark);
const closedLeased = row('aa-6', 'closed', { ...mark, leases: [lease('L6', 'cy')] });
const six = [open, openLeased, done, doneLeased, closed, closedLeased];
const plain = row('aa-7', 'open');

function applied(action: TasksAction, rows: readonly BulkRow[]): string[] {
  return rows.filter((r) => appliesTo(action, r)).map((r) => r.ref);
}

describe('applies-to per action over six row kinds', () => {
  it('Close applies to open and done rows, with or without a live lease, and not to a closed one', () => {
    expect(applied('close', six)).toEqual(['aa-1', 'aa-2', 'aa-3', 'aa-4']);
  });

  it('Mark done applies to an open row with no live lease only', () => {
    expect(applied('done', six)).toEqual(['aa-1']);
  });

  it('Reopen applies to done and closed rows and not to an open one', () => {
    expect(applied('reopen', six)).toEqual(['aa-3', 'aa-4', 'aa-5', 'aa-6']);
  });

  it('Add tag counts the rows that are not closed, leased or not', () => {
    expect(applied('addTag', six)).toEqual(['aa-1', 'aa-2', 'aa-3', 'aa-4']);
  });

  it('Remove tag counts the rows that are not closed and carry an own tag, leased or not', () => {
    expect(applied('removeTag', six)).toEqual(['aa-1', 'aa-2', 'aa-3', 'aa-4']);
  });

  it('Remove tag does not count a row, open or done, with no own tag', () => {
    expect(applied('removeTag', [plain, row('aa-8', 'done'), row('aa-9', 'done', { leases: [lease('L9', 'dee')] })])).toEqual([]);
  });

  it('each action decides each of the six kinds as the matrix says', () => {
    const matrix = Object.fromEntries(TASKS_ACTIONS.map((a) => [a, six.map((r) => appliesTo(a, r))]));
    expect(matrix).toEqual({
      close: [true, true, true, true, false, false],
      done: [true, false, false, false, false, false],
      reopen: [false, false, true, true, true, true],
      addTag: [true, true, true, true, false, false],
      removeTag: [true, true, true, true, false, false],
    });
  });

  it('a tag only an initiative or an actor kind gives is not an own tag for Remove tag', () => {
    const inherited = row('t-1', 'open', { marks: [{ tag: 'team', source: 'initiative' }, { tag: 'ralph', source: 'actor' }] });
    expect(appliesTo('removeTag', inherited)).toBe(false);
    expect(skipReason('removeTag', inherited)).toBe('no own tags');
  });

  it('counts per action are the number of rows each applies to, over nothing and over the six', () => {
    expect(TASKS_ACTIONS.map((a) => actionCount(a, six))).toEqual([4, 1, 4, 4, 4]);
    expect(TASKS_ACTIONS.map((a) => actionCount(a, []))).toEqual([0, 0, 0, 0, 0]);
  });

  it('lists the five actions in the bar order and labels each with its count', () => {
    expect(TASKS_ACTIONS).toEqual(['close', 'done', 'reopen', 'addTag', 'removeTag']);
    expect(TASKS_ACTIONS.map((a) => actionLabel(a, 3))).toEqual(['Close (3)', 'Mark done (3)', 'Reopen (3)', 'Add tag (3)', 'Remove tag (3)']);
    expect(actionLabel('done', 0)).toBe('Mark done (0)');
  });
});

describe('the skipped reasons', () => {
  it('names the status that makes Close, Mark done and Reopen skip a row', () => {
    expect(skipReason('close', closed)).toBe('already closed');
    expect(skipReason('done', done)).toBe('already done');
    expect(skipReason('done', closed)).toBe('closed');
    expect(skipReason('reopen', open)).toBe('already open');
    expect(skipReason('addTag', closed)).toBe('closed');
    expect(skipReason('removeTag', closed)).toBe('closed');
  });

  it('gives no reason when the action applies', () => {
    expect(skipReason('close', open)).toBeUndefined();
    expect(skipReason('done', open)).toBeUndefined();
    expect(skipReason('reopen', closed)).toBeUndefined();
    expect(skipReason('addTag', open)).toBeUndefined();
    expect(skipReason('removeTag', row('t', 'open', { marks: own('x') }))).toBeUndefined();
  });

  it('Mark done skips an open row for its live lease as `held by <holder> (L<n>)`', () => {
    expect(skipReason('done', openLeased)).toBe('held by alice (L3)');
  });

  it('a done or closed row with a live lease is skipped for its status, not its lease', () => {
    expect(skipReason('done', doneLeased)).toBe('already done');
    expect(skipReason('done', closedLeased)).toBe('closed');
    expect(skipReason('close', closedLeased)).toBe('already closed');
    expect(skipReason('addTag', closedLeased)).toBe('closed');
    expect(skipReason('removeTag', closedLeased)).toBe('closed');
    expect(skipReason('reopen', doneLeased)).toBeUndefined();
    expect(skipReason('reopen', closedLeased)).toBeUndefined();
  });

  it('Mark done lists every lease of a row, comma separated, whoever holds it', () => {
    const two = row('aa-9', 'open', { leases: [lease('L3', 'alice'), lease('L7', 'bob:ralph')] });
    expect(skipReason('done', two)).toBe('held by alice (L3), held by bob:ralph (L7)');
  });

  it('a live lease does not stop Close, Reopen or a tag change', () => {
    expect(skipReason('close', openLeased)).toBeUndefined();
    expect(skipReason('close', doneLeased)).toBeUndefined();
    expect(skipReason('addTag', openLeased)).toBeUndefined();
    expect(skipReason('removeTag', openLeased)).toBeUndefined();
  });

  it('a plan of Mark done keeps the skipped rows in order with ref, title and reason, and the rows to change in order', () => {
    const plan = planSimple('done', [openLeased, open, done, row('aa-8', 'open')]);
    expect(plan.change.map((r) => r.ref)).toEqual(['aa-1', 'aa-8']);
    expect(plan.skipped).toEqual([
      { ref: 'aa-2', title: 'Title of aa-2', reason: 'held by alice (L3)' },
      { ref: 'aa-3', title: 'Title of aa-3', reason: 'already done' },
    ]);
  });

  it('a plan of Close and of Reopen splits the six rows by their rules', () => {
    const close = planSimple('close', six);
    expect(close.change.map((r) => r.ref)).toEqual(['aa-1', 'aa-2', 'aa-3', 'aa-4']);
    expect(close.skipped.map((s) => [s.ref, s.reason])).toEqual([
      ['aa-5', 'already closed'],
      ['aa-6', 'already closed'],
    ]);
    const reopen = planSimple('reopen', six);
    expect(reopen.change.map((r) => r.ref)).toEqual(['aa-3', 'aa-4', 'aa-5', 'aa-6']);
    expect(reopen.skipped.map((s) => [s.ref, s.reason])).toEqual([
      ['aa-1', 'already open'],
      ['aa-2', 'already open'],
    ]);
  });

  it('a plan of Mark done over the six changes the open unleased row and gives each other its reason', () => {
    const plan = planSimple('done', six);
    expect(plan.change.map((r) => r.ref)).toEqual(['aa-1']);
    expect(plan.skipped.map((s) => [s.ref, s.reason])).toEqual([
      ['aa-2', 'held by alice (L3)'],
      ['aa-3', 'already done'],
      ['aa-4', 'already done'],
      ['aa-5', 'closed'],
      ['aa-6', 'closed'],
    ]);
  });

  it('a plan over no rows changes and skips nothing', () => {
    expect(planSimple('close', [])).toEqual({ change: [], skipped: [] });
  });
});

describe('the tag plan for five rows', () => {
  const closedRow = row('c-1', 'closed', { marks: own('red') });
  const ownRow = row('o-1', 'open', { marks: own('red', 'blue') });
  const inheritedRow = row('i-1', 'open', { marks: [{ tag: 'red', source: 'initiative' }] });
  const plainRow = row('p-1', 'done', { marks: own('blue') });
  const fullRow = row('f-1', 'open', { marks: own(...Array.from({ length: MAX_TAGS }, (_, n) => `t${n}`)) });
  const five = [closedRow, ownRow, inheritedRow, plainRow, fullRow];

  it('Add tag skips a closed row', () => {
    const plan = planTag('addTag', five, 'red');
    expect(plan).toMatchObject({ kind: 'ready', tag: 'red' });
    expect(plan.kind === 'ready' && plan.plan.skipped.find((s) => s.ref === 'c-1')).toEqual({ ref: 'c-1', title: 'Title of c-1', reason: 'closed' });
  });

  it('Add tag skips a row that has the tag as an own tag', () => {
    const plan = planTag('addTag', [ownRow], 'red');
    expect(plan).toEqual({ kind: 'ready', tag: 'red', plan: { change: [], skipped: [{ ref: 'o-1', title: 'Title of o-1', reason: 'already has tag red' }] } });
  });

  it('Add tag adds an own tag to a row that has it only from its initiative', () => {
    const plan = planTag('addTag', [inheritedRow], 'red');
    expect(plan).toEqual({ kind: 'ready', tag: 'red', plan: { change: [inheritedRow], skipped: [] } });
  });

  it('Add tag adds the tag to a row without it', () => {
    const plan = planTag('addTag', [plainRow], 'red');
    expect(plan).toEqual({ kind: 'ready', tag: 'red', plan: { change: [plainRow], skipped: [] } });
  });

  it('Add tag skips a row at the tag limit with the reason the tag rule gives', () => {
    const plan = planTag('addTag', [fullRow], 'red');
    expect(plan).toEqual({
      kind: 'ready',
      tag: 'red',
      plan: { change: [], skipped: [{ ref: 'f-1', title: 'Title of f-1', reason: `A task carries at most ${MAX_TAGS} tags.` }] },
    });
  });

  it('Add tag over the five rows changes the two that can take it, in order, and skips the three others', () => {
    const plan = planTag('addTag', five, 'red');
    expect(plan.kind === 'ready' && plan.plan.change.map((r) => r.ref)).toEqual(['i-1', 'p-1']);
    expect(plan.kind === 'ready' && plan.plan.skipped.map((s) => s.ref)).toEqual(['c-1', 'o-1', 'f-1']);
  });

  it('a row at the limit that already has the tag is skipped as having it', () => {
    const full = row('f-2', 'open', { marks: own('red', ...Array.from({ length: MAX_TAGS - 1 }, (_, n) => `t${n}`)) });
    const plan = planTag('addTag', [full], 'red');
    expect(plan.kind === 'ready' && plan.plan.skipped[0]!.reason).toBe('already has tag red');
  });

  it('a row one under the limit still takes the tag', () => {
    const nearly = row('f-3', 'open', { marks: own(...Array.from({ length: MAX_TAGS - 1 }, (_, n) => `t${n}`)) });
    expect(planTag('addTag', [nearly], 'red')).toMatchObject({ kind: 'ready', plan: { change: [nearly] } });
  });

  it('normalises the typed tag: trimmed and lowercased', () => {
    expect(planTag('addTag', [plainRow], '  Red ')).toMatchObject({ kind: 'ready', tag: 'red' });
    expect(planTag('removeTag', [ownRow], ' RED')).toMatchObject({ kind: 'ready', tag: 'red' });
  });

  it('refuses a tag the grammar refuses, sending nothing, whatever the rows', () => {
    const message = 'A tag is lowercase letters, digits and . _ : -, starts with a letter or digit and has at most 40 characters.';
    expect(planTag('addTag', five, 'has space')).toEqual({ kind: 'invalid', message });
    expect(planTag('removeTag', five, '-lead')).toEqual({ kind: 'invalid', message });
    expect(planTag('addTag', five, 'x'.repeat(41))).toEqual({ kind: 'invalid', message });
    expect(planTag('addTag', five, 'x'.repeat(40))).toMatchObject({ kind: 'ready' });
  });

  it('asks for a tag when none is typed, in the words of the action', () => {
    expect(planTag('addTag', five, '   ')).toEqual({ kind: 'invalid', message: 'Type a tag to add.' });
    expect(planTag('removeTag', five, '')).toEqual({ kind: 'invalid', message: 'Choose a tag to remove.' });
  });

  it('Remove tag changes the rows that carry the tag as an own tag and skips the others with the reason', () => {
    const plan = planTag('removeTag', five, 'red');
    expect(plan.kind === 'ready' && plan.plan.change.map((r) => r.ref)).toEqual(['o-1']);
    expect(plan.kind === 'ready' && plan.plan.skipped).toEqual([
      { ref: 'c-1', title: 'Title of c-1', reason: 'closed' },
      { ref: 'i-1', title: 'Title of i-1', reason: 'no own tags' },
      { ref: 'p-1', title: 'Title of p-1', reason: 'no own tag red' },
      { ref: 'f-1', title: 'Title of f-1', reason: 'no own tag red' },
    ]);
  });
});

describe('the Remove tag count and offered tags', () => {
  const rows = [
    row('a-1', 'open', { marks: [...own('zed', 'beta'), { tag: 'team', source: 'initiative' as const }] }),
    row('a-2', 'done', { marks: own('beta', 'alpha') }),
    row('a-3', 'closed', { marks: own('gone') }),
    row('a-4', 'open', { marks: [{ tag: 'inherited', source: 'initiative' as const }] }),
  ];

  it('counts the rows that are not closed and carry an own tag', () => {
    expect(actionCount('removeTag', rows)).toBe(2);
  });

  it('offers each own tag of the ticked rows once, sorted, a closed row\'s own tag included, and no inherited tag', () => {
    expect(removableTags(rows)).toEqual(['alpha', 'beta', 'gone', 'zed']);
  });

  it('offers the own tags of a selection of closed rows only, though the count is zero', () => {
    const closedOnly = [row('c-1', 'closed', { marks: own('old') }), row('c-2', 'closed', { marks: own('old', 'aged') })];
    expect(actionCount('removeTag', closedOnly)).toBe(0);
    expect(removableTags(closedOnly)).toEqual(['aged', 'old']);
  });

  it('offers nothing when no ticked row carries an own tag', () => {
    expect(removableTags([plain, row('c-3', 'closed', { marks: [{ tag: 'team', source: 'initiative' as const }] })])).toEqual([]);
    expect(removableTags([])).toEqual([]);
  });
});

describe('the lease lines', () => {
  it('one line per lease reads `ends lease L<n> of <holder>: <intent>`', () => {
    expect(leaseLine(lease('L12', 'dana', 'fix the build'))).toBe('ends lease L12 of dana: fix the build');
  });

  it('lists a row with live leases under its ref and title, one line each, whoever holds them', () => {
    const two = row('aa-9', 'open', { leases: [lease('L3', 'alice', 'one'), lease('L4', 'bob', 'two')] });
    expect(closeLeaseLines([open, two])).toEqual([
      { ref: 'aa-9', title: 'Title of aa-9', lines: ['ends lease L3 of alice: one', 'ends lease L4 of bob: two'] },
    ]);
  });

  it('the lease lines of a Close over the six are those of the leased rows it closes', () => {
    expect(closeLeaseLines(planSimple('close', six).change)).toEqual([
      { ref: 'aa-2', title: 'Title of aa-2', lines: ['ends lease L3 of alice: work'] },
      { ref: 'aa-4', title: 'Title of aa-4', lines: ['ends lease L5 of bob: work'] },
    ]);
  });

  it('shows no line for rows without a live lease, and keeps the order of the rows that have one', () => {
    const later = row('aa-10', 'open', { leases: [lease('L8', 'cy')] });
    expect(closeLeaseLines([done, openLeased, open, later]).map((l) => l.ref)).toEqual(['aa-2', 'aa-10']);
    expect(closeLeaseLines([open, done])).toEqual([]);
    expect(closeLeaseLines([])).toEqual([]);
  });
});

describe('the visible order', () => {
  const ref = (r: string) => ({ ref: r });
  const needs = (...refs: string[]) => ({ items: refs.map((r) => ({ ref: r })) as never });

  it('is the section as drawn, then the table as sorted', () => {
    expect(visibleOrder(needs('n-2', 'n-1'), [ref('t-9'), ref('t-1')])).toEqual(['n-2', 'n-1', 't-9', 't-1']);
  });

  it('with a section and an empty table is the section', () => {
    expect(visibleOrder(needs('n-1', 'n-2'), [])).toEqual(['n-1', 'n-2']);
  });

  it('with a table and no section is the table', () => {
    expect(visibleOrder(needs(), [ref('t-2'), ref('t-1')])).toEqual(['t-2', 't-1']);
  });

  it('with nothing drawn is empty', () => {
    expect(visibleOrder(needs(), [])).toEqual([]);
  });

  it('lists a task both reads hold once, where the section has it', () => {
    expect(visibleOrder(needs('n-1', 'x-1'), [ref('t-1'), ref('x-1'), ref('t-2')])).toEqual(['n-1', 'x-1', 't-1', 't-2']);
  });

  it('with the section at its 200-task cap, the tasks past it follow in the table and the +K more line adds no key', async () => {
    const all = Array.from({ length: 203 }, (_, n) => ({ id: `id${n}`, ref: `aa-${n + 1}`, attention: [{ reason: 'done' }], updated_at: '2026-01-01T00:00:00Z' }));
    const read: PageReader = async (query) => {
      const limit = Number(query.get('limit'));
      const after = query.get('after');
      const from = after === null ? 0 : Number(after);
      const items = all.slice(from, from + limit);
      return { items, ...(from + limit < all.length ? { next_after: String(from + limit) } : {}) } as never;
    };
    const section = await readNeeds(read, new URLSearchParams());
    expect(section.items).toHaveLength(200);
    expect(section.more).toBe(3);
    const table = withoutNeeds(all as never as { id: string; ref: string }[], section);
    expect(table).toHaveLength(3);
    const order = visibleOrder(section, table);
    expect(order).toHaveLength(203);
    expect(order.slice(0, 200)).toEqual(section.items.map((t) => t.ref));
    expect(order.slice(200)).toEqual(table.map((t) => t.ref));
    expect(new Set(order).size).toBe(203);
  });
});

describe('the bulk-disabled flag', () => {
  // A side that answers the filters, one whose read is out (a filter change), and one whose filter read failed.
  const settled: SideRead = { answersFilter: true, loading: false };
  const reading: SideRead = { answersFilter: false, loading: true };
  const failedRead: SideRead = { answersFilter: false, loading: false };

  it('is off when the section and the table answer the filters', () => {
    expect(tasksBulkDisabled(settled, settled)).toBe(false);
  });

  it('is on while the table read is pending', () => {
    expect(tasksBulkDisabled(reading, settled)).toBe(true);
  });

  it('is on while the section read is pending', () => {
    expect(tasksBulkDisabled(settled, reading)).toBe(true);
  });

  it('is on after the table read failed, and after the section read failed', () => {
    expect(tasksBulkDisabled(failedRead, settled)).toBe(true);
    expect(tasksBulkDisabled(settled, failedRead)).toBe(true);
  });

  it('is on when one side is pending and the other failed, and when both are', () => {
    expect(tasksBulkDisabled(reading, failedRead)).toBe(true);
    expect(tasksBulkDisabled(failedRead, reading)).toBe(true);
    expect(tasksBulkDisabled(reading, reading)).toBe(true);
  });

  it('is on while a loading read is out even if the side already answers the filters', () => {
    expect(tasksBulkDisabled({ answersFilter: true, loading: true }, settled)).toBe(true);
    expect(tasksBulkDisabled(settled, { answersFilter: true, loading: true })).toBe(true);
  });
});

describe('nextShown', () => {
  const t = (ref: string) => ({ ref });
  const needsOf = (...refs: string[]): NeedsAttention => ({ items: refs.map((ref) => ({ ref }) as never), more: 0 });
  const old = { tasks: [t('a-1'), t('a-2')], needs: needsOf('n-1') };
  const answers = { answersFilter: true, loading: false };
  const unanswered = { answersFilter: false, loading: false };

  it('publishes the new rows only when both sides answer the filters', () => {
    const tasks = [t('b-1')];
    const needs = needsOf('b-2');
    expect(nextShown(old, { ...answers, tasks }, { ...answers, needs })).toEqual({ tasks, needs });
  });

  it('keeps the last complete rows while the table side is out or failed, even when its rows are empty', () => {
    expect(nextShown(old, { ...unanswered, tasks: [] }, { ...answers, needs: needsOf('b-2') })).toBe(old);
  });

  it('keeps the last complete rows while the section side is out or failed, even when its rows are empty', () => {
    expect(nextShown(old, { ...answers, tasks: [t('b-1')] }, { ...unanswered, needs: needsOf() })).toBe(old);
  });

  it('keeps the last complete rows while neither side answers', () => {
    expect(nextShown(old, { ...unanswered, tasks: [] }, { ...unanswered, needs: needsOf() })).toBe(old);
  });

  it('has nothing before the first complete read, and publishes it when both sides land', () => {
    expect(nextShown(undefined, { ...unanswered, tasks: [t('b-1')] }, { ...answers, needs: needsOf() })).toBeUndefined();
    expect(nextShown(undefined, { ...answers, tasks: [t('b-1')] }, { ...answers, needs: needsOf() })).toEqual({ tasks: [t('b-1')], needs: needsOf() });
  });

  it('returns the same object when nothing changed', () => {
    expect(nextShown(old, { ...answers, tasks: old.tasks }, { ...answers, needs: old.needs })).toBe(old);
  });

  it('publishes a live refresh of one side under the filter shown as it lands', () => {
    const next = nextShown(old, { ...answers, tasks: [t('a-1')] }, { ...answers, needs: old.needs });
    expect(next).toEqual({ tasks: [t('a-1')], needs: old.needs });
  });
});

describe('drawnRows', () => {
  it('draws nothing before the first complete read, whichever side has landed', () => {
    expect(drawnRows(undefined)).toEqual({ tasks: [], needs: { items: [], more: 0 }, complete: false });
  });

  it('draws the published rows as a complete read', () => {
    const published = { tasks: [{ ref: 'a-1' }], needs: { items: [], more: 2 } };
    expect(drawnRows(published)).toEqual({ ...published, complete: true });
    expect(drawnRows(published).tasks).toBe(published.tasks);
    expect(drawnRows(published).needs).toBe(published.needs);
  });

  it('draws nothing when one side landed rows before the first complete read', () => {
    const answers = { answersFilter: true, loading: false };
    const section = { answersFilter: false, loading: true, needs: { items: [], more: 0 } };
    expect(drawnRows(nextShown(undefined, { ...answers, tasks: [{ ref: 'a-1' }] }, section)).tasks).toEqual([]);
    const needs = { items: [{ ref: 'n-1' }] as never, more: 0 };
    expect(drawnRows(nextShown(undefined, { answersFilter: false, loading: false, tasks: [] }, { ...answers, needs })).needs.items).toEqual([]);
  });
});

describe('shownEmpty', () => {
  const settled = { answersFilter: true, loading: false };
  const table = { ...settled, error: undefined };
  const complete = { complete: true };

  it('says so of a complete read with no row', () => {
    expect(shownEmpty(complete, table, settled, 0)).toBe(true);
  });

  it('says nothing before the first complete read', () => {
    expect(shownEmpty({ complete: false }, table, settled, 0)).toBe(false);
  });

  it('says nothing while rows are drawn', () => {
    expect(shownEmpty(complete, table, settled, 1)).toBe(false);
  });

  it('says nothing while either side has a read out', () => {
    expect(shownEmpty(complete, { ...table, loading: true }, settled, 0)).toBe(false);
    expect(shownEmpty(complete, table, { ...settled, loading: true }, 0)).toBe(false);
  });

  it('says nothing when the table read failed', () => {
    expect(shownEmpty(complete, { ...table, error: 'read refused' }, settled, 0)).toBe(false);
  });
});

describe('selectLabel', () => {
  it('names the checkbox by the ref and the title', () => {
    expect(selectLabel({ ref: 'board-3', title: 'Fix the build' })).toBe('Select board-3 Fix the build');
  });
});
