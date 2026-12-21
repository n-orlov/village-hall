import { expect, type APIRequestContext, type Page } from '@playwright/test';
import { test } from './fixtures';
import { actorApi, created } from './now';
import { layoutViewports } from './viewports';

// The Backlog acts on a selection of tiles (PRD R8, SPEC 11): a checkbox on each tile, a select-all in each initiative group, shift
// ranges inside a group, and the bulk bar with To top (n), To bottom (n) and Close (n). The ticked work tiles of a group move as a block
// in their current order (one POST /move each, To top from last to first), the new order shows at once and survives a reload; Close
// asks for one resolution. Each test seeds initiatives of its own and scopes the Backlog to them, so the shared board is left alone.
const FIVE_SECONDS = { timeout: 5000 };

interface Tile {
  ref: string;
  title: string;
}

async function initiative(api: APIRequestContext, slug: string): Promise<void> {
  await created(api, '/api/v1/initiatives', { slug, title: `Bulk ${slug}` });
}

/** Tasks titled `<prefix> 1` to `<prefix> n`, in creation order, which is the order the group shows. */
async function seed(api: APIRequestContext, slug: string, n: number, prefix = 'Tile'): Promise<Tile[]> {
  const tiles: Tile[] = [];
  for (let i = 1; i <= n; i++) {
    const title = `${prefix} ${i}`;
    tiles.push({ ref: (await created(api, '/api/v1/tasks', { initiative: slug, title })).ref, title });
  }
  return tiles;
}

async function detail(api: APIRequestContext, ref: string) {
  return (await (await api.get(`/api/v1/tasks/${ref}`)).json()) as { status: string; resolution?: string; live_leases: { ref: string }[] };
}

const group = (page: Page, slug: string) => page.locator(`[data-testid=backlog-group][data-initiative="${slug}"]`);
const box = (page: Page, tile: Tile) => page.getByRole('checkbox', { name: `Select ${tile.title}`, exact: true });
const bar = (page: Page, label: string) => page.getByTestId('bulk-bar').getByRole('button', { name: label, exact: true });
const toast = (page: Page) => page.getByTestId('toast');
const order = (page: Page, slug: string) =>
  group(page, slug)
    .locator('[data-testid=backlog-tile]')
    .evaluateAll((tiles) => tiles.map((t) => t.getAttribute('data-ref')));
const expectOrder = (page: Page, slug: string, tiles: Tile[]) =>
  expect.poll(() => order(page, slug), FIVE_SECONDS).toEqual(tiles.map((t) => t.ref));

/** The Backlog scoped to the initiatives, showing every one of them. */
async function open(page: Page, ...slugs: string[]) {
  await page.goto(`/#/backlog?${slugs.map((s) => `initiative=${s}`).join('&')}&notready=1`);
  for (const slug of slugs) await expect(group(page, slug)).toBeVisible(FIVE_SECONDS);
}

async function tick(page: Page, ...tiles: Tile[]) {
  for (const tile of tiles) await box(page, tile).check();
  await expect(page.getByTestId('bulk-count')).toHaveText(`${tiles.length} selected`);
}

/** Records the request path and body of each POST /move or /close the page sends; `answer` may replace the answer of one. */
async function record(page: Page, endpoint: 'move' | 'close', answer?: (ref: string) => { status: number; detail: string } | undefined) {
  const seen: { ref: string; body: string }[] = [];
  let inFlight = 0;
  let overlapped = false;
  await page.route(`**/api/v1/tasks/*/${endpoint}`, async (route) => {
    const ref = new URL(route.request().url()).pathname.split('/').slice(-2)[0];
    seen.push({ ref, body: route.request().postData() ?? '' });
    overlapped ||= inFlight > 0;
    inFlight++;
    try {
      const refused = answer?.(ref);
      if (refused === undefined) {
        await route.fulfill({ response: await route.fetch() });
      } else {
        await route.fulfill({
          status: refused.status,
          contentType: 'application/problem+json',
          body: JSON.stringify({ type: 'about:blank', title: 'Conflict', status: refused.status, detail: refused.detail, next: 'Read what exists, or choose another name.' }),
        });
      }
    } finally {
      inFlight--;
    }
  });
  return { seen, overlapped: () => overlapped };
}

