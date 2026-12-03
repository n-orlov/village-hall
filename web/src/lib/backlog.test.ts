import { describe, expect, it } from 'vitest';
import { chipOf, groupByInitiative } from './backlog';
import type { TaskListItem } from './initiatives';

function task(ref: string, extra: Partial<TaskListItem> = {}): TaskListItem {
  const initiative = ref.slice(0, ref.lastIndexOf('-'));
  return {
    id: ref,
    ref,
    initiative,
    seq: 1,
    backlog_rank: 1024,
    title: ref,
    kind: 'work',
    status: 'open',
    live_leases: [],
    attention: [],
    ...extra,
  } as TaskListItem;
}

describe('the groups of a backlog', () => {
  it('follow the server order across two initiatives, each holding its tasks in list order', () => {
    const groups = groupByInitiative([task('bb-1'), task('aa-1'), task('bb-2'), task('aa-2'), task('bb-3')]);
    expect(groups.map((group) => group.initiative)).toEqual(['bb', 'aa']);
    expect(groups[0]!.tasks.map((t) => t.ref)).toEqual(['bb-1', 'bb-2', 'bb-3']);
    expect(groups[1]!.tasks.map((t) => t.ref)).toEqual(['aa-1', 'aa-2']);
  });

  it('are none for no tasks, so an initiative without a task is not drawn', () => {
    expect(groupByInitiative([])).toEqual([]);
    expect(groupByInitiative([task('aa-1')]).map((group) => group.initiative)).toEqual(['aa']);
  });
});

describe('the chip of a tile', () => {
  it('is none for a ready task', () => {
    expect(chipOf(task('aa-1', { ready: true, active: false, blocked: false }))).toBeUndefined();
  });

  it('is active for a live lease alone', () => {
    expect(chipOf(task('aa-1', { active: true }))).toBe('active');
  });

  it('is asking for an open ask alone', () => {
    expect(chipOf(task('aa-1', { attention: [{ reason: 'asking' }] }))).toBe('asking');
  });

  it('is stranded for an unacknowledged expired lease alone', () => {
    expect(chipOf(task('aa-1', { attention: [{ reason: 'stranded' }] }))).toBe('stranded');
  });

  it('is blocked for an open dependency alone', () => {
    expect(chipOf(task('aa-1', { blocked: true }))).toBe('blocked');
  });

  it('is watch for a watch task', () => {
    expect(chipOf(task('aa-1', { kind: 'watch' }))).toBe('watch');
    expect(chipOf(task('aa-1', { kind: 'watch', active: true, blocked: true }))).toBe('watch');
  });

  it('is none for a done reason alone, which is not a reason to be not ready', () => {
    expect(chipOf(task('aa-1', { attention: [{ reason: 'done' }] }))).toBeUndefined();
  });

  it('puts active before asking before stranded before blocked', () => {
    const asking = { reason: 'asking' as const };
    const stranded = { reason: 'stranded' as const };
    expect(chipOf(task('aa-1', { active: true, attention: [asking], blocked: true }))).toBe('active');
    expect(chipOf(task('aa-1', { attention: [asking], blocked: true }))).toBe('asking');
    expect(chipOf(task('aa-1', { attention: [stranded, asking], blocked: true }))).toBe('asking');
    expect(chipOf(task('aa-1', { attention: [stranded], blocked: true }))).toBe('stranded');
  });
});
