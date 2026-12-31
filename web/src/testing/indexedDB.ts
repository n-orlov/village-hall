import { fakeLocks } from './locks';

interface Store {
  count: () => { onsuccess?: () => void };
}

/** A transaction of the fake: it holds its lock while its one request is answered, and then completes. */
interface Transaction {
  objectStore: (name: string) => Store;
  oncomplete?: () => void;
}

/**
 * The IndexedDB of one browser, for tests, as far as the locks made of it use it (lib/transactionLocks.ts): a
 * `readwrite` transaction on a database runs alone and `readonly` ones together, in the order they were made.
 */
export function fakeIndexedDB(): IDBFactory {
  const locks = fakeLocks();
  const stores = new Set<string>();

  function transaction(db: string, mode: IDBTransactionMode): Transaction {
    const request: { onsuccess?: () => void } = {};
    const made: Transaction = { objectStore: (name) => store(db, name, request) };
    const lock = { mode: mode === 'readwrite' ? ('exclusive' as const) : ('shared' as const) };
    void locks.request(db, lock, () => request.onsuccess?.()).then(() => made.oncomplete?.());
    return made;
  }

  function store(db: string, name: string, request: { onsuccess?: () => void }): Store {
    if (!stores.has(`${db}/${name}`)) throw new Error('NotFoundError');
    return { count: () => request };
  }

  function open(db: string) {
    const request: { result?: unknown; onupgradeneeded?: () => void; onsuccess?: () => void } = {};
    const events = [() => request.onsuccess?.()];
    // A database that has no store yet is a new one: it is upgraded first.
    if (![...stores].some((store) => store.startsWith(`${db}/`))) events.unshift(() => request.onupgradeneeded?.());
    request.result = {
      createObjectStore: (name: string) => stores.add(`${db}/${name}`),
      transaction: (_name: string, mode: IDBTransactionMode) => transaction(db, mode),
    };
    setTimeout(() => events.forEach((event) => event()));
    return request;
  }

  return { open } as unknown as IDBFactory;
}
