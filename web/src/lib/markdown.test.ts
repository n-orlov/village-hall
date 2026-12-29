import { describe, expect, it } from 'vitest';
import { escapeHtml, isSafeUrl, renderInline, renderMarkdown } from './markdown';

describe('escapeHtml', () => {
  it('escapes the five significant characters', () => {
    expect(escapeHtml(`<a href="x" onclick='y'>&</a>`)).toBe('&lt;a href=&quot;x&quot; onclick=&#39;y&#39;&gt;&amp;&lt;/a&gt;');
  });
});

describe('raw HTML', () => {
  it('is escaped, never passed through', () => {
    const html = renderMarkdown('<script>alert(1)</script>\n\n<img src=x onerror=alert(1)>');
    expect(html).toBe('<p>&lt;script&gt;alert(1)&lt;/script&gt;</p><p>&lt;img src=x onerror=alert(1)&gt;</p>');
    expect(html).not.toContain('<script');
    expect(html).not.toContain('<img');
  });
  it('is escaped inside emphasis, code, headings, lists, quotes and link text', () => {
    const html = renderMarkdown('# <b>h</b>\n\n- <i>x</i>\n\n> <u>q</u>\n\n**<s>b</s>** `<k>` [<em>l</em>](https://e.com)\n\n```\n<div>\n```');
    for (const tag of ['<b>', '<i>', '<u>', '<s>', '<k>', '<em>l', '<div>']) expect(html).not.toContain(tag);
    expect(html).toContain('&lt;div&gt;');
    expect(html).toContain('<code>&lt;k&gt;</code>');
  });
  it('cannot break out of an href attribute', () => {
    const html = renderInline('[x](https://e.com/"onmouseover="alert(1))');
    expect(html).toContain('href="https://e.com/&quot;onmouseover=&quot;alert(1"');
    expect(html).not.toContain('" onmouseover');
  });
});

describe('links', () => {
  it('get rel noopener noreferrer', () => {
    expect(renderInline('[docs](https://example.com/a?b=1&c=2)')).toBe(
      '<a href="https://example.com/a?b=1&amp;c=2" rel="noopener noreferrer">docs</a>',
    );
  });
  it('keep http, mailto and relative targets', () => {
    for (const url of ['http://e.com', 'MAILTO:a@b.c', '/i/aa', '#/i/aa', 'page.html', '//e.com/x']) {
      expect(renderInline(`[l](${url})`)).toContain('rel="noopener noreferrer"');
    }
  });
  it('drop a javascript: link to its text', () => {
    expect(renderInline('[click](java\u007fscript:alert)')).toBe('click');
    expect(renderInline('[click](java\u0085script:alert)')).toBe('click');
    expect(renderInline('[click](javascript:alert)')).toBe('click');
    expect(renderInline('[click](JavaScript:alert)')).toBe('click');
    expect(renderInline('[click](java\u0001script:alert)')).toBe('click');
    expect(renderInline('[click](  javascript:alert)')).not.toContain('<a');
  });
  it('leave only text, never a link, when a javascript: target holds a parenthesis', () => {
    const html = renderInline('[click](javascript:alert(1))');
    expect(html).toBe('click)');
  });
  it('drop data: and vbscript: links, keeping the escaped link text', () => {
    expect(renderInline('[<b>x</b>](data:text/html,hi)')).toBe('&lt;b&gt;x&lt;/b&gt;');
    expect(renderInline('[x](vbscript:run)')).not.toContain('<a');
  });
  it('treats an entity-encoded scheme as literal text', () => {
    const html = renderInline('[x](&#106;avascript:alert)');
    expect(html).toContain('href="&amp;#106;avascript:alert"');
  });
  it('decides safety by scheme alone', () => {
    expect(isSafeUrl('https://a.b')).toBe(true);
    expect(isSafeUrl('foo/bar:baz')).toBe(true);
    expect(isSafeUrl('javascript:x')).toBe(false);
    expect(isSafeUrl('ftp://a.b')).toBe(false);
  });
});

describe('inline markup', () => {
  it('renders code, bold and italic', () => {
    expect(renderInline('a `c<>` **b** *i* z')).toBe('a <code>c&lt;&gt;</code> <strong>b</strong> <em>i</em> z');
  });
  it('nests emphasis in a link and leaves code untouched', () => {
    expect(renderInline('[**b**](/x)')).toBe('<a href="/x" rel="noopener noreferrer"><strong>b</strong></a>');
    expect(renderInline('`**no**`')).toBe('<code>**no**</code>');
  });
  it('leaves an unmatched marker as text', () => {
    expect(renderInline('2 * 3 and [x] (y)')).toBe('2 * 3 and [x] (y)');
  });
});

