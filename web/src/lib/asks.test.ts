import { describe, expect, it } from 'vitest';
import {
  arrowTarget,
  ANSWER_LIMIT,
  answerProblem,
  answeredLine,
  blockedReasons,
  blockingLabel,
  canAct,
  modeLabel,
  draftChanged,
  noteLabel,
  openAsks,
  orderAsks,
  orderChoices,
  recommendedPicks,
  replyBody,
  stateLabel,
  stateLine,
  togglePick,
  withdrawnLine,
  type Ask,
  type AskChoice,
} from './asks';

function ask(over: Partial<Ask>): Ask {
  return {
    id: 'id',
    ref: 'A1',
    asker: 'ralph',
    question: 'Which database?',
    details: '',
    options: [],
    choices: [],
    multi: false,
    mode: 'stop',
    blocking: false,
    state: 'open',
    created_at: '2026-01-01T00:00:00Z',
    asker_waiting: false,
    ...over,
  };
}

describe('an open ask', () => {
  it('is labelled open, can be acted on, and says the asker stopped', () => {
    const a = ask({});
    expect(stateLabel(a.state)).toBe('Open');
    expect(canAct(a)).toBe(true);
    expect(stateLine(a)).toBe('asker stopped');
    expect(answeredLine(a)).toBe('');
    expect(withdrawnLine(a)).toBe('');
  });

  it('says whether the polling asker is waiting', () => {
    expect(stateLine(ask({ mode: 'poll', asker_waiting: true }))).toBe('asker waiting');
    expect(stateLine(ask({ mode: 'poll', asker_waiting: false }))).toBe('asker not waiting');
  });

  it('says it blocks its task only when it is blocking', () => {
    expect(blockingLabel(ask({ blocking: true }))).toBe('blocks its task');
    expect(blockingLabel(ask({ blocking: false }))).toBe('');
  });

  it('names its mode', () => {
    expect(modeLabel('stop')).toContain('stop');
    expect(modeLabel('poll')).toContain('poll');
  });
});

describe('an answered ask', () => {
  const answered = ask({ state: 'answered', answer: 'Postgres', answered_by: 'alice', channel: 'ui' });

  it('says who answered and through which channel', () => {
    expect(stateLabel(answered.state)).toBe('Answered');
    expect(stateLine(answered)).toBe('answered by alice in the UI');
    expect(answeredLine({ ...answered, channel: 'api', answered_by: 'ralph' })).toBe('answered by ralph through the API');
  });

  it('names the person a relayed answer came from', () => {
    const relayed = { ...answered, channel: 'relay' as const, answered_by: 'ralph', on_behalf_of: 'bob' };
    expect(answeredLine(relayed)).toBe('answered by ralph relayed (on behalf of bob)');
  });

  it('copes with a missing answerer and channel', () => {
    expect(answeredLine(ask({ state: 'answered' }))).toBe('answered');
  });

  it('takes no action, and no longer blocks', () => {
    expect(canAct(answered)).toBe(false);
    expect(blockingLabel({ ...answered, blocking: true })).toBe('blocked its task');
  });
});

describe('a withdrawn ask', () => {
  it('says it was withdrawn, with the reason when there is one', () => {
    const withdrawn = ask({ state: 'withdrawn', withdraw_reason: 'solved it myself' });
    expect(stateLabel(withdrawn.state)).toBe('Withdrawn');
    expect(stateLine(withdrawn)).toBe('withdrawn: solved it myself');
    expect(withdrawnLine(ask({ state: 'withdrawn', withdraw_reason: '  ' }))).toBe('withdrawn');
    expect(withdrawnLine(ask({ state: 'withdrawn' }))).toBe('withdrawn');
    expect(canAct(withdrawn)).toBe(false);
  });
});

describe('ordering', () => {
  const list = [
    ask({ ref: 'A1', state: 'withdrawn' }),
    ask({ ref: 'A2', state: 'answered' }),
    ask({ ref: 'A3', state: 'open' }),
    ask({ ref: 'A4', state: 'answered' }),
    ask({ ref: 'A5', state: 'open' }),
  ];

  it('puts open first, then answered, then withdrawn, keeping the order within a state', () => {
    expect(orderAsks(list).map((a) => a.ref)).toEqual(['A3', 'A5', 'A2', 'A4', 'A1']);
  });

  it('does not change the list it is given', () => {
    orderAsks(list);
    expect(list[0]!.ref).toBe('A1');
  });

  it('keeps only the open asks for the initiative page', () => {
    expect(openAsks(list).map((a) => a.ref)).toEqual(['A3', 'A5']);
  });
});

describe('the reasons a task is blocked', () => {
  it('lists the open blocking asks only', () => {
    const list = [
      ask({ ref: 'A1', blocking: true, question: 'Which database?' }),
      ask({ ref: 'A2', blocking: false }),
      ask({ ref: 'A3', blocking: true, state: 'answered' }),
    ];
    expect(blockedReasons(list)).toEqual(['blocked by A1: Which database?']);
    expect(blockedReasons([])).toEqual([]);
  });
});

const choice = (label: string, recommended = false): AskChoice => ({ label, description: '', recommended });
const CHOICES = [choice('a'), choice('b', true), choice('c'), choice('d', true)];

