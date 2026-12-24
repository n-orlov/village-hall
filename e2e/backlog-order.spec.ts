import { expect, type APIRequestContext, type Locator, type Page, type PlaywrightTestArgs } from '@playwright/test';
import { test } from './fixtures';
import { layoutViewports } from './viewports';

// Reordering the Backlog (PRD R7, SPEC 11): a work tile has a drag handle and To top, Move up, Move down and To bottom buttons; the
// handle takes ArrowUp, ArrowDown, Home and End. Each action sends one POST /tasks/{ref}/move, shows the new order at once and
// survives a reload. The first tile's To top and Move up and the last tile's To bottom and Move down are disabled. The server is
// shared with every other spec, so each test seeds an initiative of its own and reads only its group.
const FIVE_SECONDS = { timeout: 5000 };

async function post<T = Record<string, never>>(api: APIRequestContext, path: string, data: object, status = 201): Promise<T> {
  const response = await api.post(path, { data });
  expect(response.status(), `${path} ${await response.text()}`).toBe(status);
  return (await response.json()) as T;
}

const apiAs = (playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, handle: string) =>
  playwright.request.newContext({
    baseURL,
    extraHTTPHeaders: {
      Authorization: `Bearer ${process.env.E2E_API_KEY}`,
      'Board-Actor': handle,
    },
  });

// One initiative with four ready work tasks, in creation order (a, b, c, d).
async function seed(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, name: string) {
  const api = await apiAs(playwright, baseURL, `backlog-order-${name}`);
  const slug = `e2e-bo-${name}`;
  await post(api, '/api/v1/initiatives', { slug, title: `Order ${name}` });
  const refs: string[] = [];
  for (const title of ['Order a', 'Order b', 'Order c', 'Order d']) {
    refs.push(
      (
        await post<{ ref: string }>(api, '/api/v1/tasks', {
          initiative: slug,
          title,
        })
      ).ref,
    );
  }
  await api.dispose();
  return { slug, refs };
}