describe('blocks', () => {
  it('gives the empty string for blank input', () => {
    expect(renderMarkdown('')).toBe('');
    expect(renderMarkdown('  \n\n \r\n')).toBe('');
  });
  it('joins the lines of a paragraph and splits paragraphs at a blank line', () => {
    expect(renderMarkdown('one\ntwo\n\nthree')).toBe('<p>one<br>two</p><p>three</p>');
  });
  it('renders headings two levels down, capped at h6', () => {
    expect(renderMarkdown('# A\n## B #\n###### F')).toBe('<h3>A</h3><h4>B</h4><h6>F</h6>');
  });
  it('renders bullet and numbered lists', () => {
    expect(renderMarkdown('- a\n* b\n\n1. c\n2) d')).toBe('<ul><li>a</li><li>b</li></ul><ol><li>c</li><li>d</li></ol>');
  });
  it('renders a block quote', () => {
    expect(renderMarkdown('> a\n> b')).toBe('<blockquote><p>a<br>b</p></blockquote>');
  });
  it('renders fenced code verbatim and closes at the end of input when unterminated', () => {
    expect(renderMarkdown('```go\nx := "<1>"\n\n  y\n```\nafter')).toBe('<pre tabindex="0"><code>x := &quot;&lt;1&gt;&quot;\n\n  y</code></pre><p>after</p>');
    expect(renderMarkdown('```\nopen')).toBe('<pre tabindex="0"><code>open</code></pre>');
  });
  it('ends a paragraph where another block starts', () => {
    expect(renderMarkdown('text\n- item\n# head\n```\nc\n```')).toBe('<p>text</p><ul><li>item</li></ul><h3>head</h3><pre tabindex="0"><code>c</code></pre>');
  });
  it('accepts CRLF and CR line ends', () => {
    expect(renderMarkdown('a\r\n\r\nb\rc')).toBe('<p>a</p><p>b<br>c</p>');
  });
});

const TABLE_OPEN = '<div class="md-table" role="group" aria-label="Table" tabindex="0"><table>';
const BOX = '<input type="checkbox" disabled aria-label="Task not done"> ';
const TICKED = '<input type="checkbox" disabled checked aria-label="Task done"> ';
const count = (html: string, part: string): number => html.split(part).length - 1;
/** A table of `columns` columns and `rows` body rows, each row one cell long. */
const bigTable = (columns: number, rows: number): string =>
  [`|${'h|'.repeat(columns)}`, `|${'-|'.repeat(columns)}`, ...Array<string>(rows).fill('|c|')].join('\n');

