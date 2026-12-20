import { describe, expect, it } from 'vitest';
import { BatchRunner } from './batch';
import type { ItemRow } from './attentionView';
import { ackAllLabel, ackDisabled, ackHeading, ackItems, ackSelectedLabel, ackStep, openAckConfirm, type AckApi } from './nowAck';
import { Selection } from './selection';

const lease = (ref: string, task: string, title: string): ItemRow => ({
  id: ref,
  title: `${ref} on ${task} ${title}`,
  href: `#/tasks/${task}`,
  initiative: 'aa',
  details: [],
  actors: [],
  at: undefined,
});

class Recorder implements AckApi {
  calls: string[] = [];
  fail = new Set<string>();
  async acknowledge(ref: string): Promise<unknown> {
    this.calls.push(ref);
    if (this.fail.has(ref)) throw new Error('already acknowledged elsewhere');
    return {};
  }
}

const idle = { pending: false, failed: false };

describe('the acknowledge confirm', () => {
  it('lists the lease, the task and the title of each row apart, in the order drawn', () => {
    const confirm = openAckConfirm([lease('L12', 'aa-2', 'Ship it'), lease('L3', 'bb-1', 'L3 on x is not a prefix'), lease('L4', 'aa-9', '')]);
    expect(confirm.rows).toEqual([
      { lease: 'L12', task: 'aa-2', title: 'Ship it' },
      { lease: 'L3', task: 'bb-1', title: 'L3 on x is not a prefix' },
      { lease: 'L4', task: 'aa-9', title: '' },
    ]);
  });

  it('keeps a title that does not start with its lease whole', () => {
    expect(openAckConfirm([{ ...lease('L1', 'aa-1', 'x'), title: 'Other words' }]).rows).toEqual([{ lease: 'L1', task: 'Other', title: 'words' }]);
    expect(openAckConfirm([{ ...lease('L1', 'aa-1', 'x'), title: 'One' }]).rows).toEqual([{ lease: 'L1', task: 'One', title: '' }]);
  });

  it('asks how many leases, with the count of the rows it lists', () => {
    expect(ackHeading(openAckConfirm([lease('L1', 'aa-1', 'a'), lease('L2', 'aa-2', 'b')]))).toBe('Acknowledge 2 expired leases?');
    expect(ackHeading(openAckConfirm([lease('L1', 'aa-1', 'a'), lease('L2', 'aa-2', 'b'), lease('L3', 'aa-3', 'c')]))).toBe('Acknowledge 3 expired leases?');
    expect(ackHeading(openAckConfirm([lease('L1', 'aa-1', 'a')]))).toBe('Acknowledge 1 expired lease?');
  });

  it('does not change when the rows it was built from change after a refresh', () => {
    const drawn = [lease('L1', 'aa-1', 'One'), lease('L2', 'aa-2', 'Two')];
    const confirm = openAckConfirm(drawn);
    drawn.pop();
    drawn.push(lease('L3', 'aa-3', 'Three'));
    drawn[0].title = 'L1 on aa-1 Renamed';
    expect(confirm.rows.map((r) => r.lease)).toEqual(['L1', 'L2']);
    expect(confirm.rows[0].title).toBe('One');
    expect(Object.isFrozen(confirm.rows)).toBe(true);
    expect(Object.isFrozen(confirm.rows[0])).toBe(true);
    expect(ackItems(confirm)).toEqual([
      { key: 'L1', ref: 'L1' },
      { key: 'L2', ref: 'L2' },
    ]);
  });

  it('sends one acknowledge per row, in the order listed, and reports Acknowledged N', async () => {
    const api = new Recorder();
    const selection = new Selection();
    selection.setVisible(['L1', 'L2', 'L3']);
    selection.selectAll();
    const confirm = openAckConfirm([lease('L1', 'aa-1', 'a'), lease('L2', 'aa-2', 'b'), lease('L3', 'aa-3', 'c')]);
    const result = await new BatchRunner().run(ackItems(confirm), ackStep(api), { selection, verb: 'Acknowledged' });
    expect(api.calls).toEqual(['L1', 'L2', 'L3']);
    expect(result?.summary).toBe('Acknowledged 3');
    expect(selection.count).toBe(0);
  });

  it('keeps a refused lease ticked with its reason and never sends it twice', async () => {
    const api = new Recorder();
    api.fail.add('L2');
    const selection = new Selection();
    selection.setVisible(['L1', 'L2']);
    selection.selectAll();
    const confirm = openAckConfirm([lease('L1', 'aa-1', 'a'), lease('L2', 'aa-2', 'b')]);
    const result = await new BatchRunner().run(ackItems(confirm), ackStep(api), { selection, verb: 'Acknowledged' });
    expect(api.calls).toEqual(['L1', 'L2']);
    expect(result?.summary).toBe('Acknowledged 1, 1 failed: L2 already acknowledged elsewhere');
    expect(selection.keys).toEqual(['L2']);
    expect(selection.reason('L2')).toBe('already acknowledged elsewhere');
  });
});

describe('the labels', () => {
  it('count the rows shown and the keys ticked', () => {
    expect(ackAllLabel(4)).toBe('Acknowledge all (4)');
    expect(ackSelectedLabel(2)).toBe('Acknowledge selected (2)');
  });
});

describe('the disabled flag', () => {
  it('is off while the rows shown answer the filter and no batch runs', () => {
    expect(ackDisabled(idle, false)).toBe(false);
  });

  it('is on while a read for another filter is pending, and the ticked keys stay as they are', () => {
    const selection = new Selection();
    selection.setVisible(['L1', 'L2']);
    selection.toggle('L1');
    expect(ackDisabled({ pending: true, failed: false }, false)).toBe(true);
    selection.setStale(true);
    selection.selectAll();
    selection.clear();
    expect(selection.keys).toEqual(['L1']);
    expect(selection.actionsEnabled).toBe(false);
  });

  it('is on while a read failed with the previous rows drawn', () => {
    expect(ackDisabled({ pending: false, failed: true }, false)).toBe(true);
  });

  it('is on while a batch runs in the Done, not closed band, and off again when it ends', async () => {
    const done = new Selection();
    done.setVisible(['aa-1']);
    done.selectAll();
    const runner = new BatchRunner();
    let gate: () => void = () => undefined;
    let seen: boolean | undefined;
    const running = runner.run(
      [{ key: 'aa-1', ref: 'aa-1' }],
      async () => {
        seen = ackDisabled(idle, runner.running);
        await new Promise<void>((resolve) => (gate = resolve));
      },
      { selection: done, verb: 'Closed' },
    );
    await Promise.resolve();
    expect(seen).toBe(true);
    expect(ackDisabled(idle, runner.running)).toBe(true);
    gate();
    await running;
    expect(ackDisabled(idle, runner.running)).toBe(false);
  });
});
