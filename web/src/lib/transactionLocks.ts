// The stand-in for Web Locks on a page that has none (a plain http page is no secure context), made of IndexedDB: over
// every tab of the browser it runs a `readwrite` transaction alone and `readonly` ones together, in the order they were
// made. A transaction ends by itself, so a lock of these lasts only as long as `granted` runs. Each lock is a database
// of its name with one store of that name, which holds nothing.

import type { Locks } from './visit';

function open(factory: IDBFactory, name: string): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const request = factory.open(name);
    request.onupgradeneeded = () => request.result.createObjectStore(name);
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

/** Runs `granted` in a transaction of its own: the request for the count only gives it a moment inside. */
function run(db: IDBDatabase, name: string, mode: IDBTransactionMode, granted: () => unknown): Promise<void> {
  return new Promise((resolve, reject) => {
    const transaction = db.transaction(name, mode);
    transaction.objectStore(name).count().onsuccess = () => granted();
    transaction.oncomplete = () => resolve();
    transaction.onabort = () => reject(transaction.error);
  });
}

/** The locks of this factory; none where the browser has no IndexedDB. A request is refused where it cannot be used. */
export function transactionLocks(factory: IDBFactory | undefined): Locks | undefined {
  if (!factory) return undefined;
  const opened = new Map<string, IDBDatabase>();
  return {
    brief: true,
    async request(name, { mode }, granted) {
      // With the database open the transaction is made at once, so it keeps its place among the requests.
      const db = opened.get(name) ?? (await open(factory, name));
      opened.set(name, db);
      await run(db, name, mode === 'exclusive' ? 'readwrite' : 'readonly', granted);
    },
  };
}