describe('tables', () => {
  it('align columns left, centre and right, or not at all', () => {
    expect(renderMarkdown('| a | b | c | d |\n|:--|:-:|--:|---|\n| 1 | 2 | 3 | 4 |')).toBe(
      `${TABLE_OPEN}<thead><tr><th class="md-left">a</th><th class="md-center">b</th><th class="md-right">c</th><th>d</th></tr></thead>` +
        '<tbody><tr><td class="md-left">1</td><td class="md-center">2</td><td class="md-right">3</td><td>4</td></tr></tbody></table></div>',
    );
  });
  it('takes an escaped pipe as text, in a code span too', () => {
    const html = renderMarkdown('| a \\| b | c |\n|---|---|\n| `x\\|y` | \\| |');
    expect(html).toContain('<th>a | b</th><th>c</th>');
    expect(html).toContain('<td><code>x|y</code></td><td>|</td>');
  });
  it('renders inline markup in a cell', () => {
    const html = renderMarkdown('| **b** | *i* |\n|---|---|\n| `c` | [l](/x) |');
    expect(html).toContain('<th><strong>b</strong></th><th><em>i</em></th>');
    expect(html).toContain('<td><code>c</code></td><td><a href="/x" rel="noopener noreferrer">l</a></td>');
  });
  it('needs no outer pipes', () => {
    const bare = renderMarkdown('a | b\n--- | ---\n1 | 2');
    expect(bare).toBe(renderMarkdown('| a | b |\n| --- | --- |\n| 1 | 2 |'));
    expect(bare).toContain('<th>a</th><th>b</th>');
    expect(renderMarkdown('a | b\n- | -\n1 | 2')).toBe(bare);
    expect(renderMarkdown('| a |\n|---|')).toBe(`${TABLE_OPEN}<thead><tr><th>a</th></tr></thead></table></div>`);
  });
  it('pads a short row and cuts a long one to the header', () => {
    const html = renderMarkdown('|a|b|c|\n|-|-|-|\n|1|\n|1|2|3|4|5|\nno pipe');
    expect(html).toContain('<tr><td>1</td><td></td><td></td></tr><tr><td>1</td><td>2</td><td>3</td></tr>');
    expect(html).toContain('<tr><td>no pipe</td><td></td><td></td></tr></tbody>');
  });
  it('starts under a line of text and ends at a blank line or another block', () => {
    const html = renderMarkdown('Compare:\n|a|\n|-|\n|1|\n- item\n\n|b|\n|-|\n\nafter');
    expect(html.startsWith(`<p>Compare:</p>${TABLE_OPEN}`)).toBe(true);
    expect(html).toContain('<td>1</td></tr></tbody></table></div><ul><li>item</li></ul>');
    expect(html.endsWith('<th>b</th></tr></thead></table></div><p>after</p>')).toBe(true);
  });
  it('shows a table with no delimiter row as text', () => {
    expect(renderMarkdown('| a | b |\n| 1 | 2 |')).toBe('<p>| a | b |<br>| 1 | 2 |</p>');
    expect(renderMarkdown('title\n---')).toBe('<p>title<br>---</p>');
    expect(renderMarkdown('|---|')).toBe('<p>|---|</p>');
  });
  it('shows a table whose delimiter row has a cell too few, or too many, as text', () => {
    expect(renderMarkdown('| a | b |\n|---|\n| 1 | 2 |')).toBe('<p>| a | b |<br>|---|<br>| 1 | 2 |</p>');
    expect(renderMarkdown('| a |\n|---|---|')).toBe('<p>| a |<br>|---|---|</p>');
  });
  it('draws 5000 cells after padding and shows one row more as text', () => {
    const most = renderMarkdown(bigTable(2, 2499));
    expect(count(most, '<th>') + count(most, '<td>')).toBe(5000);
    const over = renderMarkdown(`${bigTable(2, 2500)}\n\nafter`);
    expect(over.startsWith('<p>|h|h|<br>|-|-|<br>|c|<br>')).toBe(true);
    expect(over.endsWith('|c|</p><p>after</p>')).toBe(true);
    expect(over).not.toContain('<table');
    // 100 columns by 51 rows, header included, is 5100 cells, though its source is short.
    expect(renderMarkdown(bigTable(100, 50))).not.toContain('<table');
  });
});

