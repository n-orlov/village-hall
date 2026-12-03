// What a Backlog tile says besides its title (PRD R5, SPEC 11): the hint under it and the `vh start` command its Copy button puts
// on the clipboard. Both are plain functions of the task, so the component only draws them.

import type { TagMark } from './chipFilter';

/** The longest hint a tile shows, in characters; a longer line ends in an ellipsis that counts toward it. */
export const HINT_MAX = 120;

// The Markdown a one-line hint drops, read the CommonMark way so that literal text is never lost: a fence line and a thematic
// break have no text; the block markers at the start of a line go (quote, list item, task box, then a heading's opening run of
// `#` and its closing run when a space precedes it); a code span keeps its content exactly as written; a link or image keeps its
// text and an autolink its address; emphasis marks go only where they pair up as emphasis (an underscore inside a word, as in
// snake_case, is a literal character); and a backslash escape leaves the character it escapes.
const FENCE = /^\s*(?:`{3,}|~{3,})/;
const BREAK = /^ {0,3}([-*_])(?:[ \t]*\1){2,}[ \t]*$/;
const CONTAINER = /^\s*(?:>\s?|[-+*]\s+(?:\[[ xX]\]\s+)?|\d+[.)]\s+)+/;
const HEADING_OPEN = /^\s*#{1,6}(?:\s+|$)/;
const HEADING_CLOSE = /(?:^|\s+)#+\s*$/;
const ESCAPED = /\\([!-/:-@[-`{-~])/g;
const BACKTICKS = /`+/g;
const LINK = /!?\[([^\]]*)\]\([^)]*\)/g;
const AUTOLINK = /<((?:https?:|mailto:)[^\s<>]*)>/gi;
// A pair of emphasis marks around text that neither starts nor ends with a space; `_` and `__` also need no letter or digit
// outside them, so they never pair up inside a word.
const EMPHASIS = [
  /\*\*(?=\S)(.+?)(?<=\S)\*\*/gu,
  /(?<![\p{L}\p{N}])__(?=\S)(.+?)(?<=\S)__(?![\p{L}\p{N}])/gu,
  /~~(?=\S)(.+?)(?<=\S)~~/gu,
  /\*(?=\S)(.+?)(?<=\S)\*/gu,
  /(?<![\p{L}\p{N}_])_(?=\S)(.+?)(?<=\S)_(?![\p{L}\p{N}_])/gu,
];
// Private-use characters stand in for an escaped character and a code span while the marks around them are read, so that
// neither can take part in a link or an emphasis pair.
const ESCAPE_BASE = 0xe000;
const SPAN_OPEN = '\ue100';
const SPAN_CLOSE = '\ue101';
const PLACEHOLDER = /\ue100(\d+)\ue101|[\ue000-\ue07f]/g;

/** The line without its block markers: quotes, list items and task boxes, then a heading's opening and closing `#` runs. */
function inlinePart(line: string): string {
  const rest = line.replace(CONTAINER, '');
  if (!HEADING_OPEN.test(rest)) return rest;
  return rest.replace(HEADING_OPEN, '').replace(HEADING_CLOSE, '');
}

/** A code span's content as CommonMark shows it: a backslash is literal inside it, and one space is trimmed from each end when both
 * ends have one and it is not all spaces. */
function spanContent(text: string): string {
  const literal = text.replace(/[\ue000-\ue07f]/g, (c) => `\\${String.fromCharCode(c.charCodeAt(0) - ESCAPE_BASE)}`);
  return /^ .*[^ ].* $/.test(literal) ? literal.slice(1, -1) : literal;
}

/** `text` with each code span replaced by a numbered placeholder whose content is kept in `spans`; an unmatched run of backticks stays. */
function holdSpans(text: string, spans: string[]): string {
  let out = '';
  let from = 0;
  for (const open of text.matchAll(BACKTICKS)) {
    const start = open.index;
    if (start < from) continue;
    const close = closingRun(text, start + open[0].length, open[0].length);
    if (close < 0) continue;
    spans.push(spanContent(text.slice(start + open[0].length, close)));
    out += `${text.slice(from, start)}${SPAN_OPEN}${spans.length - 1}${SPAN_CLOSE}`;
    from = close + open[0].length;
  }
  return out + text.slice(from);
}

/** The index of the next run of exactly `length` backticks at or after `from`, or -1. */
function closingRun(text: string, from: number, length: number): number {
  const runs = /`+/g; // its own, because exec moves a global regex's lastIndex
  runs.lastIndex = from;
  for (let m = runs.exec(text); m !== null; m = runs.exec(text)) {
    if (m[0].length === length) return m.index;
  }
  return -1;
}

/** `text` with every pair of emphasis marks removed, inner pairs too. */
function withoutEmphasis(text: string): string {
  let out = text;
  for (let prev = ''; prev !== out; ) {
    prev = out;
    for (const pair of EMPHASIS) out = out.replace(pair, '$1');
  }
  return out;
}

/** One description line's inline Markdown as the plain text it shows. */
function plainInline(text: string): string {
  const spans: string[] = [];
  const held = holdSpans(text.replace(ESCAPED, (_, c: string) => String.fromCharCode(ESCAPE_BASE + c.charCodeAt(0))), spans);
  const plain = withoutEmphasis(held.replace(LINK, '$1').replace(AUTOLINK, '$1'));
  return plain.replace(PLACEHOLDER, (p: string, span?: string) =>
    span === undefined ? String.fromCharCode(p.charCodeAt(0) - ESCAPE_BASE) : spans[Number(span)],
  );
}

/** One description line as plain text: no block markers, no emphasis marks, code spans as written, a link as its text, single spaces. */
export function plainLine(line: string): string {
  if (FENCE.test(line) || BREAK.test(line)) return '';
  return plainInline(inlinePart(line)).replace(/\s+/g, ' ').trim();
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
