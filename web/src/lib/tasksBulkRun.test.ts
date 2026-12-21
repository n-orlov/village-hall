import { describe, expect, it } from 'vitest';
import { BatchRunner } from './batch';
import { Selection } from './selection';
import type { BulkRow, TasksAction } from './tasksBulk';
import {
  confirmBody,
  confirmButton,
  confirmHeading,
  confirmItems,
  confirmLeaseLines,
  confirmPlan,
  confirmStep,
  isTagAction,
  openTasksConfirm,
  progressVerb,
  tagOffers,
  summaryVerb,
  tagMessage,
  withTagText,
  withTasksResolution,
  type TasksWriter,
} from './tasksBulkRun';

type Lease = BulkRow['live_leases'][number];
const lease = (ref: string, actor: string, intent: string): Lease => ({ ref, actor, intent }) as Lease;
const own = (...tags: string[]) => tags.map((tag) => ({ tag, source: 'task' as const }));
const row = (ref: string, status: string, tags: string[] = [], leases: Lease[] = []): BulkRow =>
  ({ ref, title: `Title ${ref}`, status, tag_marks: own(...tags), live_leases: leases }) as BulkRow;

function recorder() {
  const calls: string[] = [];
  const api: TasksWriter = {
    close: async (ref, resolution) => void calls.push(`close ${ref} ${resolution}`),
    done: async (ref) => void calls.push(`done ${ref}`),
    reopen: async (ref) => void calls.push(`reopen ${ref}`),
    addTag: async (ref, tag) => void calls.push(`add ${ref} ${tag}`),
    removeTag: async (ref, tag) => void calls.push(`remove ${ref} ${tag}`),
  };
  return { calls, api };
}

describe('the confirm is frozen when it opens', () => {
  it('copies the rows, so a later change to the drawn row does not reach it', () => {
    const drawn = row('a-1', 'open', ['x'], [lease('L1', 'bob', 'build')]);
    const confirm = openTasksConfirm('close', [drawn]);
    drawn.title = 'changed';
    drawn.status = 'done';
    (drawn.live_leases as Lease[]).length = 0;
    expect(confirm.rows[0].title).toBe('Title a-1');
    expect(confirm.rows[0].status).toBe('open');
    expect(confirm.rows[0].live_leases).toHaveLength(1);
    expect(Object.isFrozen(confirm.rows)).toBe(true);
    expect(Object.isFrozen(confirm.rows[0])).toBe(true);
    expect(Object.isFrozen(confirm.rows[0].live_leases)).toBe(true);
    expect(Object.isFrozen(confirm.rows[0].tag_marks)).toBe(true);
  });

  it('starts with completed and an empty tag field, and the changes keep the rows', () => {
    const confirm = openTasksConfirm('close', [row('a-1', 'open')]);
    expect(confirm.resolution).toBe('completed');
    expect(confirm.tagText).toBe('');
    const dropped = withTasksResolution(confirm, 'dropped');
    expect(dropped.resolution).toBe('dropped');
    expect(dropped.rows).toBe(confirm.rows);
    const typed = withTagText(confirm, 'urgent');
    expect(typed.tagText).toBe('urgent');
    expect(typed.rows).toBe(confirm.rows);
  });
});

describe('isTagAction', () => {
  it('is true for the two tag actions only', () => {
    expect(['close', 'done', 'reopen', 'addTag', 'removeTag'].map((a) => isTagAction(a as TasksAction))).toEqual([false, false, false, true, true]);
  });
});