describe('the options of the Answer dialog', () => {
  it("come with the recommended ones first and otherwise in the asker's order", () => {
    expect(orderChoices(CHOICES).map((c) => c.label)).toEqual(['b', 'd', 'a', 'c']);
    expect(CHOICES.map((c) => c.label)).toEqual(['a', 'b', 'c', 'd']);
    expect(orderChoices([choice('x'), choice('y')]).map((c) => c.label)).toEqual(['x', 'y']);
  });

  it('open with the recommended ones picked, one only on a single choice', () => {
    expect(recommendedPicks(CHOICES, true)).toEqual(['b', 'd']);
    expect(recommendedPicks(CHOICES, false)).toEqual(['b']);
    expect(recommendedPicks([choice('a')], false)).toEqual([]);
    expect(recommendedPicks([], true)).toEqual([]);
  });

  it('take one pick on a single choice, and clear the picked one on a second click', () => {
    expect(togglePick([], 'a', false)).toEqual(['a']);
    expect(togglePick(['a'], 'b', false)).toEqual(['b']);
    expect(togglePick(['b'], 'b', false)).toEqual([]);
  });

  it('add and remove picks on a multi ask', () => {
    expect(togglePick(['a'], 'b', true)).toEqual(['a', 'b']);
    expect(togglePick(['a', 'b'], 'a', true)).toEqual(['b']);
    expect(togglePick(['b'], 'b', true)).toEqual([]);
  });
});

describe('the arrow keys on the option cards', () => {
  it('move to the card before or after, going round at both ends', () => {
    for (const key of ['ArrowDown', 'ArrowRight']) {
      expect(arrowTarget(key, 0, 3)).toBe(1);
      expect(arrowTarget(key, 2, 3)).toBe(0);
    }
    for (const key of ['ArrowUp', 'ArrowLeft']) {
      expect(arrowTarget(key, 2, 3)).toBe(1);
      expect(arrowTarget(key, 0, 3)).toBe(2);
    }
    expect(arrowTarget('ArrowDown', 0, 1)).toBe(0);
  });

  it('leave every other key alone', () => {
    for (const key of [' ', 'Tab', 'Enter', 'Home', 'a']) expect(arrowTarget(key, 0, 3)).toBeUndefined();
  });
});

describe('the reply of the Answer dialog', () => {
  it('labels the text field as a note beside a pick, else as the answer', () => {
    expect(noteLabel(['a'])).toBe('Note (optional)');
    expect(noteLabel([])).toBe('Answer');
  });

  it('needs a pick or a note that is not blank', () => {
    expect(answerProblem({ picks: [], note: '' })).toBe('Write an answer or pick one of the options.');
    expect(answerProblem({ picks: [], note: ' \n\t ' })).toBe('Write an answer or pick one of the options.');
    expect(answerProblem({ picks: [], note: 'x' })).toBeUndefined();
    expect(answerProblem({ picks: ['a'], note: '' })).toBeUndefined();
    expect(answerProblem({ picks: ['a'], note: '   ' })).toBeUndefined();
  });

  it('holds the note to the limit, counted in characters once trimmed, with picks or without', () => {
    expect(answerProblem({ picks: [], note: ` ${'x'.repeat(ANSWER_LIMIT)} ` })).toBeUndefined();
    expect(answerProblem({ picks: ['a'], note: '😀'.repeat(ANSWER_LIMIT) })).toBeUndefined();
    expect(answerProblem({ picks: ['a'], note: 'x'.repeat(ANSWER_LIMIT + 1) })).toBe('An answer is at most 20000 characters; this one has 20001.');
  });

  it('is sent with its picks and the note trimmed', () => {
    const picks = ['a'];
    const body = replyBody({ picks, note: '  why  ' });
    expect(body).toEqual({ picks: ['a'], note: 'why' });
    expect(body.picks).not.toBe(picks);
    expect(replyBody({ picks: [], note: '   ' })).toEqual({ picks: [], note: '' });
  });
});

describe('the draft of the Answer dialog', () => {
  it('is unchanged as the dialog opens, pre-selection and all, and with a blank note', () => {
    expect(draftChanged({ picks: [], note: '' }, [])).toBe(false);
    expect(draftChanged({ picks: ['a'], note: '' }, ['a'])).toBe(false);
    expect(draftChanged({ picks: ['a', 'b'], note: ' \n\t ' }, ['a', 'b'])).toBe(false);
  });

  it('does not count the order of the picks', () => {
    expect(draftChanged({ picks: ['b', 'a'], note: '' }, ['a', 'b'])).toBe(false);
  });

  it('is changed by a pick added, cleared or moved', () => {
    expect(draftChanged({ picks: ['a'], note: '' }, [])).toBe(true);
    expect(draftChanged({ picks: [], note: '' }, ['a'])).toBe(true);
    expect(draftChanged({ picks: ['a', 'b'], note: '' }, ['a'])).toBe(true);
    expect(draftChanged({ picks: ['b'], note: '' }, ['a'])).toBe(true);
  });

  it('is changed by a note', () => {
    expect(draftChanged({ picks: ['a'], note: 'why' }, ['a'])).toBe(true);
  });
});