const group = (page: Page, slug: string) => page.locator(`[data-testid=backlog-group][data-initiative="${slug}"]`);
const tile = (page: Page, ref: string) => page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`);
const order = (page: Page, slug: string) =>
  group(page, slug)
    .locator('[data-testid=backlog-tile]')
    .evaluateAll((tiles) => tiles.map((t) => t.getAttribute('data-ref')));
const expectOrder = (page: Page, slug: string, refs: string[]) => expect.poll(() => order(page, slug), FIVE_SECONDS).toEqual(refs);

/** The bodies of the POST /move requests the page sends. */
function moves(page: Page): string[] {
  const bodies: string[] = [];
  page.on('request', (request) => {
    if (request.method() === 'POST' && request.url().endsWith('/move')) bodies.push(request.postData() ?? '');
  });
  return bodies;
}

/**
 * Does `act`, which sends one move, checks the order `shown` and waits for the server's answer. The page draws the new order ahead of
 * the answer, so whatever is done on seeing it can overtake the request: a reload drops a move still on its way, and two moves out
 * together can be taken in either order. A slow node lost moves to the reload, so the next step waits for the answer.
 */
async function moveAndAnswer(page: Page, slug: string, act: () => Promise<void>, shown: string[]) {
  const answered = page.waitForResponse((r) => r.url().endsWith('/move'));
  await act();
  await expectOrder(page, slug, shown);
  expect((await answered).status()).toBe(200);
}

/**
 * The two cases of a test whose moves must survive a reload: as the server comes, and with each move held this long on its way there,
 * so the new order shows well before the server has it. A reload made meanwhile drops the move, as it does a request still on its way.
 */
const SERVERS = [
  { server: '', delay: 0 },
  { server: ' with a server slow to take a move', delay: 1000 },
];

async function delayMoves(page: Page, delay: number) {
  if (delay === 0) return;
  await page.route('**/move', async (route) => {
    await new Promise((resolve) => setTimeout(resolve, delay));
    await route.continue();
  });
}

/** The point at `fx`, `fy` (fractions of its width and height) inside the element. */
async function inside(target: Locator, fx: number, fy: number): Promise<{ x: number; y: number }> {
  const box = (await target.boundingBox())!;
  return { x: box.x + box.width * fx, y: box.y + box.height * fy };
}

/**
 * The group's first tiles in view: the page scrolled so the group starts just below the top edge. The group's header may sit in the
 * auto-scroll zone (the pointer never goes there); what matters is that the first tile's handle and the third tile's upper part, which
 * a drag to the middle ends on, are both clear of the zones at the top and the bottom of the window: at the phone's 270 px tiles a
 * group starting lower puts that point in the bottom zone, and the page then scrolls under the pointer between its move and its release.
 */
async function showGroup(page: Page, slug: string) {
  await group(page, slug).evaluate((el) => el.scrollIntoView());
  await page.evaluate(() => window.scrollBy(0, -40));
}

type Point = { x: number; y: number };

/**
 * A mouse drag of a handle to `to`, in steps; the button stays down when `release` is false. A `to` given as a function is read once the
 * drag has started, when the page holds its live refreshes: the shared board's other specs add initiatives while this one runs, and a
 * point read before the drag can be a few rows off by the time the pointer gets there.
 */
async function mouseDrag(page: Page, handle: Locator, to: Point | (() => Promise<Point>), release = true) {
  const from = await inside(handle, 0.5, 0.5);
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x + 6, from.y + 6, { steps: 3 });
  const target = typeof to === 'function' ? await to() : to;
  await page.mouse.move(target.x, target.y, { steps: 12 });
  if (release) await page.mouse.up();
}

/** A mouse drag of a handle to the point `fx`, `fy` of `target`, holding the pointer at the window's bottom edge first when the target is below the fold: the page scrolls to it. */
async function mouseDragTo(page: Page, handle: Locator, target: Locator, fx: number, fy: number) {
  const height = page.viewportSize()!.height;
  const from = await inside(handle, 0.5, 0.5);
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x + 6, from.y + 6, { steps: 3 });
  if ((await inside(target, fx, fy)).y > height - 70) {
    await page.mouse.move(from.x, height - 6, { steps: 8 });
    await expect.poll(async () => (await inside(target, fx, fy)).y, FIVE_SECONDS).toBeLessThan(height - 70);
  }
  const to = await inside(target, fx, fy);
  await page.mouse.move(to.x, to.y, { steps: 8 });
  await page.mouse.up();
}

const placeholder = (page: Page, slug: string) => group(page, slug).getByTestId('backlog-drop-placeholder');

/** Touch events through the browser's own input path (Playwright has no touch drag): the same events a finger makes. */
async function touchTracker(page: Page) {
  const cdp = await page.context().newCDPSession(page);
  const send = (type: 'touchStart' | 'touchMove' | 'touchEnd', at?: { x: number; y: number }) =>
    cdp.send('Input.dispatchTouchEvent', { type, touchPoints: at === undefined ? [] : [{ x: at.x, y: at.y }] });
  return {
    async drag(from: { x: number; y: number }, to: { x: number; y: number }, steps = 12) {
      await send('touchStart', from);
      for (let i = 1; i <= steps; i++) {
        await send('touchMove', { x: from.x + ((to.x - from.x) * i) / steps, y: from.y + ((to.y - from.y) * i) / steps });
      }
      await send('touchEnd');
    },
  };
}

for (const vp of layoutViewports) {
  test.describe(`Backlog order at ${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size, hasTouch: vp.name === 'phone' });

    for (const { server, delay } of SERVERS) {
      test(`the buttons reorder, each sends one request, the end tiles disable what cannot move, and the order survives a reload${server}`, async ({
        page,
        playwright,
        baseURL,
      }) => {
        const s = await seed(playwright, baseURL, `${vp.name}-buttons-${delay}`);
        const [a, b, c, d] = s.refs as [string, string, string, string];
        const sent = moves(page);
        await delayMoves(page, delay);
        await page.goto('/#/backlog');
        await expectOrder(page, s.slug, [a, b, c, d]);
        // The first tile cannot go up or to the top, the last cannot go down or to the bottom.
        await expect(tile(page, a).getByRole('button', { name: 'To top' })).toBeDisabled();
        await expect(tile(page, a).getByRole('button', { name: 'Move up' })).toBeDisabled();
        await expect(tile(page, a).getByRole('button', { name: 'Move down' })).toBeEnabled();
        await expect(tile(page, a).getByRole('button', { name: 'To bottom' })).toBeEnabled();
        await expect(tile(page, d).getByRole('button', { name: 'To bottom' })).toBeDisabled();
        await expect(tile(page, d).getByRole('button', { name: 'Move down' })).toBeDisabled();
        await expect(tile(page, d).getByRole('button', { name: 'Move up' })).toBeEnabled();

        const press = (ref: string, name: string, shown: string[]) =>
          moveAndAnswer(page, s.slug, () => tile(page, ref).getByRole('button', { name }).click(), shown);
        await press(c, 'To top', [c, a, b, d]);
        expect(sent).toEqual(['{"top":true}']);
        await press(c, 'To bottom', [a, b, d, c]);
        expect(sent).toEqual(['{"top":true}', '{"bottom":true}']);
        await press(d, 'Move up', [a, d, b, c]);
        await press(a, 'Move down', [d, a, b, c]);
        expect(sent).toHaveLength(4);
        expect(sent[2]).toBe(JSON.stringify({ before: b }));
        expect(sent[3]).toBe(JSON.stringify({ before: b }));

        await page.reload();
        await expectOrder(page, s.slug, [d, a, b, c]);
      });
    }

    for (const { server, delay } of SERVERS) {
      test(`ArrowUp, ArrowDown, Home and End on the handle move its task, one request each, and the focus stays${server}`, async ({
        page,
        playwright,
        baseURL,
      }) => {
        const s = await seed(playwright, baseURL, `${vp.name}-keys-${delay}`);
        const [a, b, c, d] = s.refs as [string, string, string, string];
        const sent = moves(page);
        await delayMoves(page, delay);
        await page.goto('/#/backlog');
        await expectOrder(page, s.slug, [a, b, c, d]);
        const handle = tile(page, c).getByTestId('backlog-tile-handle');
        await handle.focus();
        const key = (name: string, shown: string[]) => moveAndAnswer(page, s.slug, () => page.keyboard.press(name), shown);
        await key('ArrowUp', [a, c, b, d]);
        await expect(handle).toBeFocused();
        await key('ArrowDown', [a, b, c, d]);
        await expect(handle).toBeFocused();
        await key('Home', [c, a, b, d]);
        await expect(handle).toBeFocused();
        await key('End', [a, b, d, c]);
        await expect(handle).toBeFocused();
        expect(sent).toEqual([JSON.stringify({ before: b }), JSON.stringify({ before: d }), '{"top":true}', '{"bottom":true}']);
        // The last tile's ArrowDown and End, and the first tile's ArrowUp and Home, change nothing and send nothing.
        await page.keyboard.press('ArrowDown');
        await page.keyboard.press('End');
        await tile(page, a).getByTestId('backlog-tile-handle').focus();
        await page.keyboard.press('ArrowUp');
        await page.keyboard.press('Home');
        await expectOrder(page, s.slug, [a, b, d, c]);
        expect(sent).toHaveLength(4);

        await page.reload();
        await expectOrder(page, s.slug, [a, b, d, c]);
      });
    }

    test('the handle has the focus back as soon as the new order is drawn, while its requests are still out', async ({
      page,
      playwright,
      baseURL,
    }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-held`);
      const [a, b, c, d] = s.refs as [string, string, string, string];
      const sent = moves(page);
      // Each move reaches the server in the order sent, but every answer is held until the last key has been pressed: each next key
      // must still reach the handle, whichever tile the list moved to draw the new order.
      let release: () => void = () => undefined;
      const released = new Promise<void>((resolve) => (release = resolve));
      let served: Promise<unknown> = Promise.resolve();
      await page.route('**/move', async (route) => {
        const response = served.then(() => route.fetch());
        served = response;
        const answer = await response;
        await released;
        await route.fulfill({ response: answer });
      });
      await page.goto('/#/backlog');
      await expectOrder(page, s.slug, [a, b, c, d]);
      const handle = tile(page, c).getByTestId('backlog-tile-handle');
      await handle.focus();
      await page.keyboard.press('ArrowUp');
      await expectOrder(page, s.slug, [a, c, b, d]);
      await expect(handle).toBeFocused();
      await page.keyboard.press('ArrowDown');
      await expectOrder(page, s.slug, [a, b, c, d]);
      await expect(handle).toBeFocused();
      await page.keyboard.press('Home');
      await expectOrder(page, s.slug, [c, a, b, d]);
      await expect(handle).toBeFocused();
      await page.keyboard.press('End');
      await expectOrder(page, s.slug, [a, b, d, c]);
      await expect(handle).toBeFocused();
      release();
      await expect.poll(() => sent.length, FIVE_SECONDS).toBe(4);
      expect(sent).toEqual([JSON.stringify({ before: b }), JSON.stringify({ before: d }), '{"top":true}', '{"bottom":true}']);
      await expect(handle).toBeFocused();
      await page.reload();
      await expectOrder(page, s.slug, [a, b, d, c]);
    });


    test('a key move that answers after the focus went to another handle leaves the focus there', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-moved-on`);
      const [a, b, c, d] = s.refs as [string, string, string, string];
      const sent = moves(page);
      // The answer to End is held until the focus is on the first tile's handle: its arrival must not take the focus back to the
      // moved tile, or the first tile's ArrowUp and Home that follow would move that tile instead of doing nothing.
      let release: () => void = () => undefined;
      const released = new Promise<void>((resolve) => (release = resolve));
      await page.route('**/move', async (route) => {
        const answer = await route.fetch();
        await released;
        await route.fulfill({ response: answer });
      });
      await page.goto('/#/backlog');
      await expectOrder(page, s.slug, [a, b, c, d]);
      await tile(page, c).getByTestId('backlog-tile-handle').focus();
      await page.keyboard.press('End');
      await expectOrder(page, s.slug, [a, b, d, c]);
      const first = tile(page, a).getByTestId('backlog-tile-handle');
      await first.focus();
      const answered = page.waitForResponse((response) => response.url().endsWith('/move'));
      release();
      expect((await answered).status()).toBe(200);
      // Two frames: the answer has been read and the list drawn again by then.
      const frames = () => page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      await frames();
      await expect(first).toBeFocused();
      await page.keyboard.press('ArrowUp');
      await page.keyboard.press('Home');
      await frames();
      await expectOrder(page, s.slug, [a, b, d, c]);
      expect(sent).toEqual(['{"bottom":true}']);
      await page.reload();
      await expectOrder(page, s.slug, [a, b, d, c]);
    });

    test('a mouse drag of the handle to the middle reorders, sends one request before the task that follows, and survives a reload', async ({
      page,
      playwright,
      baseURL,
    }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-drag-middle`);
      const [a, b, c, d] = s.refs as [string, string, string, string];
      const sent = moves(page);
      await page.goto('/#/backlog');
      await expectOrder(page, s.slug, [a, b, c, d]);
      await showGroup(page, s.slug);
      const handle = tile(page, a).getByTestId('backlog-tile-handle');
      await mouseDrag(page, handle, () => inside(tile(page, c), 0.25, 0.25), false);
      // The placeholder shows the drop position while the button is down, and nothing has been sent or moved yet.
      await expect(placeholder(page, s.slug)).toHaveCount(1);
      await expect(tile(page, a)).toHaveAttribute('data-dragging', 'true');
      expect(sent).toEqual([]);
      await expectOrder(page, s.slug, [a, b, c, d]);
      const answered = page.waitForResponse((r) => r.url().endsWith('/move'));
      await page.mouse.up();
      await expectOrder(page, s.slug, [b, a, c, d]);
      await expect(placeholder(page, s.slug)).toHaveCount(0);
      await expect(tile(page, a)).not.toHaveAttribute('data-dragging', 'true');
      expect(sent).toEqual([JSON.stringify({ before: c })]);
      await answered;
      await page.reload();
      await expectOrder(page, s.slug, [b, a, c, d]);
    });

    test('a mouse drag to the top sends {"top":true} and one to the bottom {"bottom":true}', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-drag-ends`);
      const [a, b, c, d] = s.refs as [string, string, string, string];
      const sent = moves(page);
      await page.goto('/#/backlog');
      await expectOrder(page, s.slug, [a, b, c, d]);
      await showGroup(page, s.slug);
      const first = page.waitForResponse((r) => r.url().endsWith('/move'));
      await mouseDrag(page, tile(page, b).getByTestId('backlog-tile-handle'), () => inside(tile(page, a), 0.1, 0.1));
      await expectOrder(page, s.slug, [b, a, c, d]);
      expect(sent).toEqual(['{"top":true}']);
      await first;
      await showGroup(page, s.slug);
      const answered = page.waitForResponse((r) => r.url().endsWith('/move'));
      await mouseDragTo(page, tile(page, b).getByTestId('backlog-tile-handle'), tile(page, d), 0.9, 0.6);
      await expectOrder(page, s.slug, [a, c, d, b]);
      expect(sent).toEqual(['{"top":true}', '{"bottom":true}']);
      await answered;
      await page.reload();
      await expectOrder(page, s.slug, [a, c, d, b]);
    });

    test('Escape, a drop outside the group and a release without movement send nothing and keep the order', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-drag-cancel`);
      const [a, b, c, d] = s.refs as [string, string, string, string];
      const sent = moves(page);
      await page.goto('/#/backlog');
      await expectOrder(page, s.slug, [a, b, c, d]);
      await showGroup(page, s.slug);
      const handle = tile(page, a).getByTestId('backlog-tile-handle');
      // Escape while the button is down: the placeholder goes, and releasing afterwards sends nothing.
      await mouseDrag(page, handle, () => inside(tile(page, c), 0.25, 0.25), false);
      await expect(placeholder(page, s.slug)).toHaveCount(1);
      await page.keyboard.press('Escape');
      await expect(placeholder(page, s.slug)).toHaveCount(0);
      await expect(tile(page, a)).not.toHaveAttribute('data-dragging', 'true');
      await page.mouse.up();
      // A drop outside the group (the page heading, above the list): no placeholder there, nothing sent.
      await mouseDrag(page, handle, () => inside(page.locator('#backlog-heading'), 0.5, 0.5), false);
      await expect(placeholder(page, s.slug)).toHaveCount(0);
      await page.mouse.up();
      // A pointer held near the top edge scrolls the page for as long as the drag lasts, so how far the handle has gone down by now,
      // under the phone's bottom bar for one, depends on the node's speed: the group is brought back into view before the next press.
      await showGroup(page, s.slug);
      // A press and release with 3 px of movement is not a drag.
      const at = await inside(handle, 0.5, 0.5);
      await page.mouse.move(at.x, at.y);
      await page.mouse.down();
      await page.mouse.move(at.x + 2, at.y + 2);
      await expect(placeholder(page, s.slug)).toHaveCount(0);
      await page.mouse.up();
      await expectOrder(page, s.slug, [a, b, c, d]);
      expect(sent).toEqual([]);
      await page.reload();
      await expectOrder(page, s.slug, [a, b, c, d]);
    });

    test('a move refused because the task was marked done behind the page puts the order back and toasts', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-refused`);
      const [a, b, c, d] = s.refs as [string, string, string, string];
      const sent = moves(page);
      await page.goto('/#/backlog');
      await expectOrder(page, s.slug, [a, b, c, d]);
      await showGroup(page, s.slug);
      // The live refresh that the done event brings is kept waiting at the network, so the page still shows the done task: the refusal,
      // not the refresh, is what takes it out of the way.
      let open: () => void = () => undefined;
      const gate = new Promise<void>((resolve) => (open = resolve));
      await page.route('**/api/v1/tasks?*', async (route) => {
        await gate;
        await route.fallback();
      });
      const api = await apiAs(playwright, baseURL, `backlog-order-${vp.name}-refused`);
      await post(api, `/api/v1/tasks/${c}/done`, {}, 200);
      await api.dispose();
      const answered = page.waitForResponse((r) => r.url().endsWith('/move'));
      await tile(page, c).getByRole('button', { name: 'To top' }).click();
      expect((await answered).status()).toBe(409);
      expect(sent).toEqual(['{"top":true}']);
      // The new order showed at once, and the refusal put the previous order back and toasted the reason.
      await expect(page.getByTestId('toast')).toBeVisible(FIVE_SECONDS);
      await expectOrder(page, s.slug, [a, b, c, d]);
      await expect(tile(page, c)).toHaveCount(1);
      open();
      await expectOrder(page, s.slug, [a, b, d]); // and the refresh the done event brought then takes the task away
      await page.unroute('**/api/v1/tasks?*');
    });

    test('a live refresh that arrives during a drag is held, and applied when the drag ends', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-drag-held`);
      const [a, b, c, d] = s.refs as [string, string, string, string];
      const sent = moves(page);
      await page.goto('/#/backlog');
      await expectOrder(page, s.slug, [a, b, c, d]);
      await showGroup(page, s.slug);
      const handle = tile(page, a).getByTestId('backlog-tile-handle');
      await mouseDrag(page, handle, () => inside(tile(page, c), 0.25, 0.25), false);
      await expect(placeholder(page, s.slug)).toHaveCount(1);
      const api = await apiAs(playwright, baseURL, `backlog-order-${vp.name}-drag-held`);
      await post(api, `/api/v1/tasks/${b}/done`, {}, 200);
      await api.dispose();
      // Held: the done task stays under the pointer for longer than the stream's debounce plus a read (the check fails the moment it goes).
      const vanished = await expect(async () => expect(await tile(page, b).count()).toBe(0))
        .toPass({ timeout: 2000 })
        .then(
          () => true,
          () => false,
        );
      expect(vanished, 'the done task left the page during the drag').toBe(false);
      await expectOrder(page, s.slug, [a, b, c, d]);
      // The drag ends: the held refresh is applied.
      await page.keyboard.press('Escape');
      await page.mouse.up();
      await expectOrder(page, s.slug, [a, c, d]);
      expect(sent).toEqual([]);
    });

    test('a live refresh already out when a drag begins is set aside if it lands during the drag', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-drag-late`);
      const [a, b, c, d] = s.refs as [string, string, string, string];
      const sent = moves(page);
      await page.goto('/#/backlog');
      await expectOrder(page, s.slug, [a, b, c, d]);
      await showGroup(page, s.slug);
      // The read the done event brings is sent before the drag begins, and its answer is kept at the network until the drag is on.
      let open: () => void = () => undefined;
      const gate = new Promise<void>((resolve) => (open = resolve));
      await page.route('**/api/v1/tasks?*', async (route) => {
        const response = await route.fetch();
        await gate;
        await route.fulfill({ response });
      });
      const asked = page.waitForRequest((r) => r.method() === 'GET' && r.url().includes('/api/v1/tasks?'));
      const api = await apiAs(playwright, baseURL, `backlog-order-${vp.name}-drag-late`);
      await post(api, `/api/v1/tasks/${b}/done`, {}, 200);
      await api.dispose();
      await asked;
      const handle = tile(page, a).getByTestId('backlog-tile-handle');
      await mouseDrag(page, handle, () => inside(tile(page, c), 0.25, 0.25), false);
      await expect(tile(page, a)).toHaveAttribute('data-dragging', 'true');
      const landed = page.waitForResponse((r) => r.url().includes('/api/v1/tasks?'));
      open();
      await landed;
      // The answer landed mid-drag without the drag ending: the done task stays under the pointer (the check fails the moment it goes).
      const vanished = await expect(async () => expect(await tile(page, b).count()).toBe(0))
        .toPass({ timeout: 1000 })
        .then(
          () => true,
          () => false,
        );
      expect(vanished, 'the done task left the page during the drag').toBe(false);
      await expect(tile(page, a)).toHaveAttribute('data-dragging', 'true');
      await expectOrder(page, s.slug, [a, b, c, d]);
      // The drag ends: a fresh read is applied.
      await page.keyboard.press('Escape');
      await page.mouse.up();
      await expectOrder(page, s.slug, [a, c, d]);
      expect(sent).toEqual([]);
      await page.unroute('**/api/v1/tasks?*');
    });

    test('a second page sees the order a first page produced arrive live, within 5 s, with no reload', async ({
      page,
      playwright,
      baseURL,
    }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-cross-page`);
      const [a, b, c, d] = s.refs as [string, string, string, string];
      const other = await page.context().newPage();
      const otherSent = moves(other);
      await page.goto('/#/backlog');
      await other.goto('/#/backlog');
      await expectOrder(page, s.slug, [a, b, c, d]);
      await expectOrder(other, s.slug, [a, b, c, d]);
      // A mark on the second page's window: a reload or a new document would lose it.
      await other.evaluate(() => ((window as unknown as { sameDocument: boolean }).sameDocument = true));
      const sameDocument = () => other.evaluate(() => (window as unknown as { sameDocument?: boolean }).sameDocument === true);

      await tile(page, d).getByRole('button', { name: 'To top' }).click();
      await expectOrder(page, s.slug, [d, a, b, c]);
      await expectOrder(other, s.slug, [d, a, b, c]);

      await tile(page, a).getByTestId('backlog-tile-handle').focus();
      await page.keyboard.press('End');
      await expectOrder(page, s.slug, [d, b, c, a]);
      await expectOrder(other, s.slug, [d, b, c, a]);

      expect(await sameDocument(), 'the second page was reloaded').toBe(true);
      expect(otherSent).toEqual([]);
      await other.close();
    });

    test('a release outside the group sends nothing even when the last move was inside it', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-drag-release-outside`);
      const [a, b, c, d] = s.refs as [string, string, string, string];
      const sent = moves(page);
      await page.goto('/#/backlog');
      await expectOrder(page, s.slug, [a, b, c, d]);
      await showGroup(page, s.slug);
      const list = (await group(page, s.slug).getByTestId('backlog-tiles').boundingBox())!;
      expect(list.x).toBeGreaterThan(4);
      // The last pointermove is 1 px inside the list's left edge, at the gap above the first tile: the placeholder shows there.
      const first = await inside(tile(page, a), 0, 0.2);
      await mouseDrag(page, tile(page, b).getByTestId('backlog-tile-handle'), { x: list.x + 1, y: first.y }, false);
      await expect(placeholder(page, s.slug)).toHaveCount(1);
      // The release comes 2 px outside the list with no move before it, through the browser's own input path (a trusted pointerup).
      const cdp = await page.context().newCDPSession(page);
      await cdp.send('Input.dispatchMouseEvent', { type: 'mouseReleased', x: list.x - 2, y: first.y, button: 'left', buttons: 0, clickCount: 1 });
      await expect(placeholder(page, s.slug)).toHaveCount(0);
      await expect(tile(page, b)).not.toHaveAttribute('data-dragging', 'true');
      await expectOrder(page, s.slug, [a, b, c, d]);
      expect(sent).toEqual([]);
      await page.reload();
      await expectOrder(page, s.slug, [a, b, c, d]);
    });

    // The 44 px floor is the phone's (the desktop's dense layout is smaller by design).
    if (vp.name === 'phone') {
      test('the handle and the four buttons are 44 px or more', async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `${vp.name}-sizes`);
        await page.goto('/#/backlog');
        await expectOrder(page, s.slug, s.refs);
        const t = tile(page, s.refs[1]!);
        const targets = [
          t.getByTestId('backlog-tile-handle'),
          ...['To top', 'Move up', 'Move down', 'To bottom'].map((name) => t.getByRole('button', { name })),
        ];
        for (const target of targets) {
          const box = (await target.boundingBox())!;
          expect(box.width, await target.innerText()).toBeGreaterThanOrEqual(44);
          expect(box.height).toBeGreaterThanOrEqual(44);
        }
        const handle = t.getByRole('button', { name: /^Reorder / });
        await expect(handle).toHaveCount(1);
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      });

      test('a touch drag on the handle reorders, and a touch swipe outside the handle scrolls the page', async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `${vp.name}-touch`);
        const [a, b, c, d] = s.refs as [string, string, string, string];
        const sent = moves(page);
        await page.goto('/#/backlog');
        await expectOrder(page, s.slug, [a, b, c, d]);
        const touch = await touchTracker(page);
        // A drag that starts on the handle reorders, sends one request and leaves the page where it is.
        await showGroup(page, s.slug);
        const before = await page.evaluate(() => window.scrollY);
        const sentOne = page.waitForResponse((r) => r.url().endsWith('/move'));
        const from = await inside(tile(page, a).getByTestId('backlog-tile-handle'), 0.5, 0.5);
        await touch.drag(from, await inside(tile(page, b), 0.5, 0.75));
        await expectOrder(page, s.slug, [b, a, c, d]);
        expect(sent).toEqual([JSON.stringify({ before: c })]);
        expect(await page.evaluate(() => window.scrollY)).toBe(before);
        await sentOne;
        await page.reload();
        await expectOrder(page, s.slug, [b, a, c, d]);
        await page.evaluate(() => window.scrollTo(0, 0));
        // A swipe that starts on the tile's body, not on the handle, scrolls the page: no drag, no request.
        const scrollable = await page.evaluate(() => document.documentElement.scrollHeight - window.innerHeight);
        expect(scrollable).toBeGreaterThan(200);
        await touch.drag({ x: 195, y: 600 }, { x: 195, y: 200 });
        await expect.poll(() => page.evaluate(() => window.scrollY), FIVE_SECONDS).toBeGreaterThan(100);
        expect(sent).toHaveLength(1);
        await expectOrder(page, s.slug, [b, a, c, d]);
      });

      test('the page scrolls while the pointer is held near the bottom edge of the window, and Escape then cancels', async ({
        page,
        playwright,
        baseURL,
      }) => {
        const s = await seed(playwright, baseURL, `${vp.name}-edge`);
        const sent = moves(page);
        await page.goto('/#/backlog');
        await expectOrder(page, s.slug, s.refs);
        await showGroup(page, s.slug);
        const before = await page.evaluate(() => window.scrollY);
        await mouseDrag(page, tile(page, s.refs[0]!).getByTestId('backlog-tile-handle'), { x: 195, y: vp.size.height - 6 }, false);
        await expect.poll(() => page.evaluate(() => window.scrollY), FIVE_SECONDS).toBeGreaterThan(before + 60);
        await page.keyboard.press('Escape');
        await page.mouse.up();
        await expect(placeholder(page, s.slug)).toHaveCount(0);
        expect(sent).toEqual([]);
        await expectOrder(page, s.slug, s.refs);
      });
    }
  });
}