describe('the plan of a confirm', () => {
  it('splits a Close by status: a closed row is skipped as already closed', () => {
    const plan = confirmPlan(openTasksConfirm('close', [row('a-1', 'open'), row('a-2', 'closed'), row('a-3', 'done')]));
    expect(plan.kind).toBe('ready');
    if (plan.kind !== 'ready') return;
    expect(plan.plan.change.map((r) => r.ref)).toEqual(['a-1', 'a-3']);
    expect(plan.plan.skipped).toEqual([{ ref: 'a-2', title: 'Title a-2', reason: 'already closed' }]);
    expect(plan.tag).toBeUndefined();
  });

  it('skips a leased open row of Mark done with the holders', () => {
    const plan = confirmPlan(openTasksConfirm('done', [row('a-1', 'open', [], [lease('L3', 'alice', 'x')]), row('a-2', 'open')]));
    expect(plan.kind === 'ready' && plan.plan.skipped).toEqual([{ ref: 'a-1', title: 'Title a-1', reason: 'held by alice (L3)' }]);
    expect(plan.kind === 'ready' && plan.plan.change.map((r) => r.ref)).toEqual(['a-2']);
  });

  it('plans Add tag with the tag typed, normalised, and skips a row that has it', () => {
    const confirm = withTagText(openTasksConfirm('addTag', [row('a-1', 'open'), row('a-2', 'open', ['urgent']), row('a-3', 'open')]), '  Urgent ');
    const plan = confirmPlan(confirm);
    expect(plan.kind === 'ready' && plan.tag).toBe('urgent');
    expect(plan.kind === 'ready' && plan.plan.change.map((r) => r.ref)).toEqual(['a-1', 'a-3']);
    expect(plan.kind === 'ready' && plan.plan.skipped).toEqual([{ ref: 'a-2', title: 'Title a-2', reason: 'already has tag urgent' }]);
  });

  it('plans Remove tag over the rows that carry the tag as their own', () => {
    const confirm = withTagText(openTasksConfirm('removeTag', [row('a-1', 'open', ['x']), row('a-2', 'open', ['y'])]), 'x');
    const plan = confirmPlan(confirm);
    expect(plan.kind === 'ready' && plan.plan.change.map((r) => r.ref)).toEqual(['a-1']);
    expect(plan.kind === 'ready' && plan.plan.skipped).toEqual([{ ref: 'a-2', title: 'Title a-2', reason: 'no own tag x' }]);
  });

  it('is invalid for a tag the grammar refuses, and sends no item', () => {
    const confirm = withTagText(openTasksConfirm('addTag', [row('a-1', 'open')]), 'Bad Tag!');
    const plan = confirmPlan(confirm);
    expect(plan.kind).toBe('invalid');
    expect(confirmItems(confirm)).toEqual([]);
  });

  it('is invalid with an empty field: Add tag asks for a tag, Remove tag for one to remove', () => {
    const add = confirmPlan(openTasksConfirm('addTag', [row('a-1', 'open')]));
    const remove = confirmPlan(openTasksConfirm('removeTag', [row('a-1', 'open', ['x'])]));
    expect(add).toEqual({ kind: 'invalid', message: 'Type a tag to add.' });
    expect(remove).toEqual({ kind: 'invalid', message: 'Choose a tag to remove.' });
  });
});

describe('the lease lines of a Close', () => {
  const rows = [row('a-1', 'open', [], [lease('L1', 'bob', 'build'), lease('L2', 'cy', 'test')]), row('a-2', 'open'), row('a-3', 'closed', [], [lease('L9', 'dee', 'gone')])];

  it('lists every leased row it closes, one line per lease, and not a row it skips', () => {
    expect(confirmLeaseLines(openTasksConfirm('close', rows))).toEqual([
      { ref: 'a-1', title: 'Title a-1', lines: ['ends lease L1 of bob: build', 'ends lease L2 of cy: test'] },
    ]);
  });

  it('shows none for the other actions', () => {
    expect(confirmLeaseLines(openTasksConfirm('done', rows))).toEqual([]);
    expect(confirmLeaseLines(openTasksConfirm('reopen', rows))).toEqual([]);
  });

  it('shows none while a tag action has no tag', () => {
    expect(confirmLeaseLines(openTasksConfirm('addTag', rows))).toEqual([]);
  });
});

describe('the tag message', () => {
  const empty = openTasksConfirm('addTag', [row('a-1', 'open')]);

  it('is silent for an empty field until the confirm was tried', () => {
    expect(tagMessage(empty, false)).toBe('');
    expect(tagMessage(empty, true)).toBe('Type a tag to add.');
  });

  it('shows the refusal as soon as something is typed', () => {
    expect(tagMessage(withTagText(empty, 'No Good'), false)).toContain('lowercase letters');
  });

  it('is silent for a tag that passes, and for a field of blanks until tried', () => {
    expect(tagMessage(withTagText(empty, 'fine'), true)).toBe('');
    expect(tagMessage(withTagText(empty, '   '), false)).toBe('');
  });

  it('is silent for the actions without a tag', () => {
    expect(tagMessage(openTasksConfirm('close', [row('a-1', 'open')]), true)).toBe('');
  });
});

