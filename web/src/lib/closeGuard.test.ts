import { describe, expect, it, vi } from 'vitest';
import { CloseGuard } from './closeGuard';

describe('CloseGuard', () => {
  it('closes at once when no form is attached', () => {
    const close = vi.fn();
    const guard = new CloseGuard();
    expect(guard.blocks()).toBe(false);
    expect(guard.request(close)).toBe(true);
    expect(close).toHaveBeenCalledTimes(1);
  });

  it('closes at once on a clean form and never asks', () => {
    const ask = vi.fn();
    const close = vi.fn();
    const guard = new CloseGuard();
    guard.attach({ dirty: () => false, ask });
    expect(guard.blocks()).toBe(false);
    expect(guard.request(close)).toBe(true);
    expect(close).toHaveBeenCalledTimes(1);
    expect(ask).not.toHaveBeenCalled();
  });

  it('asks on a dirty form and does not close', () => {
    const ask = vi.fn();
    const close = vi.fn();
    const guard = new CloseGuard();
    guard.attach({ dirty: () => true, ask });
    expect(guard.blocks()).toBe(true);
    expect(guard.request(close)).toBe(false);
    expect(ask).toHaveBeenCalledTimes(1);
    expect(close).not.toHaveBeenCalled();
  });

  it('reads the dirty test each time, so a form that became clean closes', () => {
    let dirty = true;
    const close = vi.fn();
    const guard = new CloseGuard();
    guard.attach({ dirty: () => dirty, ask: () => undefined });
    expect(guard.request(close)).toBe(false);
    dirty = false;
    expect(guard.request(close)).toBe(true);
  });

  it('detaches only the form it attached', () => {
    const guard = new CloseGuard();
    const first = guard.attach({ dirty: () => true, ask: () => undefined });
    const second = guard.attach({ dirty: () => false, ask: () => undefined });
    first();
    expect(guard.blocks()).toBe(false);
    second();
    const third = guard.attach({ dirty: () => true, ask: () => undefined });
    second();
    expect(guard.blocks()).toBe(true);
    third();
    expect(guard.blocks()).toBe(false);
  });
});
