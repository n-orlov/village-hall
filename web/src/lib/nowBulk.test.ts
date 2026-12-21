import { describe, expect, it } from 'vitest';
import { Selection } from './selection';
import { BatchRunner } from './batch';
import type { ItemRow } from './attentionView';
import {
  bulkDisabled,
  closeAllLabel,
  headerShown,
  closeItems,
  closeSelectedLabel,
  closeStep,
  CLOSE_RESOLUTIONS,
  confirmLabel,
  DEFAULT_RESOLUTION,
  openCloseConfirm,
  readState,
  withResolution,
  type CloseApi,
} from './nowBulk';
import type { AttentionFilter } from './attention';
import type { Resolution } from './tasks';

const row = (ref: string, title: string): ItemRow => ({ id: ref, title: `${ref} ${title}`, href: `#/t/${ref}`, initiative: 'aa', details: [], actors: [], at: undefined });

class Recorder implements CloseApi {
  calls: Array<[string, Resolution]> = [];
  fail = new Set<string>();
  async close(task: string, resolution: Resolution): Promise<unknown> {
    this.calls.push([task, resolution]);
    if (this.fail.has(task)) throw new Error('409 conflict');
    return {};
  }
}

describe('the listed rows', () => {
  it('lists the ref and the title of each row apart, in the order drawn', () => {
    const confirm = openCloseConfirm([row('aa-2', 'Ship it'), row('bb-1', 'aa-2 is not a prefix here'), row('aa-9', '')]);
    expect(confirm.rows).toEqual([
      { ref: 'aa-2', title: 'Ship it' },
      { ref: 'bb-1', title: 'aa-2 is not a prefix here' },
      { ref: 'aa-9', title: '' },
    ]);
    expect(confirmLabel(confirm)).toBe('Close 3');
  });

  it('keeps a title that does not start with its ref whole', () => {
    expect(openCloseConfirm([{ ...row('aa-2', 'x'), title: 'Other words' }]).rows).toEqual([{ ref: 'aa-2', title: 'Other words' }]);
  });
});

describe('the frozen list', () => {
  it('does not change when the rows it was built from change after a refresh', () => {
    const drawn = [row('aa-1', 'One'), row('aa-2', 'Two')];
    const confirm = openCloseConfirm(drawn);
    drawn.pop();
    drawn.push(row('aa-3', 'Three'));
    drawn[0].title = 'aa-1 Renamed';
    expect(confirm.rows.map((r) => r.ref)).toEqual(['aa-1', 'aa-2']);
    expect(confirm.rows[0].title).toBe('One');
    expect(Object.isFrozen(confirm.rows)).toBe(true);
    expect(Object.isFrozen(confirm.rows[0])).toBe(true);
  });

  it('keeps the same rows when the resolution changes, and the batch closes the frozen refs', async () => {
    const drawn = [row('aa-1', 'One'), row('aa-2', 'Two')];
    const confirm = withResolution(openCloseConfirm(drawn), 'dropped');
    drawn.length = 0;
    expect(confirm.rows.map((r) => r.ref)).toEqual(['aa-1', 'aa-2']);
    const api = new Recorder();
    const selection = new Selection();
    selection.setVisible(['aa-1', 'aa-2']);
    await new BatchRunner().run(closeItems(confirm), closeStep(api, confirm), { selection, verb: 'Closed' });
    expect(api.calls).toEqual([
      ['aa-1', 'dropped'],
      ['aa-2', 'dropped'],
    ]);
  });
});

describe('the request per row', () => {
  it('sends one close per listed row, one after the other in display order, with the chosen resolution', async () => {
    const api = new Recorder();
    const confirm = withResolution(openCloseConfirm([row('aa-3', 'C'), row('aa-1', 'A'), row('bb-2', 'B')]), 'superseded');
    expect(closeItems(confirm)).toEqual([
      { key: 'aa-3', ref: 'aa-3' },
      { key: 'aa-1', ref: 'aa-1' },
      { key: 'bb-2', ref: 'bb-2' },
    ]);
    const selection = new Selection();
    selection.setVisible(['aa-3', 'aa-1', 'bb-2']);
    const result = await new BatchRunner().run(closeItems(confirm), closeStep(api, confirm), { selection, verb: 'Closed' });
    expect(api.calls).toEqual([
      ['aa-3', 'superseded'],
      ['aa-1', 'superseded'],
      ['bb-2', 'superseded'],
    ]);
    expect(result?.summary).toBe('Closed 3');
  });

  it('reports a refused close as failed, keeps going and sends the next row', async () => {
    const api = new Recorder();
    api.fail.add('aa-1');
    const confirm = openCloseConfirm([row('aa-1', 'A'), row('aa-2', 'B')]);
    const selection = new Selection();
    selection.setVisible(['aa-1', 'aa-2']);
    selection.selectAll();
    const result = await new BatchRunner().run(closeItems(confirm), closeStep(api, confirm), { selection, verb: 'Closed' });
    expect(api.calls.map((c) => c[0])).toEqual(['aa-1', 'aa-2']);
    expect(result?.summary).toBe('Closed 1, 1 failed: aa-1 409 conflict');
    expect(selection.keys).toEqual(['aa-1']);
    expect(selection.reason('aa-1')).toBe('409 conflict');
  });
});