describe('nested lists', () => {
  it('mix bullets and numbers down to five levels', () => {
    expect(renderMarkdown('- a\n  1. b\n     - c\n       2) d\n          * e\n  3. f\n- g\n1. h')).toBe(
      '<ul><li>a<ol><li>b<ul><li>c<ol start="2"><li>d<ul><li>e</li></ul></li></ol></li></ul></li><li>f</li></ol></li><li>g</li></ul>' +
        '<ol><li>h</li></ol>',
    );
    expect(renderMarkdown('- a\n  - b\n  1. c')).toBe('<ul><li>a<ul><li>b</li></ul><ol><li>c</li></ol></li></ul>');
  });
  it('take one space beyond the parent for a sibling and two for a child, under a bullet and a number', () => {
    expect(renderMarkdown('- a\n - b')).toBe('<ul><li>a</li><li>b</li></ul>');
    expect(renderMarkdown('- a\n  - b')).toBe('<ul><li>a<ul><li>b</li></ul></li></ul>');
    expect(renderMarkdown('1. a\n 2. b')).toBe('<ol><li>a</li><li>b</li></ol>');
    expect(renderMarkdown('1. a\n  - b')).toBe('<ol><li>a<ul><li>b</li></ul></li></ol>');
    expect(renderMarkdown(' - a\n  - b')).toBe('<ul><li>a</li><li>b</li></ul>');
    expect(renderMarkdown(' - a\n   - b')).toBe('<ul><li>a<ul><li>b</li></ul></li></ul>');
    expect(renderMarkdown('  - a\n- b')).toBe('<ul><li>a</li><li>b</li></ul>');
  });
  it('count a tab as four spaces', () => {
    const nested = '<ul><li>a<ul><li>b</li></ul></li></ul>';
    expect(renderMarkdown('- a\n\t- b')).toBe(nested);
    // Under an item indented three, a tab (four) is one beyond and a tab and a space (five) two beyond.
    expect(renderMarkdown('   - a\n\t- b')).toBe('<ul><li>a</li><li>b</li></ul>');
    expect(renderMarkdown('   - a\n\t - b')).toBe(nested);
    // Two spaces beyond a tab is six.
    expect(renderMarkdown('\t- a\n     - b')).toBe('<ul><li>a</li><li>b</li></ul>');
    expect(renderMarkdown('\t- a\n      - b')).toBe(nested);
  });
  it('draw 50 levels as five', () => {
    const html = renderMarkdown(Array.from({ length: 50 }, (_, i) => `${'  '.repeat(i)}- ${i}`).join('\n'));
    expect(count(html, '<li>')).toBe(50);
    expect(count(html, '<ul>')).toBe(5);
    expect(html).toContain('<li>3<ul><li>4</li><li>5</li>');
    expect(html.endsWith(`<li>49</li>${'</ul></li>'.repeat(4)}</ul>`)).toBe(true);
  });
  it('come back out from the fifth level', () => {
    const deep = Array.from({ length: 7 }, (_, i) => `${'  '.repeat(i)}- ${i}`).join('\n');
    expect(renderMarkdown(`${deep}\n        - x\n- y`)).toContain('<li>6</li><li>x</li></ul></li></ul></li></ul></li></ul></li><li>y</li></ul>');
  });
  it('continue an item with an unmarked indented line', () => {
    expect(renderMarkdown('- a\n  more\n- b\nafter')).toBe('<ul><li>a<br>more</li><li>b</li></ul><p>after</p>');
    expect(renderMarkdown('- a\n  - b\n    **of b**\n  of a\n    - c')).toBe(
      '<ul><li>a<ul><li>b<br><strong>of b</strong></li></ul>of a<ul><li>c</li></ul></li></ul>',
    );
    expect(renderMarkdown('  - a\n more')).toBe('<ul><li>a<br>more</li></ul>');
  });
  it('keep a child after a blank line, and end at one before anything else', () => {
    expect(renderMarkdown('1. a\n\n   - b\n\n2. c')).toBe('<ol><li>a<ul><li>b</li></ul></li></ol><ol start="2"><li>c</li></ol>');
    expect(renderMarkdown('- a\n\n  text\n\n- b\n\n')).toBe('<ul><li>a</li></ul><p>text</p><ul><li>b</li></ul>');
  });
  it('keep the number a list starts with', () => {
    expect(renderMarkdown('3. c\n4. d')).toBe('<ol start="3"><li>c</li><li>d</li></ol>');
    expect(renderMarkdown('007) b')).toBe('<ol start="7"><li>b</li></ol>');
    expect(renderMarkdown('0. z')).toBe('<ol start="0"><li>z</li></ol>');
    expect(renderMarkdown('- a\n  5. e')).toContain('<ol start="5">');
  });
});

describe('task items', () => {
  it('are read-only checkboxes announced with their state', () => {
    expect(renderMarkdown('- [ ] open\n- [x] done\n- [X] too\n1. [x] numbered\n- [ ]')).toBe(
      `<ul><li class="md-task">${BOX}open</li><li class="md-task">${TICKED}done</li><li class="md-task">${TICKED}too</li></ul>` +
        `<ol><li class="md-task">${TICKED}numbered</li></ol><ul><li class="md-task">${BOX}</li></ul>`,
    );
  });
  it('nest', () => {
    expect(renderMarkdown('- [x] a\n  - [ ] b')).toBe(`<ul><li class="md-task">${TICKED}a<ul><li class="md-task">${BOX}b</li></ul></li></ul>`);
  });
  it('leave [ ] anywhere else as text', () => {
    for (const source of ['[ ] a', 'a [x] b', '- a [ ] b', '- [ ]b', '- [] c', '- [y] d', '> [ ] q', '# [ ] h', '|[ ]|\n|-|', '- a\n  [ ] more']) {
      const html = renderMarkdown(source);
      expect(html).not.toContain('<input');
      expect(html).toContain('[');
    }
    expect(renderMarkdown('- [x](/u)')).toBe('<ul><li><a href="/u" rel="noopener noreferrer">x</a></li></ul>');
  });
});

