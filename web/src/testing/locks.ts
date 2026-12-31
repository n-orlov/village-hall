import type { Locks } from '../lib/visit';

interface Request {
  mode: 'shared' | 'exclusive';
  run: () => Promise<void>;
}

/** One lock: requests are given in their order, as many shared ones together as there are. */
class FakeLock {
  private readonly held = new Set<Request>();
  private readonly queue: Request[] = [];

  add(request: Request): void {
    this.queue.push(request);
    this.give();
  }

  private free({ mode }: Request): boolean {
    return [...this.held].every((held) => held.mode === 'shared' && mode === 'shared');
  }

  private give(): void {
    while (this.queue.slice(0, 1).some((next) => this.free(next))) this.start(this.queue.shift()!);
  }

  private start(request: Request): void {
    this.held.add(request);
    void request.run().then(() => {
      this.held.delete(request);
      this.give();
    });
  }
}

/** The Web Locks of one browser, for tests. */
export function fakeLocks(): Locks {
  const locks = new Map<string, FakeLock>();
  return {
    request: (name, { mode }, granted) => {
      const lock = locks.get(name) ?? new FakeLock();
      locks.set(name, lock);
      return new Promise((resolve) => {
        const run = async () => {
          await Promise.resolve(); // a lock is never given at once
          const result = Promise.resolve(granted());
          resolve(result);
          await result;
        };
        lock.add({ mode, run });
      });
    },
  };
}

/** Comes back when every promise that can go on by itself has. */
export const settled = () => new Promise<void>((resolve) => setTimeout(resolve));
