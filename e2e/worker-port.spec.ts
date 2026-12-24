import { readFileSync } from 'node:fs';
import { expect, test } from './fixtures';
import { freePort } from './worker-server';

// The board server's port is drawn here and bound later by serve.sh. A port taken from listen(0) lies in the kernel's
// ephemeral range, where any outgoing connection on the shared node can take it between the draw and the bind (main
// build #455), so the draw must come from outside that range.
test("freePort draws a free port outside the kernel's ephemeral range", async () => {
  const [lo, hi] = readFileSync('/proc/sys/net/ipv4/ip_local_port_range', 'utf8').trim().split(/\s+/).map(Number);
  expect(Number.isInteger(lo) && Number.isInteger(hi)).toBe(true);
  const seen = new Set<number>();
  for (let i = 0; i < 50; i++) {
    const port = await freePort();
    expect(port, 'a fixed port, not the 0 that asks the kernel for an ephemeral one').toBeGreaterThanOrEqual(1024);
    expect(port <= 65535 && (port < lo || port > hi), `port ${port} must be outside the ephemeral range ${lo}-${hi}`).toBe(true);
    expect(seen.has(port), `port ${port} was handed out twice`).toBe(false);
    seen.add(port);
  }
});

// A port Chromium refuses to open (net::ERR_UNSAFE_PORT) is never drawn: the specs' pages are served from it.
test('freePort never draws a port the browser refuses', async () => {
  await expect(freePort([10080, 10080])).rejects.toThrow('no free loopback port');
});