describe('hostile content in the new constructs', () => {
  const hostile = '<script>alert(1)</script> <img src=x onerror=alert(1)> [go](javascript:alert)';
  it.each([
    ['a table cell', `| h |\n|---|\n| ${hostile} |`],
    ['a table header', `| ${hostile} |\n|---|`],
    ['a task item', `- [x] ${hostile}`],
    ['a nested item', `- a\n  1. ${hostile}`],
    ['a continuation line', `- a\n  ${hostile}`],
  ])('is inert in %s', (_, source) => {
    const html = renderMarkdown(source);
    expect(html).toContain('&lt;script&gt;alert(1)&lt;/script&gt; &lt;img src=x onerror=alert(1)&gt; go');
    expect(html).not.toContain('<script');
    expect(html).not.toContain('<img');
    expect(html).not.toContain('javascript:');
    expect(html).not.toContain('<a ');
  });
});

describe('large inputs', () => {
  it('renders 20000 pipes', () => {
    expect(renderMarkdown('|'.repeat(20000))).toBe(`<p>${'|'.repeat(20000)}</p>`);
    expect(renderMarkdown(`${'|'.repeat(20000)}\n|-|`)).not.toContain('<table');
  });
  it('renders a table of 2000 columns with 2000 short rows', () => {
    const html = renderMarkdown(bigTable(2000, 2000));
    expect(count(html, '<br>')).toBe(2001);
    expect(html).not.toContain('<table');
  });
});

/** A link as an explicit one is written. */
const linked = (url: string, text = url): string => `<a href="${url}" rel="noopener noreferrer">${text}</a>`;

describe('strikethrough', () => {
  it('renders ~~x~~, with inline markup inside', () => {
    expect(renderInline('~~x~~')).toBe('<del>x</del>');
    expect(renderInline('a ~~**b** `c`~~ d ~~e f~~')).toBe('a <del><strong>b</strong> <code>c</code></del> d <del>e f</del>');
    expect(renderInline('**~~x~~**')).toBe('<strong><del>x</del></strong>');
  });
  it('shows an unclosed ~~ and a run of tildes as text', () => {
    for (const source of ['~~x', 'x~~', 'a ~~ b ~~ c', '~~x ~~', '~~~~', '~~~~~', '~x~']) {
      expect(renderInline(source)).toBe(source);
    }
  });
});