describe('the resolution', () => {
  it('defaults to completed', () => {
    expect(DEFAULT_RESOLUTION).toBe('completed');
    expect(openCloseConfirm([row('aa-1', 'A')]).resolution).toBe('completed');
  });

  it('offers completed, dropped, superseded, duplicate in that order', () => {
    expect(CLOSE_RESOLUTIONS.map((r) => r.value)).toEqual(['completed', 'dropped', 'superseded', 'duplicate']);
  });

  it('is one for the whole batch: the step sends the confirm resolution, not a later one', async () => {
    const api = new Recorder();
    const first = openCloseConfirm([row('aa-1', 'A')]);
    const step = closeStep(api, first);
    withResolution(first, 'duplicate');
    await step({ key: 'aa-1', ref: 'aa-1' });
    expect(api.calls).toEqual([['aa-1', 'completed']]);
  });
});

describe('the Close all count', () => {
  it('names the rows shown under the current filters', () => {
    expect(closeAllLabel(4)).toBe('Close all (4)');
    expect(closeAllLabel(1)).toBe('Close all (1)');
    expect(closeSelectedLabel(2)).toBe('Close selected (2)');
  });

  it('counts only the rows drawn under a filter, so the confirm lists those and no hidden one', () => {
    const all = [row('aa-1', 'A'), row('bb-1', 'B'), row('aa-2', 'C')];
    const shown = all.filter((r) => r.id.startsWith('aa-'));
    expect(closeAllLabel(shown.length)).toBe('Close all (2)');
    expect(openCloseConfirm(shown).rows.map((r) => r.ref)).toEqual(['aa-1', 'aa-2']);
  });
});

describe('the disabled flag', () => {
  const idle = { pending: false, failed: false };

  it('is off when the rows answer the filters and no batch runs in the other band', () => {
    expect(bulkDisabled(idle, false)).toBe(false);
  });

  it('is on while a filter read is pending, and the ticked keys stay as they are', () => {
    const selection = new Selection();
    selection.setVisible(['aa-1', 'aa-2', 'aa-3']);
    selection.toggle('aa-2');
    const before = selection.keys;
    expect(bulkDisabled({ pending: true, failed: false }, false)).toBe(true);
    selection.setStale(true);
    selection.selectAll();
    selection.clear();
    expect(selection.keys).toEqual(before);
    expect(selection.actionsEnabled).toBe(false);
  });

  it('is on while a filter read failed with the previous rows drawn, and the ticked keys stay as they are', () => {
    const selection = new Selection();
    selection.setVisible(['aa-1', 'aa-2']);
    selection.toggle('aa-1');
    selection.setStale(true);
    expect(bulkDisabled({ pending: false, failed: true }, false)).toBe(true);
    selection.toggle('aa-2');
    expect(selection.keys).toEqual(['aa-1']);
  });

  it('is on while a batch runs in the Expired leases band, and the ticked keys stay as they are', async () => {
    const done = new Selection();
    done.setVisible(['aa-1', 'aa-2']);
    done.toggle('aa-1');
    const leases = new Selection();
    leases.setVisible(['L1']);
    leases.selectAll();
    const runner = new BatchRunner();
    let gate: () => void = () => undefined;
    let seen: boolean | undefined;
    const running = runner.run(
      [{ key: 'L1', ref: 'L1' }],
      async () => {
        seen = bulkDisabled({ pending: false, failed: false }, runner.running);
        await new Promise<void>((resolve) => (gate = resolve));
      },
      { selection: leases, verb: 'Acknowledged' },
    );
    await Promise.resolve();
    expect(seen).toBe(true);
    expect(bulkDisabled(idleRead(), runner.running)).toBe(true);
    expect(done.keys).toEqual(['aa-1']);
    gate();
    await running;
    expect(bulkDisabled(idleRead(), runner.running)).toBe(false);
    expect(done.keys).toEqual(['aa-1']);
  });

  it('is on when any one of the three holds', () => {
    expect(bulkDisabled({ pending: true, failed: true }, true)).toBe(true);
    expect(bulkDisabled({ pending: false, failed: true }, true)).toBe(true);
    expect(bulkDisabled({ pending: true, failed: false }, true)).toBe(true);
  });
});

describe('the read state of the band', () => {
  const none: AttentionFilter = { initiatives: [], tags: [] };
  const aa: AttentionFilter = { initiatives: ['aa'], tags: [] };

  it('is idle while nothing is drawn yet, whatever is loading', () => {
    expect(readState(aa, undefined, true)).toEqual({ pending: false, failed: false });
    expect(readState(aa, undefined, false)).toEqual({ pending: false, failed: false });
  });

  it('is idle on a live refresh: the rows drawn still answer the filter', () => {
    expect(readState(aa, { initiatives: ['aa'], tags: [] }, true)).toEqual({ pending: false, failed: false });
    expect(readState(aa, aa, false)).toEqual({ pending: false, failed: false });
  });

  it('is pending while a read for another filter is out', () => {
    expect(readState(aa, none, true)).toEqual({ pending: true, failed: false });
  });

  it('is failed once a read for another filter is over and the rows drawn are the previous ones', () => {
    expect(readState(aa, none, false)).toEqual({ pending: false, failed: true });
  });
});

function idleRead() {
  return { pending: false, failed: false };
}

describe('whether the band header actions are drawn', () => {
  it('draws them only for an open band that shows rows', () => {
    expect(headerShown(true, 1)).toBe(true);
    expect(headerShown(true, 40)).toBe(true);
  });

  it('draws none for a collapsed band, however many rows it holds', () => {
    expect(headerShown(false, 1)).toBe(false);
    expect(headerShown(false, 40)).toBe(false);
  });

  it('draws none for an open band without rows', () => {
    expect(headerShown(true, 0)).toBe(false);
    expect(headerShown(false, 0)).toBe(false);
  });
});
