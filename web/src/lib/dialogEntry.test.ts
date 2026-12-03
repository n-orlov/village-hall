import { describe, expect, it, vi } from 'vitest';
import { DialogEntry, entryFlagged, type EntryWindow } from './dialogEntry';

/** A window whose history records what the entry does to it; `pop` stands for the browser moving to another entry. */
function setup(state: unknown = { boardEntry: 'k0' }) {
  const log: string[] = [];
  const events: string[] = [];
  const history = {
    state,
    replaceState(data: unknown, _unused: string, url?: string) {
      history.state = data;
      log.push(`replace ${url ?? ''}`);
    },
    pushState(data: unknown, _unused: string, url?: string) {
      history.state = data;
      log.push(`push ${url ?? ''}`);
    },
    back: () => log.push('back'),
    forward: () => log.push('forward'),
  };
  const win: EntryWindow = {
    history,
    location: { hash: '#/t/board-3' },
    dispatchEvent: (e: Event) => {
      events.push(e.type);
      return true;
    },
  };
  const changed = vi.fn();
  const entry = new DialogEntry('edit', changed, win);
  const pop = (to: unknown) => {
    history.state = to;
    entry.follow();
  };
  return { win, history, log, events, changed, entry, pop };
}

/** Attaches a form whose dirtiness the test sets, and counts how often it is asked. */
function attach(entry: DialogEntry) {
  const form = { isDirty: false, asked: 0 };
  entry.guard.attach({ dirty: () => form.isDirty, ask: () => form.asked++ });
  return form;
}

describe('entryFlagged', () => {
  it('is true only for a state object carrying the flag as true', () => {
    expect(entryFlagged({ edit: true }, 'edit')).toBe(true);
    expect(entryFlagged({ edit: 'yes' }, 'edit')).toBe(false);
    expect(entryFlagged({ preview: true }, 'edit')).toBe(false);
    expect(entryFlagged(null, 'edit')).toBe(false);
    expect(entryFlagged('edit', 'edit')).toBe(false);
  });
});

describe('DialogEntry', () => {
  it('show pushes a flagged copy of the entry at the same fragment and opens the dialog', () => {
    const t = setup();
    expect(t.entry.open).toBe(false);
    t.entry.show();
    expect(t.log).toEqual(['push #/t/board-3']);
    expect(entryFlagged(t.history.state, 'edit')).toBe(true);
    expect(t.entry.open).toBe(true);
    expect(t.changed).toHaveBeenCalledExactlyOnceWith(true);
    expect(t.events).toEqual(['popstate', 'hashchange']);
  });

  it('ignores a second show while open', () => {
    const t = setup();
    t.entry.show();
    t.entry.show();
    expect(t.log).toEqual(['push #/t/board-3']);
    expect(t.changed).toHaveBeenCalledOnce();
  });

  it('the push it makes itself (its own popstate) does not close the dialog', () => {
    const t = setup();
    t.entry.show();
    t.entry.follow();
    expect(t.entry.open).toBe(true);
    expect(t.changed).toHaveBeenCalledOnce();
  });

  it('close goes Back from its own entry, and the Back it made closes the dialog without asking a dirty form', () => {
    const t = setup();
    const form = attach(t.entry);
    t.entry.show();
    form.isDirty = true;
    t.log.length = 0;
    t.entry.close();
    expect(t.log).toEqual(['back']);
    expect(t.entry.open).toBe(true);
    t.pop({ boardEntry: 'k0' });
    expect(form.asked).toBe(0);
    expect(t.log).toEqual(['back']);
    expect(t.entry.open).toBe(false);
    expect(t.changed).toHaveBeenLastCalledWith(false);
  });

  it('close off its own entry closes at once', () => {
    const t = setup();
    t.entry.show();
    t.history.state = { boardEntry: 'k9' };
    t.log.length = 0;
    t.entry.close();
    expect(t.log).toEqual([]);
    expect(t.entry.open).toBe(false);
    expect(t.changed).toHaveBeenLastCalledWith(false);
  });

  it('close while closed does nothing', () => {
    const t = setup();
    t.entry.close();
    expect(t.log).toEqual([]);
    expect(t.changed).not.toHaveBeenCalled();
  });

  it('Back on a clean form closes the dialog at once', () => {
    const t = setup();
    const form = attach(t.entry);
    t.entry.show();
    t.log.length = 0;
    t.pop({ boardEntry: 'k0' });
    expect(form.asked).toBe(0);
    expect(t.log).toEqual([]);
    expect(t.entry.open).toBe(false);
    expect(t.changed).toHaveBeenLastCalledWith(false);
  });

  it('Back on a dirty form goes Forward to the dialog entry again and asks, keeping the dialog open', () => {
    const t = setup();
    const form = attach(t.entry);
    t.entry.show();
    form.isDirty = true;
    t.log.length = 0;
    t.pop({ boardEntry: 'k0' });
    expect(t.log).toEqual(['forward']);
    expect(form.asked).toBe(1);
    expect(t.entry.open).toBe(true);
    expect(t.changed).toHaveBeenCalledOnce();
    // The Forward lands on the dialog's own entry: nothing changes.
    t.pop({ edit: true, boardEntry: 'k1' });
    expect(t.entry.open).toBe(true);
    expect(form.asked).toBe(1);
    // Discard then closes through `close`, whose Back is not asked again.
    t.entry.close();
    t.pop({ boardEntry: 'k0' });
    expect(form.asked).toBe(1);
    expect(t.entry.open).toBe(false);
  });

  it('Forward back onto a stale dialog entry does not open the dialog again', () => {
    const t = setup();
    t.entry.show();
    t.pop({ boardEntry: 'k0' });
    t.pop({ edit: true, boardEntry: 'k1' });
    expect(t.entry.open).toBe(false);
    expect(t.changed).toHaveBeenCalledTimes(2);
  });

  it('a fresh show after a close is not treated as leaving', () => {
    const t = setup();
    const form = attach(t.entry);
    t.entry.show();
    t.entry.close(); // the Back it made is lost (never popped)
    t.history.state = { boardEntry: 'k0' };
    t.entry.follow();
    t.entry.show();
    form.isDirty = true;
    t.log.length = 0;
    t.pop({ boardEntry: 'k0' });
    expect(t.log).toEqual(['forward']);
    expect(form.asked).toBe(1);
  });
});
