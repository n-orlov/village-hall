import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import { closeSync, mkdirSync, openSync, readFileSync, rmSync } from 'node:fs';
import { createServer } from 'node:net';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';

/** One board server, with the port, the work directory (binary and SQLite store) and the API key it owns. */
export interface WorkerServer {
  port: number;
  baseURL: string;
  work: string;
  apiKey: string;
  stop(): Promise<void>;
}

/** The kernel's local port range: the ports it hands to `listen(0)` and to the source side of every outgoing connection. */
export function ephemeralPorts(): { lo: number; hi: number } {
  const fallback = { lo: 32768, hi: 60999 };
  try {
    const [lo, hi] = readFileSync('/proc/sys/net/ipv4/ip_local_port_range', 'utf8').trim().split(/\s+/).map(Number);
    if (Number.isInteger(lo) && Number.isInteger(hi) && lo > 0 && hi >= lo && hi <= 65535) return { lo, hi };
  } catch {
    // no /proc: the Linux default
  }
  return fallback;
}

// The ports freePort draws from: those below the kernel's ephemeral range lo-hi (from 10000) when it leaves room, else
// those above it.
function reservablePorts({ lo, hi }: { lo: number; hi: number }): [number, number] {
  const floor = 10000;
  return lo - floor >= 1000 ? [floor, lo - 1] : [hi + 1, 65535];
}

// The ports above 1023 that Chromium refuses to open a page on (net::ERR_UNSAFE_PORT).
const browserRefuses = new Set([
  1719, 1720, 1723, 2049, 3659, 4045, 4190, 5060, 5061, 6000, 6566, 6665, 6666, 6667, 6668, 6669, 6679, 6697, 10080,
]);

function isFree(port: number): Promise<boolean> {
  return new Promise((resolve) => {
    const probe = createServer();
    probe.once('error', () => resolve(false));
    probe.listen(port, '127.0.0.1', () => probe.close(() => resolve(true)));
  });
}

/**
 * A free loopback port, one the browser will open, for the board server that serve.sh binds later. A port taken from `listen(0)` is free only
 * until that probe closes, and the kernel gives its ephemeral range to the source side of any outgoing connection on
 * the shared node, so another process can hold it before the server binds it (main build #455). So the port is drawn
 * from outside that range and checked free when it is chosen. The workers are separate processes: each port is also
 * claimed with a directory made under the run's directory (`mkdir` fails when it exists), so two workers never draw
 * the same one. The claims go with the run's directory when the run ends.
 */
export async function freePort([first, last] = reservablePorts(ephemeralPorts())): Promise<number> {
  if (last < first) throw new Error("the kernel's ephemeral port range leaves no port to reserve");
  const claims = join(runDir(), 'ports');
  mkdirSync(claims, { recursive: true });
  for (let attempt = 0; attempt < 256; attempt++) {
    const port = first + Math.floor(Math.random() * (last - first + 1));
    if (browserRefuses.has(port)) continue;
    try {
      mkdirSync(join(claims, String(port)));
    } catch {
      continue; // another worker holds it
    }
    if (await isFree(port)) return port;
    // something else on the node holds it: the claim stays, so it is not drawn again
  }
  throw new Error('no free loopback port outside the ephemeral range');
}

// The environment a board process runs in: nothing from the caller's BOARD_* or VH_* leaks in.
function cleanEnv(extra: NodeJS.ProcessEnv): NodeJS.ProcessEnv {
  const env: NodeJS.ProcessEnv = {};
  for (const [name, value] of Object.entries(process.env)) {
    if (!name.startsWith('BOARD_') && !name.startsWith('VH_')) env[name] = value;
  }
  return { ...env, ...extra };
}

async function healthy(baseURL: string): Promise<boolean> {
  try {
    return (await fetch(`${baseURL}/healthz`)).status === 200;
  } catch {
    return false;
  }
}

/** The directory every worker's own directory is made under: one per run, removed by run-dir-reporter.ts when the run ends. */
export function runDir(): string {
  const dir = process.env.E2E_RUN_DIR;
  if (!dir) throw new Error('E2E_RUN_DIR is not set (playwright.config.ts sets it, run-dir-reporter.ts removes it)');
  return dir;
}

/**
 * Mints a key named `name` on the server under `work` with the `vh admin keys create` an operator runs, as a
 * delegate with `role`: `operator` for specs that are not about access, `admin` where a spec manages keys through
 * the key. Then reads the key's row back and fails unless it holds that grant. Only a key with an owner takes it,
 * so the server must have started once.
 */
export function mintKey(work: string, name: string, role: 'operator' | 'admin'): string {
  const db = join(work, 'board.db');
  const out = execFileSync(join(work, 'vh'), ['admin', 'keys', 'create', name, '--role', role, '--delegate'], {
    env: cleanEnv({ BOARD_DB_URL: `sqlite://${db}` }),
    encoding: 'utf8',
  });
  const key = out.trim().split(/\s+/).pop() ?? '';
  if (!/^brd_[0-9a-z]{52}$/.test(key)) throw new Error('vh admin keys create did not print a key');
  const store = new DatabaseSync(db);
  try {
    store.exec('PRAGMA busy_timeout = 10000');
    const row = store.prepare('SELECT role, delegate FROM api_keys WHERE name = ?').get(name);
    if (row?.role !== role || row.delegate !== 1) {
      throw new Error(`the key ${name} is role ${row?.role} delegate ${row?.delegate}, want role ${role} delegate 1`);
    }
  } finally {
    store.close();
  }
  return key;
}

/**
 * Starts one real board server under `work` with serve.sh (the script that builds and serves the real binary): the
 * binary built from this checkout, a freshly migrated SQLite store, the mock OIDC provider, a free port. Then mints
 * this server's own API key (`mintKey`: an operator's delegate) against this server's own store.
 */
export async function startServer(work: string): Promise<WorkerServer> {
  mkdirSync(work, { recursive: true });
  const port = await freePort();
  const baseURL = `http://127.0.0.1:${port}`;
  const logPath = join(work, 'serve.log');
  const log = openSync(logPath, 'a');
  const child: ChildProcess = spawn('sh', [join(import.meta.dirname, 'serve.sh')], {
    env: cleanEnv({ E2E_PORT: String(port), E2E_WORK: work }),
    stdio: ['ignore', log, log],
  });
  closeSync(log);
  let exited = false;
  const exit = new Promise<void>((resolve) => {
    child.once('exit', () => {
      exited = true;
      resolve();
    });
  });
  const stop = async (): Promise<void> => {
    if (!exited) child.kill('SIGTERM');
    await exit;
    rmSync(work, { recursive: true, force: true });
  };
  const tail = () => readFileSync(logPath, 'utf8').split('\n').slice(-20).join('\n');
  try {
    // Building the binary is part of the start; a cold Go cache is the slow case.
    const until = Date.now() + 150_000;
    while (!(await healthy(baseURL))) {
      if (exited) throw new Error(`the board server for ${work} exited before it was up:\n${tail()}`);
      if (Date.now() > until) throw new Error(`the board server for ${work} was not up on ${baseURL} in time:\n${tail()}`);
      await new Promise((resolve) => setTimeout(resolve, 200));
    }
    const apiKey = mintKey(work, 'e2e', 'operator');
    return { port, baseURL, work, apiKey, stop };
  } catch (error) {
    await stop();
    throw error;
  }
}

/** A directory for worker number `index` under the run's directory. */
export function workerDir(index: number): string {
  return join(runDir(), `worker-${index}`);
}

