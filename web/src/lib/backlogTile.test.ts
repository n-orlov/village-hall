import { describe, expect, it } from 'vitest';
import { HINT_MAX, ownMarks, plainLine, startCommand, startCopyToast, tileHint } from './backlogTile';

describe('tileHint', () => {
  it('is empty for an empty or missing description, or one of blank lines and a bare fence', () => {
    expect(tileHint('')).toBe('');
    expect(tileHint(undefined)).toBe('');
    expect(tileHint('  \n\t\n')).toBe('');
    expect(tileHint('```\n```')).toBe('');
  });

  it('is the first line that has text, as it is written when it has no Markdown', () => {
    expect(tileHint('Fix the login flow')).toBe('Fix the login flow');
    expect(tileHint('\n\n  Second line down  \nthird')).toBe('Second line down');
  });

  it('strips the Markdown: heading, quote, list marker, emphasis, code and links', () => {
    expect(tileHint('# The **big** heading')).toBe('The big heading');
    expect(tileHint('> quoted _text_')).toBe('quoted text');
    expect(tileHint('- [ ] a `code` item')).toBe('a code item');
    expect(tileHint('12. numbered ~~gone~~ item')).toBe('numbered gone item');
    expect(tileHint('See [the docs](https://example.com/x) and ![logo](a.png)')).toBe('See the docs and logo');
  });

  it('drops a heading\'s closing run of #, but keeps a # that no space precedes', () => {
    expect(tileHint('## Build status ##')).toBe('Build status');
    expect(tileHint('# Release   #####   ')).toBe('Release');
    expect(tileHint('### Learn C#')).toBe('Learn C#');
    expect(tileHint('# Issue #42 fixed')).toBe('Issue #42 fixed');
    expect(tileHint('## ##\nafter an empty heading')).toBe('after an empty heading');
    expect(tileHint('### escaped \\###')).toBe('escaped ###');
    expect(tileHint('#hashtag is not a heading')).toBe('#hashtag is not a heading');
  });

  it('keeps a code span\'s content exactly as written, marks and backslashes included', () => {
    expect(tileHint('Run `deploy_prod` now')).toBe('Run deploy_prod now');
    expect(tileHint('`a *b* _c_ [d](e)`')).toBe('a *b* _c_ [d](e)');
    expect(tileHint('`` a ` tick ``')).toBe('a ` tick');
    expect(tileHint('`C:\\path\\*`')).toBe('C:\\path\\*');
    expect(tileHint('an `unclosed tick stays')).toBe('an `unclosed tick stays');
    expect(tileHint('`a` b` c')).toBe('a b` c');
    expect(tileHint('x`` y ` z')).toBe('x`` y ` z');
    expect(tileHint('[the `x_y` flag](https://e.x) on')).toBe('the x_y flag on');
  });

  it('never deletes literal text: an underscore inside a word, a lone star, an escape and an autolink stay', () => {
    expect(tileHint('Rename snake_case_name and __init__ files')).toBe('Rename snake_case_name and init files');
    expect(tileHint('Rename snake_case_name today')).toBe('Rename snake_case_name today');
    expect(tileHint('2 * 3 * 4 is not emphasis')).toBe('2 * 3 * 4 is not emphasis');
    expect(tileHint('A literal \\*star\\* and \\_under\\_')).toBe('A literal *star* and _under_');
    expect(tileHint('See <https://example.com/a_b> now')).toBe('See https://example.com/a_b now');
    expect(tileHint('***both*** and **_nested_**')).toBe('both and nested');
  });

  it('skips a thematic break line as having no text', () => {
    expect(tileHint('---\n* * *\n___\nThe real first line')).toBe('The real first line');
  });

  it('keeps a line that only looks like block Markdown', () => {
    expect(tileHint('~5 minutes left')).toBe('~5 minutes left');
    expect(tileHint('wrap it in ``` marks')).toBe('wrap it in ``` marks');
    expect(tileHint('wait ---')).toBe('wait ---');
    expect(tileHint('---help flag')).toBe('---help flag');
    expect(tileHint('Press #')).toBe('Press #');
  });

  it('strips indented, nested and unspaced block markers', () => {
    expect(tileHint('  ```\nfenced')).toBe('fenced');
    expect(tileHint('#\nunder a bare heading')).toBe('under a bare heading');
    expect(tileHint('- plain item')).toBe('plain item');
    expect(tileHint('-  [x] done thing')).toBe('done thing');
    expect(tileHint('> - quoted item')).toBe('quoted item');
    expect(tileHint('>quoted')).toBe('quoted');
  });

  it('trims one space from each end of a code span only when both ends have one', () => {
    expect(tileHint('a` b `c')).toBe('abc');
    expect(tileHint('a`x y `c')).toBe('ax y c');
    expect(tileHint('a` x y`c')).toBe('a x yc');
  });

  it('keeps underscores that touch a letter or digit on the outer side', () => {
    expect(tileHint('the x__y__ flag')).toBe('the x__y__ flag');
    expect(tileHint('__a__b and __a__1')).toBe('__a__b and __a__1');
    expect(tileHint('_a_b and _a_1')).toBe('_a_b and _a_1');
  });

  it('reads an http autolink and more than ten code spans', () => {
    expect(tileHint('<http://example.com/y>')).toBe('http://example.com/y');
    const spans = Array.from({ length: 12 }, (_, i) => `\`s${i}\``).join(' ');
    expect(tileHint(spans)).toBe(Array.from({ length: 12 }, (_, i) => `s${i}`).join(' '));
  });

  it('uses only the first non-empty line of several', () => {
    expect(tileHint('First line\nSecond line\n\nThird')).toBe('First line');
    expect(tileHint('```go\ncode\n```\nafter the fence')).toBe('code');
  });

  it('is at most 120 characters, with an ellipsis that counts when it was cut', () => {
    const long = 'word '.repeat(60);
    const hint = tileHint(long);
    expect(Array.from(hint)).toHaveLength(HINT_MAX);
    expect(hint.endsWith('…')).toBe(true);
    const exact = 'x'.repeat(HINT_MAX);
    expect(tileHint(exact)).toBe(exact);
    expect(tileHint(`${exact}y`)).toBe(`${'x'.repeat(HINT_MAX - 1)}…`);
  });

  it('drops the space before the ellipsis', () => {
    expect(tileHint(`${'x'.repeat(HINT_MAX - 2)} yyyy`)).toBe(`${'x'.repeat(HINT_MAX - 2)}…`);
  });

  it('counts code points, so a character outside the BMP is never split', () => {
    const hint = tileHint('😀'.repeat(HINT_MAX + 5));
    expect(Array.from(hint)).toHaveLength(HINT_MAX);
    expect(hint).toBe(`${'😀'.repeat(HINT_MAX - 1)}…`);
  });

  it('plainLine collapses runs of spaces', () => {
    expect(plainLine('a    b\t c')).toBe('a b c');
  });
});

