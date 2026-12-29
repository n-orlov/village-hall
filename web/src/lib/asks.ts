// The presentation of asks on the task page and the initiative page (PRD R10, SPEC 11): open asks first, then the
// answered and the withdrawn; each with its mode, whether it blocks, and for an answered one who answered and how.
import type { components } from './api/schema';

export type Ask = components['schemas']['Ask'];
export type AskState = Ask['state'];

/** The states in display order: open first, then answered, then withdrawn. */
export const ASK_STATE_ORDER: readonly AskState[] = ['open', 'answered', 'withdrawn'];

const STATE_LABELS: Record<AskState, string> = { open: 'Open', answered: 'Answered', withdrawn: 'Withdrawn' };

const MODE_LABELS: Record<Ask['mode'], string> = {
  stop: 'stop: the asker stops until answered',
  poll: 'poll: the asker polls for the answer',
};

const CHANNEL_LABELS: Record<NonNullable<Ask['channel']>, string> = {
  ui: 'in the UI',
  api: 'through the API',
  relay: 'relayed',
};

/** The label of a state. */
export function stateLabel(state: AskState): string {
  return STATE_LABELS[state];
}

/** What a mode means for the asker. */
export function modeLabel(mode: Ask['mode']): string {
  return MODE_LABELS[mode];
}

/** The label of a blocking ask, saying what it holds up; empty for a non-blocking ask. */
export function blockingLabel(ask: Pick<Ask, 'blocking' | 'state'>): string {
  if (!ask.blocking) return '';
  return ask.state === 'open' ? 'blocks its task' : 'blocked its task';
}

/** The asks with the open ones first, then the answered, then the withdrawn; within a state the order given is kept. */
export function orderAsks(asks: readonly Ask[]): Ask[] {
  const rank = (a: Ask): number => ASK_STATE_ORDER.indexOf(a.state);
  return asks.map((ask, i) => ({ ask, i })).sort((a, b) => rank(a.ask) - rank(b.ask) || a.i - b.i).map((e) => e.ask);
}

/** The open asks, in the order given (the initiative page shows only these). */
export function openAsks(asks: readonly Ask[]): Ask[] {
  return asks.filter((a) => a.state === 'open');
}

/** Who answered an ask and how: "answered by alice in the UI", "answered by ralph relayed (on behalf of bob)"; empty until answered. */
export function answeredLine(ask: Ask): string {
  if (ask.state !== 'answered') return '';
  const who = ask.answered_by === undefined ? '' : ` by ${ask.answered_by}`;
  const how = ask.channel === undefined ? '' : ` ${CHANNEL_LABELS[ask.channel]}`;
  const behalf = ask.on_behalf_of === undefined ? '' : ` (on behalf of ${ask.on_behalf_of})`;
  return `answered${who}${how}${behalf}`;
}

/** Why an ask was withdrawn: "withdrawn: the reason"; empty for an ask that was not withdrawn. */
export function withdrawnLine(ask: Ask): string {
  if (ask.state !== 'withdrawn') return '';
  const reason = (ask.withdraw_reason ?? '').trim();
  return reason === '' ? 'withdrawn' : `withdrawn: ${reason}`;
}

/** The one line that tells how an ask ended or stands: the answered line, the withdrawn line, or who is waiting. */
export function stateLine(ask: Ask): string {
  if (ask.state === 'answered') return answeredLine(ask);
  if (ask.state === 'withdrawn') return withdrawnLine(ask);
  return ask.mode === 'poll' ? (ask.asker_waiting ? 'asker waiting' : 'asker not waiting') : 'asker stopped';
}

/** Whether the Answer and Withdraw actions apply: only an open ask takes them. */
export function canAct(ask: Pick<Ask, 'state'>): boolean {
  return ask.state === 'open';
}

/** The reason a task is blocked by its open blocking asks: "blocked by A3: Which database?", one per ask; empty for none. */
export function blockedReasons(asks: readonly Ask[]): string[] {
  return asks.filter((a) => a.state === 'open' && a.blocking).map((a) => `blocked by ${a.ref}: ${a.question}`);
}

/** The most an answer may hold, and the most a withdrawal's reason may hold. */
export const ANSWER_LIMIT = 20000;
export const REASON_LIMIT = 200;

export type AskChoice = components['schemas']['AskChoice'];

/** What the Answer dialog sends: the labels of the options picked, and the note. */
export interface AskReply {
  picks: string[];
  note: string;
}

/** The options as the Answer dialog lists them: the recommended ones first, otherwise in the asker's order. */
export function orderChoices(choices: readonly AskChoice[]): AskChoice[] {
  return [...choices].sort((a, b) => Number(b.recommended) - Number(a.recommended));
}

/** The picks the Answer dialog opens with: the recommended options, at most one of them on a single choice. */
export function recommendedPicks(choices: readonly AskChoice[], multi: boolean): string[] {
  const labels = choices.filter((c) => c.recommended).map((c) => c.label);
  return multi ? labels : labels.slice(0, 1);
}

/**
 * The picks after a click on an option: a picked one is cleared (a radio too); another one is added on a `multi` ask
 * and takes the place of the pick on a single choice.
 */
export function togglePick(picks: readonly string[], label: string, multi: boolean): string[] {
  if (picks.includes(label)) return picks.filter((p) => p !== label);
  return multi ? [...picks, label] : [label];
}

const ARROW_STEPS: Partial<Record<string, number>> = { ArrowUp: -1, ArrowLeft: -1, ArrowDown: 1, ArrowRight: 1 };

/** The card an arrow key moves to from card `index` of `count`, going round at both ends. Undefined for another key. */
export function arrowTarget(key: string, index: number, count: number): number | undefined {
  const step = ARROW_STEPS[key];
  return step === undefined ? undefined : (index + step + count) % count;
}

/**
 * Whether closing the Answer dialog would lose something: a note, or picks that are not the ones it opened with. The
 * pre-selection alone is not a change, blanks are no note, and the order of the picks does not count.
 */
export function draftChanged({ picks, note }: AskReply, preselected: readonly string[]): boolean {
  return note.trim() !== '' || picks.length !== preselected.length || picks.some((p) => !preselected.includes(p));
}

/** What the text field is: a note beside a pick, else the answer itself. */
export function noteLabel(picks: readonly string[]): string {
  return picks.length > 0 ? 'Note (optional)' : 'Answer';
}

/** Why a reply cannot be sent: neither a pick nor a note after trimming, or a note over the API's limit. Undefined when it can. */
export function answerProblem({ picks, note }: AskReply): string | undefined {
  const length = [...note.trim()].length;
  if (length > ANSWER_LIMIT) return `An answer is at most ${ANSWER_LIMIT} characters; this one has ${length}.`;
  return length === 0 && picks.length === 0 ? 'Write an answer or pick one of the options.' : undefined;
}

/** The body that answers an ask: the picks and the trimmed note. */
export function replyBody({ picks, note }: AskReply): AskReply {
  return { picks: [...picks], note: note.trim() };
}

/** Why a withdrawal's reason cannot be sent (it may be empty). */
export function reasonProblem(text: string): string | undefined {
  const length = [...text.trim()].length;
  return length > REASON_LIMIT ? `A reason is at most ${REASON_LIMIT} characters; this one has ${length}.` : undefined;
}
