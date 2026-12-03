import { describe, expect, it, vi } from 'vitest';
import { dialogPushed, PUSHED_FLAG, TASK_REF_MAX, TaskDialogHost, taskFromQuery, withTaskParam, type HostWindow } from './taskDialogHost';

/** A window whose history records what the host does to it. */
function fakeWindow(state: unknown = null) {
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
  const win: HostWindow = {
    history,
    dispatchEvent: (e: Event) => {
      events.push(e.type);
      return true;
    },
  };
  return { win, history, log, events };
}

function setup(state: unknown = null, initial?: string) {
  const w = fakeWindow(state);
  const changed = vi.fn();
  const beforePush = vi.fn();
  const host = new TaskDialogHost(
    { hashFor: (t) => (t === undefined ? '#/timeline' : `#/timeline?task=${t}`), changed, beforePush },
    initial,
    w.win,
  );
  return { ...w, host, changed, beforePush };
}

describe('TaskDialogHost', () => {
  it('open pushes a flagged history entry for the task and tells the view', () => {
    const t = setup();
    t.host.open('board-3');
    expect(t.log).toEqual(['push #/timeline?task=board-3']);
    expect(dialogPushed(t.history.state)).toBe(true);
    expect(t.host.current).toBe('board-3');
    expect(t.changed).toHaveBeenCalledWith('board-3');
    expect(t.beforePush).toHaveBeenCalledOnce();
    expect(t.events).toEqual(['popstate', 'hashchange']); // a script push fires neither itself
  });

  it('close goes Back when the dialog is on a pushed entry', () => {
    const t = setup();
    t.host.open('board-3');
    t.log.length = 0;
    t.host.close();
    expect(t.log).toEqual(['back']);
  });

  it('drops a deep link in place, keeping the entry state, so Back still leaves the view', () => {
    const t = setup({ boardEntry: 'k1' }, 'board-3');
    expect(dialogPushed(t.history.state)).toBe(false);
    t.host.close();
    expect(t.log).toEqual(['replace #/timeline']);
    expect(t.history.state).toEqual({ boardEntry: 'k1' });
    expect(t.host.current).toBeUndefined();
    expect(t.changed).toHaveBeenCalledWith(undefined);
  });

  it('ignores a second open while one is open', () => {
    const t = setup();
    t.host.open('board-3');
    t.log.length = 0;
    t.host.open('board-4');
    expect(t.log).toEqual([]);
    expect(t.host.current).toBe('board-3');
    expect(t.beforePush).toHaveBeenCalledOnce();
    expect(t.changed).toHaveBeenCalledOnce();
  });

  it('follows the history: Back clears the task, Forward names it again, and an unchanged task says nothing', () => {
    const t = setup(null, 'board-3');
    t.host.follow('board-3');
    expect(t.changed).not.toHaveBeenCalled();
    t.host.follow(undefined);
    expect(t.host.current).toBeUndefined();
    t.host.follow('board-3');
    expect(t.changed.mock.calls).toEqual([[undefined], ['board-3']]);
  });

  it('opens again once it has been closed', () => {
    const t = setup(null, 'board-3');
    t.host.close();
    t.host.open('board-4');
    expect(t.host.current).toBe('board-4');
  });
});

describe('the task parameter', () => {
  it('reads a ref, and nothing for a missing, blank or overlong one', () => {
    expect(taskFromQuery('tag=x&task=board-3')).toBe('board-3');
    expect(taskFromQuery('task=%20T-1%20')).toBe('T-1');
    expect(taskFromQuery('tag=x')).toBeUndefined();
    expect(taskFromQuery('task=')).toBeUndefined();
    expect(taskFromQuery(`task=${'x'.repeat(TASK_REF_MAX)}`)).toBe('x'.repeat(TASK_REF_MAX));
    expect(taskFromQuery(`task=${'x'.repeat(TASK_REF_MAX + 1)}`)).toBeUndefined();
  });
  it('is written only when there is a task', () => {
    expect(withTaskParam(new URLSearchParams('tag=x'), 'T-1').toString()).toBe('tag=x&task=T-1');
    expect(withTaskParam(new URLSearchParams('tag=x'), undefined).toString()).toBe('tag=x');
  });
  it('tells a pushed entry by its flag alone', () => {
    expect(dialogPushed({ [PUSHED_FLAG]: true })).toBe(true);
    expect(dialogPushed({ [PUSHED_FLAG]: 'yes' })).toBe(false);
    expect(dialogPushed({ boardEntry: 'k' })).toBe(false);
    expect(dialogPushed(null)).toBe(false);
    expect(dialogPushed('preview')).toBe(false);
  });

  it('Back on a dirty form is undone with Forward, the dialog stays and the form is asked; Back on a clean one closes', () => {
    const t = setup();
    t.host.open('board-3');
    const ask = vi.fn();
    let dirty = true;
    t.host.guard.attach({ dirty: () => dirty, ask });
    t.log.length = 0;
    t.changed.mockClear();
    t.host.follow(undefined);
    expect(t.log).toEqual(['forward']);
    expect(ask).toHaveBeenCalledOnce();
    expect(t.host.current).toBe('board-3');
    expect(t.changed).not.toHaveBeenCalled();
    t.host.follow('board-3'); // the Forward's own hashchange
    expect(t.changed).not.toHaveBeenCalled();
    dirty = false;
    t.host.follow(undefined);
    expect(t.host.current).toBeUndefined();
    expect(t.changed).toHaveBeenCalledWith(undefined);
    expect(ask).toHaveBeenCalledOnce();
  });

  it('a close after Discard goes Back without asking again, though the form is still dirty', () => {
    const t = setup();
    t.host.open('board-3');
    const ask = vi.fn();
    t.host.guard.attach({ dirty: () => true, ask });
    t.log.length = 0;
    t.host.close();
    expect(t.log).toEqual(['back']);
    t.host.follow(undefined);
    expect(t.log).toEqual(['back']);
    expect(ask).not.toHaveBeenCalled();
    expect(t.host.current).toBeUndefined();
  });
});
