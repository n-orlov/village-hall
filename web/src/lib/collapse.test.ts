import { afterEach, describe, expect, it, vi } from 'vitest';
import { COLLAPSED_LINES, focusIsHidden, isTall, watchTall } from './collapse';

afterEach(() => vi.unstubAllGlobals());

describe('isTall', () => {
  const lineHeight = 22.4;

  it('takes twelve lines, rounded up, as fitting', () => {
    expect(COLLAPSED_LINES).toBe(12);
    expect(isTall(Math.ceil(12 * lineHeight), lineHeight)).toBe(false);
  });

  it('takes anything taller as long', () => {
    expect(isTall(12 * lineHeight + 2, lineHeight)).toBe(true);
    expect(isTall(13 * lineHeight, lineHeight)).toBe(true);
  });
});

describe('watchTall', () => {
  it('reports each measurement of the node as drawn, until destroyed', () => {
    let measure = () => {};
    const observed: unknown[] = [];
    const disconnect = vi.fn();
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(callback: () => void) {
          measure = callback;
        }
        observe(target: unknown) {
          observed.push(target);
        }
        disconnect = disconnect;
      },
    );
    vi.stubGlobal('getComputedStyle', () => ({ lineHeight: '20px' }));
    const node = { offsetHeight: 240 };
    const reports: boolean[] = [];

    const action = watchTall(node as HTMLElement, (tall) => reports.push(tall));
    expect(observed).toEqual([node]);
    measure();
    node.offsetHeight = 260;
    measure();
    expect(reports).toEqual([false, true]);

    expect(disconnect).not.toHaveBeenCalled();
    action.destroy();
    expect(disconnect).toHaveBeenCalledOnce();
  });
});

describe('focusIsHidden', () => {
  const element = (bottom: number, focusVisible = true) =>
    ({ matches: (selector: string) => selector === ':focus-visible' && focusVisible, getBoundingClientRect: () => ({ bottom }) }) as unknown as Element;

  it('is true for keyboard focus below the collapsed box, or cut by its end', () => {
    expect(focusIsHidden(element(400), element(300))).toBe(true);
    expect(focusIsHidden(element(301), element(300))).toBe(true);
  });

  it('is false for something the box shows', () => {
    expect(focusIsHidden(element(120), element(300))).toBe(false);
    expect(focusIsHidden(element(300.25), element(300))).toBe(false);
  });

  it('is false for a pointer’s focus', () => {
    expect(focusIsHidden(element(400, false), element(300))).toBe(false);
  });
});
