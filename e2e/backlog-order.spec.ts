import { expect, type APIRequestContext, type Page, type PlaywrightTestArgs } from '@playwright/test';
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

for (const vp of layoutViewports) {
  test.describe(`Backlog order at ${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size, hasTouch: vp.name === 'phone' });

    test('the buttons reorder, each sends one request, the end tiles disable what cannot move, and the order survives a reload', async ({
      page,
      playwright,
      baseURL,
    }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-buttons`);
      const [a, b, c, d] = s.refs as [string, string, string, string];
      const sent = moves(page);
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

      await tile(page, c).getByRole('button', { name: 'To top' }).click();
      await expectOrder(page, s.slug, [c, a, b, d]);
      expect(sent).toEqual(['{"top":true}']);
      await tile(page, c).getByRole('button', { name: 'To bottom' }).click();
      await expectOrder(page, s.slug, [a, b, d, c]);
      expect(sent).toEqual(['{"top":true}', '{"bottom":true}']);
      await tile(page, d).getByRole('button', { name: 'Move up' }).click();
      await expectOrder(page, s.slug, [a, d, b, c]);
      await tile(page, a).getByRole('button', { name: 'Move down' }).click();
      await expectOrder(page, s.slug, [d, a, b, c]);
      expect(sent).toHaveLength(4);
      expect(sent[2]).toBe(JSON.stringify({ before: b }));
      expect(sent[3]).toBe(JSON.stringify({ before: b }));

      await page.reload();
      await expectOrder(page, s.slug, [d, a, b, c]);
    });

    test('ArrowUp, ArrowDown, Home and End on the handle move its task, one request each, and the focus stays', async ({
      page,
      playwright,
      baseURL,
    }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-keys`);
      const [a, b, c, d] = s.refs as [string, string, string, string];
      const sent = moves(page);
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
    }
  });
}
