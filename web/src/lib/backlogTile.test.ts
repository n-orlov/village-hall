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
