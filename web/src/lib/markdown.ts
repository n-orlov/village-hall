// A small, safe Markdown renderer for initiative descriptions (PRD R9). The source is never trusted: every
// character that reaches the output is escaped first, so raw HTML shows as text, and the only markup produced
// is what this module writes itself. Supported: paragraphs, headings, tables, nested bullet and numbered lists, task
// items, block quotes, fenced code, inline code, bold, italic, strikethrough, links, bare http and https URLs and
// hard line breaks. A link whose scheme is not http, https or mailto is dropped to its text, and a kept link carries
// `rel="noopener noreferrer"`.

const ESCAPES: Record<string, string> = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };

/** `text` with the five HTML-significant characters escaped; fit for element content and attribute values. */
export function escapeHtml(text: string): string {
  return text.replace(/[&<>"']/g, (c) => ESCAPES[c]);
}

const SAFE_SCHEMES = new Set(['http', 'https', 'mailto']);
const SCHEME = /^([a-z][a-z0-9+.-]*):/i;
// Browsers ignore whitespace and control characters inside a URL, so `java\tscript:` is `javascript:`.
function isNoise(code: number): boolean {
  return code <= 0x20 || (code >= 0x7f && code <= 0x9f);
}

function withoutNoise(url: string): string {
  return [...url].filter((c) => !isNoise(c.codePointAt(0) as number)).join('');
}

/** Whether a link target may be linked: a relative reference, or an http, https or mailto URL. */
export function isSafeUrl(url: string): boolean {
  const scheme = SCHEME.exec(withoutNoise(url));
  return scheme === null || SAFE_SCHEMES.has(scheme[1].toLowerCase());
}

function anchor(url: string, text: string): string {
  return `<a href="${escapeHtml(url)}" rel="noopener noreferrer">${text}</a>`;
}

/** An explicit link; its label gets no link of its own. */
function link(label: string, url: string): string {
  const text = inline(label, true);
  return isSafeUrl(url) ? anchor(url, text) : text;
}

// What ends the sentence around a bare URL rather than the URL.
const TRAILING = new Set(['.', ',', ';', ':', '!', '?', '"', "'", '”', '’', '»']);
const SCHEME_ONLY = /^https?:\/\/$/i;

/** The length of the URL at the start of `match`: a trailing `)` belongs to it only when it closes a `(` before it. */
function urlLength(match: string): number {
  let depth = 0;
  let end = 0;
  for (let i = 0; i < match.length; i++) {
    const c = match[i];
    if (c === ')' && depth === 0) continue;
    if (c === '(') depth++;
    if (c === ')') depth--;
    if (!TRAILING.has(c)) end = i + 1;
  }
  return end;
}

function bareUrl(match: string, inLink: boolean): string {
  const url = match.slice(0, urlLength(match));
  if (inLink || SCHEME_ONLY.test(url)) return escapeHtml(match);
  return anchor(url, escapeHtml(url)) + escapeHtml(match.slice(url.length));
}

// Code spans bind first and explicit links second, so a `*` or `~~` around or inside one never splits it, and a URL
// inside one never becomes a link of its own. Both are found before the other constructs and hidden from them: in the
// line's shape, a string of the same length, a code span is CODE_MARK and fill, and a link is LINK_MARK and fill.
// A run of backticks closes at the next run of the same length; one that never closes is text.
const CODE = /(?<!`)(`+)(?!`)[\s\S]*?[^`]\1(?!`)/g;
const TICKS = /^`+|`+$/g;
const LINK = /\[[^\]]+\]\([^)\s-]+\)/g;
const CODE_MARK = '';
const LINK_MARK = '';
const FILL = '';
const RESERVED = /[-]/g;

const hidden = (mark: string) => (m: string) => mark + FILL.repeat(m.length - 1);

// One alternative per construct of a shape; the capture groups tell which one matched. Strikethrough marks touch their
// text, so a run of tildes is text.
const INLINE =
  /(+)|(+)|(\*\*).+?\*\*|(\*).+?\*|(~~)(?![~\s]).+?(?<![~\s])~~|(?<![a-z0-9])https?:\/\/[^\s<>`-]+/gi;

function linkToken(source: string, withoutCode: string): string {
  // The label holds no `]` but in code, so the first one outside code ends it.
  const close = withoutCode.indexOf(']');
  return link(source.slice(1, close), source.slice(close + 2, -1));
}

/** The HTML of one match in a shape: `source` is the text that it stands for, `withoutCode` that with its code hidden. */
function inlineToken(m: RegExpExecArray, source: string, withoutCode: string, inLink: boolean): string {
  if (m[1] !== undefined) return `<code>${escapeHtml(source.replace(TICKS, ''))}</code>`;
  if (m[2] !== undefined) return linkToken(source, withoutCode);
  if (m[3] !== undefined) return `<strong>${inline(source.slice(2, -2), inLink)}</strong>`;
  if (m[4] !== undefined) return `<em>${inline(source.slice(1, -1), inLink)}</em>`;
  if (m[5] !== undefined) return `<del>${inline(source.slice(2, -2), inLink)}</del>`;
  return bareUrl(source, inLink);
}

function inline(text: string, inLink: boolean): string {
  // The shape only says where things are; what is shown is always cut from `text` itself.
  const withoutCode = text.replace(RESERVED, '�').replace(CODE, hidden(CODE_MARK));
  const shape = withoutCode.replace(LINK, hidden(LINK_MARK));
  let out = '';
  let last = 0;
  for (const m of shape.matchAll(INLINE)) {
    const end = m.index + m[0].length;
    const token = inlineToken(m as RegExpExecArray, text.slice(m.index, end), withoutCode.slice(m.index, end), inLink);
    out += escapeHtml(text.slice(last, m.index)) + token;
    last = end;
  }
  return out + escapeHtml(text.slice(last));
}

/** One line of text as inline HTML. */
export function renderInline(text: string): string {
  return inline(text, false);
}

/**
 * A line of a paragraph, list item or quote. Two trailing spaces or a trailing backslash ask for a line break, which
 * the lines of these blocks already get, so the mark is only left out.
 */
function renderLine(line: string): string {
  return renderInline(line.trimEnd().replace(/\\$/, '').trimEnd());
}

const FENCE = /^```/;
const HEADING = /^(#{1,6})\s+(.*?)\s*#*\s*$/;
// A list item: its indent, its number (none for a bullet) and its text.
const ITEM = /^(\s*)(?:[-*+]|(\d+)[.)])\s+(.*)$/;
const INDENTED = /^\s+\S/;
const TASK = /^\[([ xX])\](?:\s+|$)(.*)$/;
const QUOTE = /^>\s?(.*)$/;
const DELIMITER = /^:?-+:?$/;

const MAX_DEPTH = 5;
const CHILD_INDENT = 2;
const MAX_CELLS = 5000;

/** A heading is shown two levels down, because the page's own title is the h1 and its sections the h2. */
function heading(m: RegExpExecArray): string {
  const level = Math.min(m[1].length + 2, 6);
  return `<h${level}>${renderInline(m[2])}</h${level}>`;
}

/** Whether a line starts a block that needs no other line to be one: a fence, a heading, a list item or a quote. */
function startsMarked(line: string): boolean {
  return FENCE.test(line) || HEADING.test(line) || ITEM.test(line) || QUOTE.test(line);
}

/** The index after the lines from `from` that `keep` accepts. */
function runEnd(lines: string[], from: number, keep: (line: string, i: number) => boolean): number {
  let end = from;
  while (end < lines.length && keep(lines[end], end)) end++;
  return end;
}

function fenced(lines: string[], from: number): [string, number] {
  const body = runEnd(lines, from + 1, (l) => !FENCE.test(l));
  const html = `<pre tabindex="0"><code>${escapeHtml(lines.slice(from + 1, body).join('\n'))}</code></pre>`;
  return [html, body + 1];
}

function quote(lines: string[], from: number): [string, number] {
  const end = runEnd(lines, from, (l) => QUOTE.test(l));
  const texts = lines.slice(from, end).map((l) => renderLine((QUOTE.exec(l) as RegExpExecArray)[1]));
  return [`<blockquote><p>${texts.join('<br>')}</p></blockquote>`, end];
}

// A list is a tree: an item holds its lines of text and the lists of its children, in source order.
interface List {
  /** The first number of a numbered list; undefined for a bullet list. */
  start: string | undefined;
  items: Item[];
}

interface Item {
  indent: number;
  /** A task item's state; undefined for an ordinary item. */
  checked?: boolean;
  parts: (string | List)[];
}

/** The width of a line's leading whitespace, a tab counting as four. */
function indentOf(line: string): number {
  const space = line.slice(0, line.length - line.trimStart().length);
  return space.length + 3 * (space.split('\t').length - 1);
}

function newItem(indent: number, text: string): Item {
  const task = TASK.exec(text);
  return task === null ? { indent, parts: [text] } : { indent, checked: task[1] !== ' ', parts: [task[2]] };
}

/** The list at the end of `parent` that an item with this number joins, made when the last part is not one. */
function listFor(parent: Item, num: string | undefined): List {
  const last = parent.parts.at(-1);
  if (typeof last === 'object' && (last.start === undefined) === (num === undefined)) return last;
  const list: List = { start: num?.replace(/^0+(?=\d)/, ''), items: [] };
  parent.parts.push(list);
  return list;
}

/** Adds an item to the tree. `open` is the path to the last line's item, outermost first. */
function addItem(root: Item, open: Item[], m: RegExpExecArray): void {
  const indent = indentOf(m[1]);
  // A child is indented two or more beyond its parent; below the fifth level an item stays at the fifth.
  while (open.length > 0 && (open.length >= MAX_DEPTH || indent < open[open.length - 1].indent + CHILD_INDENT)) open.pop();
  const item = newItem(indent, m[3]);
  listFor(open.at(-1) ?? root, m[2]).items.push(item);
  open.push(item);
}

/** Adds an unmarked indented line to the innermost open item that it is indented beyond (else the outermost). */
function continueItem(open: Item[], line: string): void {
  const indent = indentOf(line);
  while (open.length > 1 && open[open.length - 1].indent >= indent) open.pop();
  open[open.length - 1].parts.push(line.trim());
}

/**
 * The next line of a list after line `i - 1`: `i` itself, or the item after blank lines when it is a child of the
 * outermost item (indented two or more beyond it), so that a blank line does not cut a child off from its parent.
 */
function nextListLine(lines: string[], i: number, outer: number): number {
  const after = runEnd(lines, i, (l) => l.trim() === '');
  const m = after === i || after === lines.length ? null : ITEM.exec(lines[after]);
  return m !== null && indentOf(m[1]) >= outer + CHILD_INDENT ? after : i;
}

function checkbox(checked: boolean): string {
  const state = checked ? ' checked aria-label="Task done"' : ' aria-label="Task not done"';
  return `<input type="checkbox" disabled${state}> `;
}

/** The lines of an item with a break between two of them, and its child lists where they stand. */
function partsHtml(parts: (string | List)[]): string {
  return parts
    .map((part, i) => {
      if (typeof part !== 'string') return listHtml(part);
      return (typeof parts[i - 1] === 'string' ? '<br>' : '') + renderLine(part);
    })
    .join('');
}

function itemHtml(item: Item): string {
  if (item.checked === undefined) return `<li>${partsHtml(item.parts)}</li>`;
  return `<li class="md-task">${checkbox(item.checked)}${partsHtml(item.parts)}</li>`;
}

function listHtml(list: List): string {
  const items = list.items.map(itemHtml).join('');
  if (list.start === undefined) return `<ul>${items}</ul>`;
  const start = list.start === '1' ? '' : ` start="${list.start}"`;
  return `<ol${start}>${items}</ol>`;
}

/** The list, or lists of both kinds, that start at line `from`. */
function list(lines: string[], from: number): [string, number] {
  const root: Item = { indent: 0, parts: [] };
  const open: Item[] = [];
  let i = from;
  while (i < lines.length) {
    const m = ITEM.exec(lines[i]);
    if (m !== null) addItem(root, open, m);
    else if (INDENTED.test(lines[i])) continueItem(open, lines[i]);
    else break;
    i = nextListLine(lines, i + 1, open[0].indent);
  }
  return [partsHtml(root.parts), i];
}

/** The cells of a table row: the outer pipes are optional, and `\|` is a pipe inside a cell. */
function cells(line: string): string[] {
  const row = line.trim().replace(/^\|/, '').replace(/(?<!\\)\|$/, '');
  return row.split(/(?<!\\)\|/).map((c) => c.replaceAll('\\|', '|').trim());
}

/** The attribute that aligns a column, from its cell of the delimiter row. */
function alignment(mark: string): string {
  const right = mark.endsWith(':');
  if (mark.startsWith(':')) return right ? ' class="md-center"' : ' class="md-left"';
  return right ? ' class="md-right"' : '';
}

/**
 * The column alignments of the table whose header is line `from`; undefined when no table starts there, because
 * the line under it is not a delimiter row with as many cells as the header.
 */
function tableColumns(lines: string[], from: number): string[] | undefined {
  const under = lines[from + 1];
  // Without a pipe, `---` under a line of text stays text.
  if (under === undefined || !under.includes('|')) return undefined;
  const marks = cells(under);
  const header = lines[from];
  if (!marks.every((m) => DELIMITER.test(m)) || header.trim() === '' || startsMarked(header)) return undefined;
  return cells(header).length === marks.length ? marks.map(alignment) : undefined;
}

function row(tag: 'th' | 'td', columns: string[], line: string): string {
  const texts = cells(line);
  const out = columns.map((align, i) => `<${tag}${align}>${renderInline(texts[i] ?? '')}</${tag}>`);
  return `<tr>${out.join('')}</tr>`;
}

/** Lines as one paragraph, a single newline breaking the line. */
function asParagraph(lines: string[]): string {
  return `<p>${lines.map((l) => renderLine(l.trimStart())).join('<br>')}</p>`;
}

/** The table at line `from`; one of too many cells is a paragraph, so a short source cannot make a huge page. */
function table(lines: string[], from: number, columns: string[]): [string, number] {
  const end = runEnd(lines, from + 2, (l) => l.trim() !== '' && !startsMarked(l));
  // The rows are the header and the body: all the lines but the delimiter row.
  if ((end - from - 1) * columns.length > MAX_CELLS) return [asParagraph(lines.slice(from, end)), end];
  const head = `<thead>${row('th', columns, lines[from])}</thead>`;
  const body = lines.slice(from + 2, end).map((l) => row('td', columns, l));
  const rows = body.length === 0 ? '' : `<tbody>${body.join('')}</tbody>`;
  const html = `<div class="md-table" role="group" aria-label="Table" tabindex="0"><table>${head}${rows}</table></div>`;
  return [html, end];
}

function startsBlock(lines: string[], i: number): boolean {
  return startsMarked(lines[i]) || tableColumns(lines, i) !== undefined;
}

function paragraph(lines: string[], from: number): [string, number] {
  const end = runEnd(lines, from + 1, (l, i) => l.trim() !== '' && !startsBlock(lines, i));
  return [asParagraph(lines.slice(from, end)), end];
}

/** The block that starts at line `from`, and the index of the line after it. */
function block(lines: string[], from: number): [string, number] {
  const line = lines[from];
  if (FENCE.test(line)) return fenced(lines, from);
  const head = HEADING.exec(line);
  if (head !== null) return [heading(head), from + 1];
  if (QUOTE.test(line)) return quote(lines, from);
  if (ITEM.test(line)) return list(lines, from);
  const columns = tableColumns(lines, from);
  return columns === undefined ? paragraph(lines, from) : table(lines, from, columns);
}

/** `source` as safe HTML. Blank input gives the empty string. */
export function renderMarkdown(source: string): string {
  const lines = source.replace(/\r\n?/g, '\n').split('\n');
  const html: string[] = [];
  let i = 0;
  while (i < lines.length) {
    if (lines[i].trim() === '') {
      i++;
      continue;
    }
    const [out, next] = block(lines, i);
    html.push(out);
    i = next;
  }
  return html.join('');
}
