import { describe, expect, it } from 'vitest';
import { BatchRunner } from './batch';
import { BAR_ROOM_PROPERTY, BarRoom, actionsDisabled, barProgress, barRoomValue, barShown, clearDisabled, clearSelection, countLabel, progressLabel } from './bulkBar';
import { Selection } from './selection';

function ticked(): Selection {
  const s = new Selection();
  s.setVisible(['a', 'b', 'c']);
  s.toggle('a');
  s.toggle('b');
  return s;
}

describe('bulk bar labels', () => {
  it('words the count', () => {
    expect(countLabel(0)).toBe('0 selected');
    expect(countLabel(1)).toBe('1 selected');
    expect(countLabel(11)).toBe('11 selected');
  });

  it('words the progress', () => {
    expect(progressLabel('Closing', 3, 11)).toBe('Closing 3 of 11');
    expect(progressLabel('Acknowledging', 1, 1)).toBe('Acknowledging 1 of 1');
  });
});

describe('bulk bar progress', () => {
  it('shows the progress of its own batch only, and none when idle', async () => {
    const runner = new BatchRunner();
    const done = ticked();
    const expired = ticked();
    expect(barProgress(runner, expired, 'Acknowledging')).toBe('');
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => (release = r));
    const run = runner.run(
      [
        { key: 'a', ref: 'lease-1' },
        { key: 'b', ref: 'lease-2' },
      ],
      async () => gate,
      { selection: expired, verb: 'Acknowledged' },
    );
    expect(barProgress(runner, expired, 'Acknowledging')).toBe('Acknowledging 1 of 2');
    expect(barProgress(runner, done, 'Closing')).toBe('');
    release();
    await run;
    expect(barProgress(runner, expired, 'Acknowledging')).toBe('');
    expect(barProgress(runner, done, 'Closing')).toBe('');
  });
});

describe('bulk bar guards', () => {
  it('is shown only with a tick and an open band', () => {
    expect(barShown(0, false)).toBe(false);
    expect(barShown(1, false)).toBe(true);
    expect(barShown(1, true)).toBe(false);
    expect(barShown(0, true)).toBe(false);
  });

  it('turns the buttons off while running or stale, and only then', () => {
    expect(actionsDisabled(false, false)).toBe(false);
    expect(actionsDisabled(true, false)).toBe(true);
    expect(actionsDisabled(false, true)).toBe(true);
    expect(actionsDisabled(true, true)).toBe(true);
  });

  it('turns Clear selection off while running or stale, and only then', () => {
    expect(clearDisabled(false, false)).toBe(false);
    expect(clearDisabled(true, false)).toBe(true);
    expect(clearDisabled(false, true)).toBe(true);
  });
});

describe('clear handler', () => {
  it('clears an idle, fresh selection', () => {
    const s = ticked();
    clearSelection(s, false);
    expect(s.keys).toEqual([]);
  });

  it('leaves the ticked keys alone while stale', () => {
    const s = ticked();
    s.setStale(true);
    clearSelection(s, false);
    s.setStale(false);
    expect(s.keys).toEqual(['a', 'b']);
  });

  it('leaves the ticked keys alone while a batch runs', () => {
    const s = ticked();
    clearSelection(s, true);
    expect(s.keys).toEqual(['a', 'b']);
  });
});

describe('bar room above the bulk bars', () => {
  function room() {
    const written: number[] = [];
    return { r: new BarRoom((px) => written.push(px)), written };
  }

  it('is 0 with no bar, and writes nothing until a bar shows', () => {
    const { r, written } = room();
    expect(r.tallest).toBe(0);
    r.drop({});
    expect(written).toEqual([]);
  });

  it('is the height of the one bar shown, and 0 again when it goes', () => {
    const { r, written } = room();
    const bar = {};
    r.set(bar, 112);
    expect(r.tallest).toBe(112);
    r.drop(bar);
    expect(r.tallest).toBe(0);
    expect(written).toEqual([112, 0]);
  });

  it('is the tallest of several bars, and follows a bar that grows, shrinks or goes', () => {
    const { r, written } = room();
    const done = {};
    const expired = {};
    r.set(done, 60);
    r.set(expired, 104);
    expect(r.tallest).toBe(104);
    r.set(done, 150);
    expect(r.tallest).toBe(150);
    r.set(done, 50);
    expect(r.tallest).toBe(104);
    r.drop(expired);
    expect(r.tallest).toBe(50);
    expect(written).toEqual([60, 104, 150, 104, 50]);
  });

  it('writes only when the room changes', () => {
    const { r, written } = room();
    const a = {};
    const b = {};
    r.set(a, 80);
    r.set(a, 80);
    r.set(b, 40);
    r.drop(b);
    r.drop(b);
    expect(written).toEqual([80]);
  });

  it('counts a bar not yet measured, a negative or a non-finite height as 0', () => {
    const { r, written } = room();
    const a = {};
    r.set(a, 0);
    r.set({}, -5);
    r.set({}, Number.NaN);
    r.set({}, Number.POSITIVE_INFINITY);
    expect(r.tallest).toBe(0);
    expect(written).toEqual([]);
    r.set(a, 1);
    expect(written).toEqual([1]);
  });

  it('names the property the toast reads and words its value in px', () => {
    expect(BAR_ROOM_PROPERTY).toBe('--bulk-bar-room');
    expect(barRoomValue(0)).toBe('0px');
    expect(barRoomValue(112.5)).toBe('112.5px');
  });
});