describe('the batch of a confirm', () => {
  it('has one item per ticked row in order, a skipped row carrying its reason', () => {
    const confirm = openTasksConfirm('reopen', [row('a-1', 'done'), row('a-2', 'open'), row('a-3', 'closed')]);
    expect(confirmItems(confirm)).toEqual([
      { key: 'a-1', ref: 'a-1', skip: undefined },
      { key: 'a-2', ref: 'a-2', skip: 'already open' },
      { key: 'a-3', ref: 'a-3', skip: undefined },
    ]);
  });

  it('sends Close with the resolution, in order, and nothing for a skipped row', async () => {
    const { calls, api } = recorder();
    const confirm = withTasksResolution(openTasksConfirm('close', [row('a-1', 'open'), row('a-2', 'closed'), row('a-3', 'done')]), 'dropped');
    const selection = new Selection();
    selection.setVisible(['a-1', 'a-2', 'a-3']);
    selection.selectAll();
    const result = await new BatchRunner().run(confirmItems(confirm), confirmStep(api, confirm), { selection, verb: summaryVerb('close') });
    expect(calls).toEqual(['close a-1 dropped', 'close a-3 dropped']);
    expect(result?.summary).toBe('Closed 2, 1 skipped');
    expect(selection.keys).toEqual(['a-2']);
    expect(selection.reason('a-2')).toBe('already closed');
  });

  it('sends Mark done and Reopen without a body', async () => {
    const { calls, api } = recorder();
    const selection = new Selection();
    const done = openTasksConfirm('done', [row('a-1', 'open')]);
    await new BatchRunner().run(confirmItems(done), confirmStep(api, done), { selection, verb: 'x' });
    const reopen = openTasksConfirm('reopen', [row('a-2', 'closed')]);
    await new BatchRunner().run(confirmItems(reopen), confirmStep(api, reopen), { selection, verb: 'x' });
    expect(calls).toEqual(['done a-1', 'reopen a-2']);
  });

  it('sends Add tag to two of three rows with the normalised tag, and Remove tag the same way', async () => {
    const { calls, api } = recorder();
    const selection = new Selection();
    selection.setVisible(['a-1', 'a-2', 'a-3']);
    const add = withTagText(openTasksConfirm('addTag', [row('a-1', 'open'), row('a-2', 'open', ['Fresh'.toLowerCase()]), row('a-3', 'open')]), ' Fresh ');
    const result = await new BatchRunner().run(confirmItems(add), confirmStep(api, add), { selection, verb: summaryVerb('addTag') });
    expect(calls).toEqual(['add a-1 fresh', 'add a-3 fresh']);
    expect(result?.summary).toBe('Tagged 2, 1 skipped');
    const remove = withTagText(openTasksConfirm('removeTag', [row('a-1', 'open', ['fresh'])]), 'FRESH');
    await new BatchRunner().run(confirmItems(remove), confirmStep(api, remove), { selection, verb: 'x' });
    expect(calls[2]).toBe('remove a-1 fresh');
  });
});

describe('the words', () => {
  const actions: TasksAction[] = ['close', 'done', 'reopen', 'addTag', 'removeTag'];

  it('names the summary and progress verbs', () => {
    expect(actions.map(summaryVerb)).toEqual(['Closed', 'Marked done', 'Reopened', 'Tagged', 'Untagged']);
    expect(actions.map(progressVerb)).toEqual(['Closing', 'Marking done', 'Reopening', 'Tagging', 'Untagging']);
  });

  it('heads each confirm with the number of tasks, one task in the singular', () => {
    const three = [row('a-1', 'open'), row('a-2', 'open'), row('a-3', 'open')];
    expect(actions.map((a) => confirmHeading(openTasksConfirm(a, three)))).toEqual([
      'Close 3 tasks',
      'Mark 3 tasks done',
      'Reopen 3 tasks?',
      'Add a tag to 3 tasks',
      'Remove a tag from 3 tasks',
    ]);
    expect(confirmHeading(openTasksConfirm('close', [three[0]]))).toBe('Close 1 task');
  });

  it('labels the button with the rows it changes: none for a tag the grammar refuses', () => {
    const rows = [row('a-1', 'open'), row('a-2', 'closed'), row('a-3', 'done')];
    expect(confirmButton(openTasksConfirm('close', rows))).toBe('Close 2');
    expect(confirmButton(openTasksConfirm('done', rows))).toBe('Mark done 1');
    expect(confirmButton(openTasksConfirm('reopen', rows))).toBe('Reopen 2');
    expect(confirmButton(withTagText(openTasksConfirm('addTag', rows), 'ok'))).toBe('Add tag 2');
    expect(confirmButton(withTagText(openTasksConfirm('removeTag', [row('a-1', 'open', ['ok'])]), 'ok'))).toBe('Remove tag 1');
    expect(confirmButton(withTagText(openTasksConfirm('addTag', rows), 'No!'))).toBe('Add tag 0');
  });

  it('says in a sentence what each action does', () => {
    expect(new Set(actions.map(confirmBody)).size).toBe(5);
    expect(confirmBody('close')).toContain('resolution');
    expect(confirmBody('done')).toContain('live lease');
  });
});

describe('the tags the field offers', () => {
  const rows = [row('a-1', 'open', ['b', 'a']), row('a-2', 'closed', ['c']), row('a-3', 'open', ['a'])];

  it('offers Remove tag the own tags of every listed row, each once, sorted', () => {
    expect(tagOffers(openTasksConfirm('removeTag', rows), ['zzz'])).toEqual(['a', 'b', 'c']);
  });

  it('offers Add tag the tags in use, each once, sorted', () => {
    expect(tagOffers(openTasksConfirm('addTag', rows), ['y', 'x', 'y'])).toEqual(['x', 'y']);
  });

  it('offers nothing to the actions without a tag', () => {
    expect(tagOffers(openTasksConfirm('close', rows), ['x'])).toEqual([]);
  });
});
