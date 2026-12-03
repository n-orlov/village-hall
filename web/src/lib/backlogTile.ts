// What a Backlog tile says besides its title (PRD R5, SPEC 11): the hint under it and the `vh start` command its Copy button puts
// on the clipboard. Both are plain functions of the task, so the component only draws them.

import type { TagMark } from './chipFilter';

/** The longest hint a tile shows, in characters; a longer line ends in an ellipsis that counts toward it. */
export const HINT_MAX = 120;

// The Markdown a one-line hint drops, in the order it is removed: a link keeps its text, then the marks around a span, then the
// marks at the start of a line (heading, quote, list item, task box).
const LINK = /!?\[([^\]]*)\]\([^)]*\)/g;
const SPAN_MARKS = /(\*\*|__|~~|[*_`])/g;
const LINE_START = /^\s*(?:#{1,6}\s+|>\s?|[-+*]\s+(?:\[[ xX]\]\s+)?|\d+[.)]\s+)+/;
const FENCE = /^\s*(?:`{3,}|~{3,})/;

/** One description line as plain text: no heading, quote or list marker, no emphasis or code marks, a link as its text, single spaces. */
export function plainLine(line: string): string {
  if (FENCE.test(line)) return '';
  return line.replace(LINE_START, '').replace(LINK, '$1').replace(SPAN_MARKS, '').replace(/\s+/g, ' ').trim();
}

/** `text` cut to at most `max` characters (code points), the last one an ellipsis when it was cut. */
function cut(text: string, max: number): string {
  const chars = Array.from(text);
  return chars.length <= max ? text : `${chars.slice(0, max - 1).join('').trimEnd()}…`;
}

/** The hint of a task: its description's first line that has text once the Markdown is stripped, at most 120 characters; none (empty) for an empty description. */
export function tileHint(description: string | undefined): string {
  for (const line of (description ?? '').split(/\r\n|\r|\n/)) {
    const text = plainLine(line);
    if (text !== '') return cut(text, HINT_MAX);
  }
  return '';
}

/** The command Copy vh start copies: `vh start <ref> "<title>"`, the title's backslashes and double quotes escaped with a backslash. */
export function startCommand(ref: string, title: string): string {
  return `vh start ${ref} "${title.replace(/[\\"]/g, '\\$&')}"`;
}

/** The toast after a copy: the outcome in words, and when the clipboard refused, the command to copy by hand. */
export function startCopyToast(command: string, ok: boolean): string {
  return ok ? `Copied: ${command}` : `Copying failed. Copy it by hand: ${command}`;
}

/** The marks of the task's own tags: a tile shows those, and not its initiative's or the derived actor-kind tags. */
export function ownMarks(marks: readonly TagMark[] | undefined): TagMark[] {
  return (marks ?? []).filter((m) => m.source === 'task');
}
