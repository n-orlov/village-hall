import { describe, expect, it } from 'vitest';
import { DialogStack } from './dialogStack';

describe('DialogStack', () => {
  it('has no top dialog while none is open, and a token that was never pushed is never the top', () => {
    const stack = new DialogStack();
    expect(stack.isTop(Symbol('x'))).toBe(false);
    const a = stack.push();
    expect(stack.isTop(Symbol('x'))).toBe(false);
    expect(stack.isTop(a)).toBe(true);
  });

  it('makes the newest dialog the only top one, and the older one the top again when it closes', () => {
    const stack = new DialogStack();
    const task = stack.push();
    const confirm = stack.push();
    expect(stack.isTop(confirm)).toBe(true);
    expect(stack.isTop(task)).toBe(false);
    stack.remove(confirm);
    expect(stack.isTop(task)).toBe(true);
    expect(stack.isTop(confirm)).toBe(false);
  });

  it('keeps the newest on top when an older dialog closes first', () => {
    const stack = new DialogStack();
    const task = stack.push();
    const confirm = stack.push();
    stack.remove(task);
    expect(stack.isTop(confirm)).toBe(true);
    stack.remove(confirm);
    expect(stack.isTop(confirm)).toBe(false);
    expect(stack.isTop(task)).toBe(false);
  });
});
