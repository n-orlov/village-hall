import { describe, expect, it, vi } from 'vitest';
import { followViewport, viewportBox, type Viewport } from './visualViewport';

// A 390x844 phone's visual viewport with nothing over it.
const viewport = (changes: Partial<Viewport> = {}): Viewport =>
  Object.assign(new EventTarget(), { offsetTop: 0, offsetLeft: 0, width: 390, height: 844, ...changes });

describe('viewportBox', () => {
  it('covers the whole viewport when nothing is over it', () => {
    expect(viewportBox(viewport())).toEqual({ top: '0px', left: '0px', width: '390px', height: '844px' });
  });

  it('takes a smaller height, as under an on-screen keyboard', () => {
    expect(viewportBox(viewport({ height: 508 }))).toEqual({ top: '0px', left: '0px', width: '390px', height: '508px' });
  });

  it('takes a non-zero offset', () => {
    expect(viewportBox(viewport({ offsetTop: 120, offsetLeft: 8 }))).toEqual({ top: '120px', left: '8px', width: '390px', height: '844px' });
  });

  it('takes a smaller height and an offset together', () => {
    expect(viewportBox(viewport({ offsetTop: 90.5, height: 507.5 }))).toEqual({ top: '90.5px', left: '0px', width: '390px', height: '507.5px' });
  });

  it('says nothing for a browser without a visual viewport', () => {
    expect(viewportBox(null)).toBeUndefined();
    expect(viewportBox(undefined)).toBeUndefined();
  });
});

describe('followViewport', () => {
  it('applies the box at once and on each resize and scroll, saying which was a resize', () => {
    const visual = viewport();
    const apply = vi.fn();
    const stop = followViewport(visual, apply);
    expect(apply).toHaveBeenLastCalledWith({ top: '0px', left: '0px', width: '390px', height: '844px' }, false);

    visual.height = 508;
    visual.dispatchEvent(new Event('resize'));
    expect(apply).toHaveBeenLastCalledWith({ top: '0px', left: '0px', width: '390px', height: '508px' }, true);

    visual.offsetTop = 100;
    visual.dispatchEvent(new Event('scroll'));
    expect(apply).toHaveBeenLastCalledWith({ top: '100px', left: '0px', width: '390px', height: '508px' }, false);
    expect(apply).toHaveBeenCalledTimes(3);

    stop();
    visual.dispatchEvent(new Event('resize'));
    visual.dispatchEvent(new Event('scroll'));
    expect(apply).toHaveBeenCalledTimes(3);
  });

  it('does nothing in a browser without a visual viewport', () => {
    const apply = vi.fn();
    followViewport(null, apply)();
    followViewport(undefined, apply)();
    expect(apply).not.toHaveBeenCalled();
  });
});