describe('bare URLs', () => {
  it.each([
    ['https://example.test/)topic(section).', 'https://example.test/)topic(section)', '.'],
    ['http://e.com/a)b(c)', 'http://e.com/a)b(c)', ''],
    ['http://e.com/a)b(c))', 'http://e.com/a)b(c)', ')'],
    ['http://e.com/(a).)', 'http://e.com/(a)', '.)'],
    ['http://e.com/a)(', 'http://e.com/a)(', ''],
    ['http://e.com/((a)', 'http://e.com/((a)', ''],
  ])('keep in %s a trailing parenthesis only when it closes one before it', (source, url, rest) => {
    expect(renderInline(source)).toBe(linked(url) + rest);
  });
  it('link http and https with the attributes of an explicit link', () => {
    expect(renderInline('see http://e.com/a now')).toBe(`see ${linked('http://e.com/a')} now`);
    expect(renderInline('https://e.com/a?b=1&c=2#d')).toBe(linked('https://e.com/a?b=1&amp;c=2#d'));
    expect(renderInline('https://e.com')).toBe(renderInline('[https://e.com](https://e.com)'));
    expect(renderInline('HTTPS://E.com')).toBe(linked('HTTPS://E.com'));
  });
  it('link inside emphasis, strikethrough, lists, quotes, tables and headings', () => {
    const a = linked('http://e.com');
    expect(renderInline('**http://e.com** *http://e.com* ~~http://e.com~~')).toBe(`<strong>${a}</strong> <em>${a}</em> <del>${a}</del>`);
    expect(renderMarkdown('# http://e.com\n- http://e.com\n> http://e.com')).toBe(`<h3>${a}</h3><ul><li>${a}</li></ul><blockquote><p>${a}</p></blockquote>`);
    expect(renderMarkdown('|http://e.com|\n|-|')).toContain(`<th>${a}</th>`);
    expect(renderInline('<http://e.com>')).toBe(`&lt;${a}&gt;`);
  });
  it('leave a scheme with nothing after it, another scheme and a scheme inside a word as text', () => {
    for (const source of ['http://', 'https://.', 'ftp://e.com', 'xhttp://e.com', 'e.com', 'www.e.com']) {
      expect(renderInline(source)).toBe(source);
    }
  });
  it('are not linked again in code or in an explicit link', () => {
    expect(renderInline('`http://e.com`')).toBe('<code>http://e.com</code>');
    expect(renderMarkdown('```\nhttp://e.com\n```')).toBe('<pre tabindex="0"><code>http://e.com</code></pre>');
    expect(renderInline('[http://a.com](http://b.com)')).toBe(linked('http://b.com', 'http://a.com'));
    expect(renderInline('[see **~~*http://a.com*~~**](/x)')).toBe(linked('/x', 'see <strong><del><em>http://a.com</em></del></strong>'));
    expect(renderInline('[http://a.com](javascript:x)')).toBe('http://a.com');
    expect(renderInline('http://e.com`c`')).toBe(`${linked('http://e.com')}<code>c</code>`);
  });
  it.each(['*', '**', '~~', '[', '[x](', '`` ', '``` ', '', ''])('stay code in a code span after a stray %s', (mark) => {
    const code = '<code>a * ** ~~ ](/x) http://e.com</code>';
    const span = '`a * ** ~~ ](/x) http://e.com`';
    expect(renderInline(`${mark}a ${span}`)).toBe(`${mark}a ${code}`);
    expect(renderInline(`${mark}${span} b`)).toBe(`${mark}${code} b`);
  });
  it('stay code in a code span inside other markup that the code holds the marks of', () => {
    const code = '<code>* ** ~~ ] ) http://e.com</code>';
    const span = '`* ** ~~ ] ) http://e.com`';
    expect(renderInline(`*a ${span} b*`)).toBe(`<em>a ${code} b</em>`);
    expect(renderInline(`**${span}**`)).toBe(`<strong>${code}</strong>`);
    expect(renderInline(`~~${span}~~`)).toBe(`<del>${code}</del>`);
    expect(renderInline(`[a ${span}](/x)`)).toBe(linked('/x', `a ${code}`));
    expect(renderInline('[a](`http://e.com`)')).toBe('[a](<code>http://e.com</code>)');
    expect(renderInline('[a](/x`http://e.com`)')).toBe('[a](/x<code>http://e.com</code>)');
    expect(renderInline('http://a.com`http://e.com`')).toBe(`${linked('http://a.com')}<code>http://e.com</code>`);
  });
  it.each(['*', '**', '~~'])('stay the text or target of an explicit link that holds %s after a stray one', (mark) => {
    const url = `http://b.com/${mark}c`;
    expect(renderInline(`${mark}a [b ${mark} http://a.com](${url})`)).toBe(`${mark}a ${linked(url, `b ${mark} http://a.com`)}`);
    expect(renderInline(`${mark}a [http://a.com](${url})${mark}`)).toContain(`a ${linked(url, 'http://a.com')}</`);
  });
  it('stay code between longer runs of backticks, which hold shorter ones', () => {
    expect(renderInline('``http://e.com``')).toBe('<code>http://e.com</code>');
    expect(renderInline('``a ` http://e.com``')).toBe('<code>a ` http://e.com</code>');
    expect(renderInline('*a ```b `` * http://e.com``` c')).toBe('*a <code>b `` * http://e.com</code> c');
    expect(renderInline('`a `` http://e.com`')).toBe('<code>a `` http://e.com</code>');
  });
  it('link after backticks that never close', () => {
    expect(renderInline('`` a ` http://e.com')).toBe(`\`\` a \` ${linked('http://e.com')}`);
  });
  it('end where an explicit link starts', () => {
    expect(renderInline('http://a.com[b](/c)')).toBe(`${linked('http://a.com')}${linked('/c', 'b')}`);
  });
  it('leave trailing punctuation, a quote and an unbalanced ) outside the link', () => {
    const a = linked('http://e.com/a');
    for (const tail of ['.', ',', ';', ':', '!', '?', ')', '...', '?!', ').', '),']) {
      expect(renderInline(`http://e.com/a${tail} z`)).toBe(`${a}${tail} z`);
    }
    expect(renderInline('"http://e.com/a"')).toBe(`&quot;${a}&quot;`);
    expect(renderInline("'http://e.com/a'")).toBe(`&#39;${a}&#39;`);
    expect(renderInline('“http://e.com/a” ‘http://e.com/a’')).toBe(`“${a}” ‘${a}’`);
    expect(renderInline('(see http://e.com/a)')).toBe(`(see ${a})`);
    expect(renderInline('http://e.com/a.b,c')).toBe(linked('http://e.com/a.b,c'));
  });
  it('keep a balanced ) inside the link', () => {
    const url = 'https://e.com/wiki/A_(b)';
    expect(renderInline(url)).toBe(linked(url));
    expect(renderInline(`(${url}).`)).toBe(`(${linked(url)}).`);
    expect(renderInline(`${url}))`)).toBe(`${linked(url)}))`);
    expect(renderInline('http://e.com/(a)(b)')).toBe(linked('http://e.com/(a)(b)'));
  });
});

describe('hard line breaks', () => {
  it.each([
    ['two trailing spaces', '  '],
    ['a trailing backslash', '\\'],
  ])('%s break the line and are not shown in a paragraph, a list item and a quote', (_, mark) => {
    expect(renderMarkdown(`a${mark}\nb${mark}`)).toBe('<p>a<br>b</p>');
    expect(renderMarkdown(`- a${mark}\n  b${mark}\n  c\n- [x] d${mark}\n  e`)).toBe(
      `<ul><li>a<br>b<br>c</li><li class="md-task">${TICKED}d<br>e</li></ul>`,
    );
    expect(renderMarkdown(`> a${mark}\n> b${mark}`)).toBe('<blockquote><p>a<br>b</p></blockquote>');
  });
  it('leave a backslash inside a line or in code as it is', () => {
    expect(renderMarkdown('a\\b `c\\`')).toBe('<p>a\\b <code>c\\</code></p>');
    expect(renderMarkdown('a\\\\')).toBe('<p>a\\</p>');
    expect(renderMarkdown('```\na\\\nb  \n```')).toBe('<pre tabindex="0"><code>a\\\nb  </code></pre>');
  });
  it('are not needed for a single newline in a paragraph to break it', () => {
    expect(renderMarkdown('a\nb')).toBe('<p>a<br>b</p>');
  });
});

describe('hostile content around strikethrough and bare URLs', () => {
  const hostile = '<script>alert(1)</script> <img src=x onerror=alert(1)> [go](javascript:alert)';
  const inert = '&lt;script&gt;alert(1)&lt;/script&gt; &lt;img src=x onerror=alert(1)&gt; go';
  it('is inert inside strikethrough', () => {
    expect(renderMarkdown(`~~${hostile}~~`)).toBe(`<p><del>${inert}</del></p>`);
    expect(renderInline('~~javascript:alert(1)~~')).toBe('<del>javascript:alert(1)</del>');
  });
  it('is inert next to a bare URL', () => {
    const a = linked('http://e.com');
    expect(renderMarkdown(`http://e.com ${hostile} http://e.com`)).toBe(`<p>${a} ${inert} ${a}</p>`);
    expect(renderInline('http://e.com<script>')).toBe(`${a}&lt;script&gt;`);
    expect(renderInline('javascript:alert(1) http://e.com')).toBe(`javascript:alert(1) ${a}`);
  });
  it('cannot break out of the href of a bare URL', () => {
    const html = renderInline('http://e.com/"onmouseover="alert(1)');
    expect(html).toBe(linked('http://e.com/&quot;onmouseover=&quot;alert(1)'));
  });
});

describe('large runs of inline marks', () => {
  it('renders 20000 tildes', () => {
    expect(renderMarkdown('~'.repeat(20000))).toBe(`<p>${'~'.repeat(20000)}</p>`);
  });
  it('renders 20000 opening brackets', () => {
    expect(renderMarkdown('['.repeat(20000))).toBe(`<p>${'['.repeat(20000)}</p>`);
  });  it('renders 20000 characters of backtick runs that never close, and of code spans', () => {
    // 199 runs, each of its own length.
    const runs = Array.from({ length: 199 }, (_, i) => '`'.repeat(i + 1)).join('a');
    expect(renderInline(runs)).toBe(runs);
    expect(count(renderInline('`a` '.repeat(5000)), '<code>')).toBe(5000);
  });
});