describe('startCommand', () => {
  it('is vh start, the ref and the quoted title', () => {
    expect(startCommand('aa-1', 'Fix the login flow')).toBe('vh start aa-1 "Fix the login flow"');
  });

  it('escapes a double quote with a backslash', () => {
    expect(startCommand('aa-2', 'Say "hi" twice')).toBe('vh start aa-2 "Say \\"hi\\" twice"');
  });

  it('escapes a backslash with a backslash, and does it before the quotes', () => {
    expect(startCommand('aa-3', 'C:\\tmp\\x')).toBe('vh start aa-3 "C:\\\\tmp\\\\x"');
    expect(startCommand('aa-4', 'a\\"b')).toBe('vh start aa-4 "a\\\\\\"b"');
  });

  it('leaves single quotes, dollar signs and backticks as they are', () => {
    expect(startCommand('aa-5', "it's $HOME `x`")).toBe('vh start aa-5 "it\'s $HOME `x`"');
  });
});

describe('startCopyToast', () => {
  it('confirms a copy with the command', () => {
    expect(startCopyToast('vh start aa-1 "x"', true)).toBe('Copied: vh start aa-1 "x"');
  });

  it('hints at copying by hand, with the command, when the clipboard refused', () => {
    const toast = startCopyToast('vh start aa-1 "x"', false);
    expect(toast).toContain('by hand');
    expect(toast).toContain('vh start aa-1 "x"');
  });
});

describe('ownMarks', () => {
  it('keeps the task\'s own tags, in order, and drops the initiative\'s and derived ones', () => {
    const marks = [
      { tag: 'a', source: 'task' },
      { tag: 'b', source: 'initiative' },
      { tag: 'c', source: 'actor' },
      { tag: 'd', source: 'task' },
    ] as const;
    expect(ownMarks(marks).map((m) => m.tag)).toEqual(['a', 'd']);
    expect(ownMarks(undefined)).toEqual([]);
  });
});
