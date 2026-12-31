import { describe, expect, it, vi } from 'vitest';
import { fakeIndexedDB } from '../testing/indexedDB';
import { settled } from '../testing/locks';
import { transactionLocks } from './transactionLocks';
import type { Locks } from './visit';

/** A factory whose database is opened and whose one transaction ends as `outcome` says. */
function failingFactory(outcome: 'open' | 'abort', asked: string[] = []): IDBFactory {
  const transaction: { error: Error; objectStore: () => unknown; onabort?: () => void } = {
    error: new Error('AbortError'),
    objectStore: () => ({ count: () => ({}) }),
  };
  const db = {
    transaction: (name: string, mode: string) => {
      asked.push(`${name} ${mode}`);
      setTimeout(() => transaction.onabort?.());
      return transaction;
    },
  };
  const request: { result: unknown; error: Error; onsuccess?: () => void; onerror?: () => void } = { result: db, error: new Error('InvalidStateError') };
  return {
    open: () => {
      setTimeout(() => (outcome === 'open' ? request.onerror?.() : request.onsuccess?.()));
      return request;
    },
  } as unknown as IDBFactory;
}

const lock = (locks: Locks, mode: 'shared' | 'exclusive', done: string[], name: string) =>
  locks.request('vh.visit', { mode }, () => done.push(name));

describe('transactionLocks', () => {
  it('is none where the browser has no IndexedDB, and brief where it has', () => {
    expect(transactionLocks(undefined)).toBeUndefined();
    expect(transactionLocks(fakeIndexedDB())?.brief).toBe(true);
  });

  it('gives each request in the order it was made, over every page of the browser', async () => {
    const factory = fakeIndexedDB();
    const one = transactionLocks(factory)!;
    const other = transactionLocks(factory)!;
    const done: string[] = [];
    await Promise.all([lock(one, 'shared', done, 'first'), lock(other, 'exclusive', done, 'second'), lock(one, 'shared', done, 'third')]);
    expect(done).toEqual(['first', 'second', 'third']);
  });

  it('makes the transaction at once when the database is open, so an exclusive one asked for now comes first', async () => {
    const factory = fakeIndexedDB();
    const signer = transactionLocks(factory)!;
    const other = transactionLocks(factory)!;
    await signer.request('vh.visit', { mode: 'shared' }, () => undefined);
    await other.request('vh.visit', { mode: 'shared' }, () => undefined);
    const done: string[] = [];
    const cleared = lock(signer, 'exclusive', done, 'clear');
    const late = lock(other, 'shared', done, 'save');
    await Promise.all([cleared, late]);
    expect(done).toEqual(['clear', 'save']);
  });

  it('runs a lock held alone in a readwrite transaction and a share in a readonly one, of the database of its name', async () => {
    const asked: string[] = [];
    const locks = transactionLocks(failingFactory('abort', asked))!;
    await expect(locks.request('vh.visit', { mode: 'exclusive' }, vi.fn())).rejects.toThrow('AbortError');
    await expect(locks.request('vh.visit', { mode: 'shared' }, vi.fn())).rejects.toThrow('AbortError');
    expect(asked).toEqual(['vh.visit readwrite', 'vh.visit readonly']);
  });

  it('refuses where the database cannot be opened or the transaction is aborted', async () => {
    const granted = vi.fn();
    await expect(transactionLocks(failingFactory('open'))!.request('vh.visit', { mode: 'shared' }, granted)).rejects.toThrow('InvalidStateError');
    await expect(transactionLocks(failingFactory('abort'))!.request('vh.visit', { mode: 'shared' }, granted)).rejects.toThrow('AbortError');
    const blocked = { open: () => { throw new Error('SecurityError'); } } as unknown as IDBFactory;
    await expect(transactionLocks(blocked)!.request('vh.visit', { mode: 'shared' }, granted)).rejects.toThrow('SecurityError');
    await settled();
    expect(granted).not.toHaveBeenCalled();
  });
});
