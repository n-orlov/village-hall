import { describe, expect, it, vi } from 'vitest';
import { linksInNewTab, openInNewTab } from './newTab';

describe('openInNewTab', () => {
  it('marks the description link clicked, and nothing else', () => {
    const link = { target: '' };
    const closest = vi.fn(() => link);
    openInNewTab({ closest });
    expect(closest).toHaveBeenCalledWith('.description a');
    expect(link.target).toBe('_blank');
    expect(() => openInNewTab({ closest: () => null })).not.toThrow();
    expect(() => openInNewTab(null)).not.toThrow();
  });
});

describe('linksInNewTab', () => {
  it('listens for clicks until destroyed', () => {
    const node = new EventTarget();
    const link = { target: '' };
    const click = () => {
      const event = new Event('click');
      Object.defineProperty(event, 'target', { value: { closest: () => link } });
      node.dispatchEvent(event);
    };
    const action = linksInNewTab(node as HTMLElement);
    click();
    expect(link.target).toBe('_blank');
    action.destroy();
    link.target = '';
    click();
    expect(link.target).toBe('');
  });
});