for (const vp of layoutViewports) {
  test.describe(`Backlog bulk at ${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size, hasTouch: vp.name === 'phone' });

    test('To top of three non-adjacent tiles puts them first in their order, sends one request each from last to first, and survives a reload', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-bb-${vp.name}-top`;
      const api = await actorApi(playwright, baseURL, 'bb-top');
      await initiative(api, slug);
      const [t1, t2, t3, t4, t5, t6] = await seed(api, slug, 6);
      const requests = await record(page, 'move');
      await open(page, slug);
      await expectOrder(page, slug, [t1, t2, t3, t4, t5, t6]);
      await tick(page, t2, t4, t6);
      await bar(page, 'To top (3)').click();
      await expect(toast(page)).toHaveText('Moved 3', FIVE_SECONDS);
      await expectOrder(page, slug, [t2, t4, t6, t1, t3, t5]);
      expect(requests.seen).toEqual([t6, t4, t2].map((t) => ({ ref: t.ref, body: '{"top":true}' })));
      expect(requests.overlapped(), 'a request was sent before the previous one was answered').toBe(false);
      await expect(page.getByTestId('bulk-bar')).toBeHidden(FIVE_SECONDS);
      await page.reload();
      await expectOrder(page, slug, [t2, t4, t6, t1, t3, t5]);
      await api.dispose();
    });

    test('To bottom of three non-adjacent tiles puts them last in their order, sends one request each from first to last, and survives a reload', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-bb-${vp.name}-bottom`;
      const api = await actorApi(playwright, baseURL, 'bb-bottom');
      await initiative(api, slug);
      const [t1, t2, t3, t4, t5, t6] = await seed(api, slug, 6);
      const requests = await record(page, 'move');
      await open(page, slug);
      await expectOrder(page, slug, [t1, t2, t3, t4, t5, t6]);
      await tick(page, t1, t3, t5);
      await bar(page, 'To bottom (3)').click();
      await expect(toast(page)).toHaveText('Moved 3', FIVE_SECONDS);
      await expectOrder(page, slug, [t2, t4, t6, t1, t3, t5]);
      expect(requests.seen).toEqual([t1, t3, t5].map((t) => ({ ref: t.ref, body: '{"bottom":true}' })));
      expect(requests.overlapped(), 'a request was sent before the previous one was answered').toBe(false);
      await page.reload();
      await expectOrder(page, slug, [t2, t4, t6, t1, t3, t5]);
      await api.dispose();
    });

    for (const [action, ticked, moved] of [
      ['To top (3)', [1, 3, 5], [1, 3, 5, 0, 2, 4]],
      ['To bottom (3)', [0, 2, 4], [1, 3, 5, 0, 2, 4]],
    ] as const) {
      test(`${action} draws the whole block in its new place before the first request is answered`, async ({ page, playwright, baseURL }) => {
        const slug = `e2e-bb-${vp.name}-held-${action.startsWith('To top') ? 'top' : 'bottom'}`;
        const api = await actorApi(playwright, baseURL, 'bb-held');
        await initiative(api, slug);
        const tiles = await seed(api, slug, 6);
        let release: () => void = () => undefined;
        const held = new Promise<void>((resolve) => (release = resolve));
        let sent = 0;
        await page.route('**/api/v1/tasks/*/move', async (route) => {
          sent++;
          if (sent === 1) await held; // the first request stays out until the block was seen
          await route.fulfill({ response: await route.fetch() });
        });
        await open(page, slug);
        await expectOrder(page, slug, tiles);
        await tick(page, ...ticked.map((i) => tiles[i]!));
        await bar(page, action).click();
        await expect.poll(() => sent, FIVE_SECONDS).toBe(1);
        await expectOrder(page, slug, moved.map((i) => tiles[i]!)); // the whole block, with one request out and none answered
        expect(sent).toBe(1);
        release();
        await expect(toast(page)).toHaveText('Moved 3', FIVE_SECONDS);
        await expectOrder(page, slug, moved.map((i) => tiles[i]!));
        expect(sent).toBe(3);
        await api.dispose();
      });
    }

    test('a bulk close of two sends two close requests one after the other in tile order, neither twice, and the tiles leave', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-bb-${vp.name}-close`;
      const api = await actorApi(playwright, baseURL, 'bb-closer');
      await initiative(api, slug);
      const [t1, t2, t3] = await seed(api, slug, 3);
      const requests = await record(page, 'close');
      await open(page, slug);
      await tick(page, t3, t1); // ticked in the other order: the batch still runs in tile order
      await bar(page, 'Close (2)').click();
      const dialog = page.getByRole('dialog', { name: 'Close 2 tasks' });
      await expect(dialog.getByTestId('bulk-confirm-row')).toHaveCount(2);
      await dialog.getByRole('combobox', { name: 'Resolution' }).selectOption('dropped');
      await dialog.getByRole('button', { name: 'Close 2', exact: true }).click();
      await expect(toast(page)).toHaveText('Closed 2', FIVE_SECONDS);
      expect(requests.seen.map((r) => r.ref)).toEqual([t1.ref, t3.ref]);
      expect(requests.seen.map((r) => JSON.parse(r.body))).toEqual([{ resolution: 'dropped' }, { resolution: 'dropped' }]);
      expect(requests.overlapped(), 'a request was sent before the previous one was answered').toBe(false);
      await expectOrder(page, slug, [t2]);
      for (const tile of [t1, t3]) expect(await detail(api, tile.ref)).toMatchObject({ status: 'closed', resolution: 'dropped' });
      expect((await detail(api, t2.ref)).status).toBe('open');
      await expect(page.getByTestId('bulk-bar')).toBeHidden(FIVE_SECONDS);
      await api.dispose();
    });

    test('a close of a tile another actor holds a live lease on lists the lease line in the confirm and ends the lease', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-bb-${vp.name}-lease`;
      const api = await actorApi(playwright, baseURL, 'bb-lessor');
      const holder = await actorApi(playwright, baseURL, 'bb-holder');
      await initiative(api, slug);
      const [t1, t2] = await seed(api, slug, 2);
      const live = ((await created(holder, '/api/v1/leases', { task: t1.ref, intent: 'in the middle of it' })) as unknown as { lease: { ref: string } }).lease.ref;
      await open(page, slug);
      await tick(page, t1, t2);
      await bar(page, 'Close (2)').click();
      const dialog = page.getByRole('dialog', { name: 'Close 2 tasks' });
      await expect(dialog.getByTestId('bulk-lease-line')).toHaveText([`ends lease ${live} of bb-holder: in the middle of it`]);
      await dialog.getByRole('button', { name: 'Close 2', exact: true }).click();
      await expect(toast(page)).toHaveText('Closed 2', FIVE_SECONDS);
      expect(((await (await api.get(`/api/v1/leases/${live}`)).json()) as { state: string }).state).toBe('ended');
      await api.dispose();
      await holder.dispose();
    });

    test('a refusal on the middle tile\'s move leaves the other two moved and the middle one ticked with its error', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-bb-${vp.name}-refuse`;
      const api = await actorApi(playwright, baseURL, 'bb-refuser');
      await initiative(api, slug);
      const [t1, t2, t3, t4, t5] = await seed(api, slug, 5);
      const requests = await record(page, 'move', (ref) => (ref === t3.ref ? { status: 409, detail: 'moved elsewhere' } : undefined));
      await open(page, slug);
      await tick(page, t2, t3, t5);
      await bar(page, 'To top (3)').click();
      await expect(toast(page)).toHaveText(`Moved 2, 1 failed: ${t3.ref} moved elsewhere`, FIVE_SECONDS);
      expect(requests.seen.map((r) => r.ref)).toEqual([t5.ref, t3.ref, t2.ref]);
      await expect(box(page, t3)).toBeChecked();
      await expect(box(page, t2)).not.toBeChecked();
      await expect(box(page, t5)).not.toBeChecked();
      await expect(page.getByTestId('bulk-row-error')).toHaveText('moved elsewhere');
      await expect(page.getByTestId('bulk-count')).toHaveText('1 selected');
      await page.reload();
      await expectOrder(page, slug, [t2, t5, t1, t3, t4]);
      await api.dispose();
    });

    // Show not ready is the toggle that starts a read: the read of the ready tasks carries `ready=true`, the one it starts does not.
    async function openReady(page: Page, slug: string) {
      await page.goto(`/#/backlog?initiative=${slug}`);
      await expect(group(page, slug)).toBeVisible(FIVE_SECONDS);
    }
    const isWiderRead = (url: URL) => url.pathname === '/api/v1/tasks' && url.searchParams.get('ready') !== 'true';
    // Every control of the selection is off: the bar's buttons and Clear selection, the group's select-all and each tile's checkbox.
    const controlsOff = async (page: Page, slug: string, n: number, tiles: Tile[]) => {
      for (const label of [`To top (${n})`, `To bottom (${n})`, `Close (${n})`, 'Clear selection']) await expect(bar(page, label)).toBeDisabled(FIVE_SECONDS);
      await expect(group(page, slug).getByTestId('select-group')).toBeDisabled();
      for (const tile of tiles) await expect(box(page, tile)).toBeDisabled();
    };
    const controlsOn = async (page: Page, slug: string, n: number, tiles: Tile[]) => {
      for (const label of [`To top (${n})`, `To bottom (${n})`, `Close (${n})`, 'Clear selection']) await expect(bar(page, label)).toBeEnabled(FIVE_SECONDS);
      await expect(group(page, slug).getByTestId('select-group')).toBeEnabled(FIVE_SECONDS);
      for (const tile of tiles) await expect(box(page, tile)).toBeEnabled(FIVE_SECONDS);
    };
    const refusal = (detail: string) => ({
      status: 409,
      contentType: 'application/problem+json',
      body: JSON.stringify({ type: 'about:blank', title: 'Conflict', status: 409, detail, next: 'Read what exists, or choose another name.' }),
    });
    /** Two animation frames of the page: what it was handed before this call has been handled by it. */
    const settled = (page: Page) => page.evaluate(() => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));

    test('a Show not ready read held by a route turns To top, To bottom, Close and the group checkbox off, keeps the ticks, and turns them on when the read lands', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-bb-${vp.name}-held-read`;
      const api = await actorApi(playwright, baseURL, 'bb-held-read');
      await initiative(api, slug);
      const [t1, t2, t3] = await seed(api, slug, 3);
      await openReady(page, slug);
      await expectOrder(page, slug, [t1, t2, t3]);
      await tick(page, t1, t3);
      let release: () => void = () => undefined;
      const gate = new Promise<void>((resolve) => (release = resolve));
      let reached: () => void = () => undefined;
      const arrived = new Promise<void>((resolve) => (reached = resolve));
      await page.route('**/api/v1/tasks?**', async (route) => {
        if (!isWiderRead(new URL(route.request().url()))) return route.continue();
        reached();
        await gate;
        await route.continue();
      });
      await page.getByTestId('backlog-notready').check();
      await arrived;
      await controlsOff(page, slug, 2, [t1, t2, t3]);
      await expect(box(page, t1)).toBeChecked();
      await expect(box(page, t3)).toBeChecked();
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
      release();
      await controlsOn(page, slug, 2, [t1, t2, t3]);
      await expect(box(page, t1)).toBeChecked();
      await expect(box(page, t3)).toBeChecked();
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
      await api.dispose();
    });

    test('a Show not ready read answered by a 500 keeps To top, To bottom, Close and the group checkbox off and the tiles ticked', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-bb-${vp.name}-failed-read`;
      const api = await actorApi(playwright, baseURL, 'bb-failed-read');
      await initiative(api, slug);
      const [t1, t2, t3] = await seed(api, slug, 3);
      await openReady(page, slug);
      await expectOrder(page, slug, [t1, t2, t3]);
      await tick(page, t1, t3);
      await page.route('**/api/v1/tasks?**', (route) =>
        isWiderRead(new URL(route.request().url()))
          ? route.fulfill({
              status: 500,
              contentType: 'application/problem+json',
              body: JSON.stringify({ type: 'about:blank', title: 'Internal Server Error', status: 500, detail: 'read refused', next: 'Try again.' }),
            })
          : route.continue(),
      );
      await page.getByTestId('backlog-notready').check();
      await expect(page.getByRole('alert').filter({ hasText: /\S/ }).first()).toBeVisible(FIVE_SECONDS);
      await controlsOff(page, slug, 2, [t1, t2, t3]);
      await expect(box(page, t1)).toBeChecked();
      await expect(box(page, t3)).toBeChecked();
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
      await api.dispose();
    });

    test('the read a move batch makes when it settles, after it set a Show not ready read aside, held by a route, keeps every control off and the ticks and tiles as they were until it is drawn', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-bb-${vp.name}-aside`;
      const api = await actorApi(playwright, baseURL, 'bb-aside');
      await initiative(api, slug);
      const [t1, t2, t3, t4] = await seed(api, slug, 4);
      const blocked = await created(api, '/api/v1/tasks', { initiative: slug, title: 'Blocked tile' });
      expect((await api.post(`/api/v1/tasks/${blocked.ref}/deps/${t1.ref}`, { data: {} })).ok()).toBe(true);
      await openReady(page, slug);
      await expectOrder(page, slug, [t1, t2, t3, t4]);
      await tick(page, t2, t3);
      // To top (2) sends t3 first: that request stays out, then is refused, so t3 stays ticked when the batch settles
      let releaseMove: () => void = () => undefined;
      const moveGate = new Promise<void>((resolve) => (releaseMove = resolve));
      let moves = 0;
      await page.route('**/api/v1/tasks/*/move', async (route) => {
        moves++;
        if (moves > 1) return route.continue();
        await moveGate;
        await route.fulfill(refusal('moved elsewhere'));
      });
      // The first wider read answers at once, while the batch is out, and is set aside; the one made when the batch settles is held
      let wider = 0;
      let reached: () => void = () => undefined;
      const arrived = new Promise<void>((resolve) => (reached = resolve));
      let releaseRead: () => void = () => undefined;
      const readGate = new Promise<void>((resolve) => (releaseRead = resolve));
      await page.route('**/api/v1/tasks?**', async (route) => {
        if (!isWiderRead(new URL(route.request().url()))) return route.continue();
        wider++;
        if (wider === 1) return route.continue();
        reached();
        await readGate;
        await route.continue();
      });
      await bar(page, 'To top (2)').click();
      await expect.poll(() => moves, FIVE_SECONDS).toBe(1);
      const answered = page.waitForResponse((response) => isWiderRead(new URL(response.url())));
      await page.getByTestId('backlog-notready').check();
      await answered;
      await settled(page);
      releaseMove();
      await arrived;
      // the batch's outcomes (t2 moved, t3 refused) wait for the read: both tiles stay ticked and drawn meanwhile
      await controlsOff(page, slug, 2, [t1, t2, t3, t4]);
      await expect(box(page, t2)).toBeChecked();
      await expect(box(page, t3)).toBeChecked();
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
      await expect(page.locator('[data-testid=backlog-tile]', { hasText: 'Blocked tile' })).toHaveCount(0); // the read set aside was not drawn
      releaseRead();
      await expect(page.locator('[data-testid=backlog-tile]', { hasText: 'Blocked tile' })).toBeVisible(FIVE_SECONDS);
      await controlsOn(page, slug, 1, [t1, t2, t3, t4]);
      await expect(box(page, t2)).not.toBeChecked();
      await expect(box(page, t3)).toBeChecked();
      await expect(page.getByTestId('bulk-count')).toHaveText('1 selected');
      await api.dispose();
    });

    test('a live refresh answered by a 500 with nothing else held leaves every control on and the tiles and ticks as they were', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-bb-${vp.name}-quiet-fail`;
      const api = await actorApi(playwright, baseURL, 'bb-quiet-fail');
      await initiative(api, slug);
      const [t1, t2, t3] = await seed(api, slug, 3);
      await openReady(page, slug);
      await expectOrder(page, slug, [t1, t2, t3]);
      await tick(page, t1, t3);
      let failed = 0;
      await page.route('**/api/v1/tasks?**', (route) => {
        failed++;
        return route.fulfill({
          status: 500,
          contentType: 'application/problem+json',
          body: JSON.stringify({ type: 'about:blank', title: 'Internal Server Error', status: 500, detail: 'read refused', next: 'Try again.' }),
        });
      });
      await created(api, '/api/v1/tasks', { initiative: slug, title: 'Late tile' }); // the event makes the page read again
      await expect.poll(() => failed, FIVE_SECONDS).toBeGreaterThan(0);
      await expect(page.getByRole('alert').filter({ hasText: /\S/ }).first()).toBeVisible(FIVE_SECONDS);
      await controlsOn(page, slug, 2, [t1, t2, t3]);
      await expectOrder(page, slug, [t1, t2, t3]);
      await expect(box(page, t1)).toBeChecked();
      await expect(box(page, t2)).not.toBeChecked();
      await expect(box(page, t3)).toBeChecked();
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
      await api.dispose();
    });

    test('a live refresh that no longer shows a ticked tile takes it out of the selection in the same update, so the count is the ticked tiles on screen', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-bb-${vp.name}-pruned`;
      const api = await actorApi(playwright, baseURL, 'bb-pruned');
      await initiative(api, slug);
      const [t1, t2, t3] = await seed(api, slug, 3);
      await openReady(page, slug);
      await expectOrder(page, slug, [t1, t2, t3]);
      await tick(page, t1, t2, t3);
      expect((await api.post(`/api/v1/tasks/${t2.ref}/close`, { data: { resolution: 'dropped' } })).ok()).toBe(true);
      await expectOrder(page, slug, [t1, t3]);
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
      await expect(page.locator('[data-testid=select-tile]:checked')).toHaveCount(2);
      await controlsOn(page, slug, 2, [t1, t3]);
      await api.dispose();
    });

    test('a Show not ready toggled off, once its read is drawn, takes the ticked not-ready tile out of the selection, so the count is the ticked tiles on screen', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-bb-${vp.name}-hidden`;
      const api = await actorApi(playwright, baseURL, 'bb-hidden');
      await initiative(api, slug);
      const [t1, t2] = await seed(api, slug, 2);
      const blocked = { ...(await created(api, '/api/v1/tasks', { initiative: slug, title: 'Blocked tile' })), title: 'Blocked tile' };
      expect((await api.post(`/api/v1/tasks/${blocked.ref}/deps/${t2.ref}`, { data: {} })).ok()).toBe(true);
      await open(page, slug); // Show not ready on: the blocked tile is drawn
      await expectOrder(page, slug, [t1, t2, blocked]);
      await tick(page, t1, blocked);
      await page.getByTestId('backlog-notready').uncheck();
      await expectOrder(page, slug, [t1, t2]);
      await expect(page.getByTestId('bulk-count')).toHaveText('1 selected');
      await expect(page.locator('[data-testid=select-tile]:checked')).toHaveCount(1);
      await expect(box(page, t1)).toBeChecked();
      await controlsOn(page, slug, 1, [t1, t2]);
      await api.dispose();
    });

    test('a group\'s select-all ticks its own tiles, shows the mixed state, and a shift range never leaves the group', async ({ page, playwright, baseURL }) => {
      const first = `e2e-bb-${vp.name}-ga`;
      const second = `e2e-bb-${vp.name}-gb`;
      const api = await actorApi(playwright, baseURL, 'bb-groups');
      await initiative(api, first);
      await initiative(api, second);
      const a = await seed(api, first, 4, 'Alpha');
      const b = await seed(api, second, 3, 'Beta');
      await open(page, first, second);
      const all = (slug: string) => group(page, slug).getByTestId('select-group');
      await expect(all(first)).not.toBeChecked();
      await all(first).check();
      await expect(page.getByTestId('bulk-count')).toHaveText('4 selected');
      for (const tile of a) await expect(box(page, tile)).toBeChecked();
      for (const tile of b) await expect(box(page, tile)).not.toBeChecked();
      await expect(all(second)).not.toBeChecked();
      await box(page, b[1]).check();
      await expect(all(second)).toHaveAttribute('aria-checked', 'mixed');
      await expect(all(first)).toBeChecked();
      // a shift click in the other group than the anchor's is a plain click: nothing between the groups is ticked
      await box(page, a[3]).uncheck();
      await expect(all(first)).toHaveAttribute('aria-checked', 'mixed');
      await box(page, b[1]).uncheck();
      await box(page, a[0]).uncheck();
      await box(page, a[1]).uncheck();
      await expect(page.getByTestId('bulk-count')).toHaveText('1 selected'); // a[2]
      await box(page, b[2]).click({ modifiers: ['Shift'] });
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
      await expect(box(page, a[3])).not.toBeChecked();
      await expect(box(page, b[0])).not.toBeChecked();
      await box(page, b[0]).click({ modifiers: ['Shift'] }); // the anchor is now b[2], in the same group
      await expect(page.getByTestId('bulk-count')).toHaveText('4 selected');
      await expect(box(page, b[1])).toBeChecked();
      await all(second).uncheck();
      await expect(page.getByTestId('bulk-count')).toHaveText('1 selected');
      await expect(box(page, a[2])).toBeChecked();
      await api.dispose();
    });
  });
}
