import { expect, type APIRequestContext, type Page, type PlaywrightTestArgs } from '@playwright/test';
import { test } from './fixtures';
import { layoutViewports } from './viewports';

// The Backlog view (PRD R5, SPEC 11): the open tasks that are ready, grouped by initiative in the server's rank order, with
// the initiative's slug linking to its page and the group's count. A task with a live lease, an open ask, an open
// dependency and a watch task are not drawn. A task changed through the API appears or leaves within 5 s, with no skeleton
// and without the tiles being redrawn. Tiles are cards: one column on the phone and a grid from 768 px. The server is shared
// with every other spec, so each test reads only the groups of the initiatives it seeded.
const FIVE_SECONDS = { timeout: 5000 };

async function post<T = Record<string, never>>(api: APIRequestContext, path: string, data: object, status = 201): Promise<T> {
  const response = await api.post(path, { data });
  expect(response.status(), `${path} ${await response.text()}`).toBe(status);
  return (await response.json()) as T;
}

const apiAs = (playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, handle: string) =>
  playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': handle } });

interface Seed {
  api: APIRequestContext;
  first: string;
  second: string;
  /** The refs of the ready tasks in the order the Backlog must show them: the first initiative, then the second. */
  ready: string[];
  absent: { lease: string; ask: string; blocked: string; watch: string };
}

// Two initiatives, the first created first. The first holds three ready tasks (the third moved to the top, so the rank order
// is not the creation order), a task with a live lease, one with an open ask, one blocked by an open task and a watch task.
async function seed(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, name: string): Promise<Seed> {
  const api = await apiAs(playwright, baseURL, `backlog-${name}`);
  const first = `e2e-bl-${name}-a`;
  const second = `e2e-bl-${name}-b`;
  await post(api, '/api/v1/initiatives', { slug: first, title: `Backlog ${name} first` });
  await post(api, '/api/v1/initiatives', { slug: second, title: `Backlog ${name} second` });
  const task = async (initiative: string, title: string, extra: object = {}) =>
    (await post<{ ref: string }>(api, '/api/v1/tasks', { initiative, title, ...extra })).ref;
  const one = await task(first, 'Ready one');
  const two = await task(first, 'Ready two');
  const three = await task(first, 'Ready three');
  await post(api, `/api/v1/tasks/${three}/move`, { top: true }, 200);
  const other = await task(second, 'Other ready');
  const leased = await task(first, 'Leased task');
  await post(api, '/api/v1/leases', { task: leased, intent: 'working', resources: [`repo:e2e-bl-${name}`] });
  const asking = await task(first, 'Asking task');
  await post(api, '/api/v1/asks', { task: asking, question: 'Which way?' });
  const blocked = await task(first, 'Blocked task');
  const blocker = await task(second, 'Blocker task');
  await post(api, `/api/v1/tasks/${blocked}/deps/${blocker}`, {}, 200);
  const watch = await task(first, 'Watch task', { kind: 'watch', cadence_seconds: 900 });
  return { api, first, second, ready: [three, one, two, other, blocker], absent: { lease: leased, ask: asking, blocked, watch } };
}

const groupOf = (page: Page, slug: string) => page.locator(`[data-testid=backlog-group][data-initiative="${slug}"]`);
const tile = (page: Page, ref: string) => page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`);
const refsIn = (page: Page, slug: string) => groupOf(page, slug).locator('[data-testid=backlog-tile]').evaluateAll((tiles) => tiles.map((t) => t.getAttribute('data-ref')));

for (const vp of layoutViewports) {
  test.describe(`Backlog at ${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size });

    test('shows the ready tasks grouped by initiative in rank order and leaves out the ones that are not ready', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-groups`);
      await page.goto('/#/backlog');
      await expect(groupOf(page, s.first)).toBeVisible(FIVE_SECONDS);
      await expect(groupOf(page, s.second)).toBeVisible(FIVE_SECONDS);
      // Rank order inside the first initiative: the third task was moved to the top.
      await expect.poll(() => refsIn(page, s.first), FIVE_SECONDS).toEqual(s.ready.slice(0, 3));
      expect(await refsIn(page, s.second)).toEqual(s.ready.slice(3));
      // The first initiative's group comes before the second's, which it was created before.
      const slugs = await page.locator('[data-testid=backlog-group]').evaluateAll((groups) => groups.map((g) => g.getAttribute('data-initiative')));
      expect(slugs.indexOf(s.first)).toBeGreaterThanOrEqual(0);
      expect(slugs.indexOf(s.first)).toBeLessThan(slugs.indexOf(s.second));
      // Each group names its count and links to its initiative's page.
      await expect(groupOf(page, s.first).getByTestId('backlog-group-count')).toHaveText('3');
      await expect(groupOf(page, s.second).getByTestId('backlog-group-count')).toHaveText('2');
      await expect(groupOf(page, s.first).getByTestId('backlog-group-link')).toHaveAttribute('href', `#/i/${s.first}`);
      // A live lease, an open ask, an open dependency and a watch task are not drawn.
      for (const ref of Object.values(s.absent)) await expect(tile(page, ref)).toHaveCount(0);
      await s.api.dispose();
    });

    test('a task changed through the API appears or leaves within 5 s, with no skeleton and the tiles kept', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-live`);
      await page.goto('/#/backlog');
      await expect(tile(page, s.ready[0]!)).toBeVisible(FIVE_SECONDS);
      // A skeleton drawn at any time from now on is recorded, and the first tile is marked: a redraw would lose the mark.
      await page.evaluate((ref) => {
        const w = window as unknown as { skeletons: number };
        w.skeletons = 0;
        new MutationObserver((records) => {
          for (const r of records) for (const n of r.addedNodes) if (n instanceof Element && n.querySelector('[data-testid=backlog-skeleton]')) w.skeletons += 1;
        }).observe(document.body, { childList: true, subtree: true });
        document.querySelector(`[data-testid=backlog-tile][data-ref="${ref}"]`)!.setAttribute('data-marked', 'yes');
      }, s.ready[0]!);

      const added = await post<{ ref: string }>(s.api, '/api/v1/tasks', { initiative: s.first, title: 'Appears live' });
      await expect(tile(page, added.ref)).toBeVisible(FIVE_SECONDS);
      await expect(groupOf(page, s.first).getByTestId('backlog-group-count')).toHaveText('4', FIVE_SECONDS);

      await post(s.api, '/api/v1/leases', { task: added.ref, intent: 'taking it', resources: [`repo:e2e-bl-${vp.name}-live-2`] });
      await expect(tile(page, added.ref)).toHaveCount(0, FIVE_SECONDS);
      await post(s.api, `/api/v1/tasks/${s.ready[1]}/done`, {}, 200);
      await expect(tile(page, s.ready[1]!)).toHaveCount(0, FIVE_SECONDS);
      await expect(groupOf(page, s.first).getByTestId('backlog-group-count')).toHaveText('2', FIVE_SECONDS);

      await expect(tile(page, s.ready[0]!)).toHaveAttribute('data-marked', 'yes');
      expect(await page.evaluate(() => (window as unknown as { skeletons: number }).skeletons)).toBe(0);
      await s.api.dispose();
    });

    test('a task that becomes ready appears when the task holding it up is done', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-unblock`);
      await page.goto('/#/backlog');
      await expect(tile(page, s.ready[0]!)).toBeVisible(FIVE_SECONDS);
      await expect(tile(page, s.absent.blocked)).toHaveCount(0);
      await post(s.api, `/api/v1/tasks/${s.ready[4]}/done`, {}, 200);
      await expect(tile(page, s.absent.blocked)).toBeVisible(FIVE_SECONDS);
      await s.api.dispose();
    });

    test('tiles are cards: one column on the phone, a grid from 768 px, inside the wide cap, with no horizontal scroll', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-layout`);
      await page.goto('/#/backlog');
      await expect(tile(page, s.ready[0]!)).toBeVisible(FIVE_SECONDS);
      const measured = await page.evaluate((slug) => {
        const list = document.querySelector(`[data-initiative="${slug}"] [data-testid=backlog-tiles]`)!;
        const view = document.querySelector('[data-testid=backlog-view]')!.getBoundingClientRect();
        const rects = [...list.children].map((c) => c.getBoundingClientRect());
        return {
          columns: getComputedStyle(list).gridTemplateColumns.split(' ').length,
          xs: new Set(rects.map((r) => Math.round(r.left))).size,
          radius: getComputedStyle(list.children[0]!).borderTopLeftRadius,
          viewWidth: view.width,
          overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
        };
      }, s.first);
      expect(measured.overflow).toBeLessThanOrEqual(0);
      expect(measured.viewWidth).toBeLessThanOrEqual(1280);
      expect(measured.radius).not.toBe('0px');
      if (vp.size.width < 768) {
        expect(measured.columns).toBe(1);
        expect(measured.xs).toBe(1);
      } else {
        expect(measured.columns).toBeGreaterThanOrEqual(2);
        expect(measured.xs).toBeGreaterThanOrEqual(2);
      }
      await s.api.dispose();
    });
  });
}

test('an empty backlog names the quick-add box', async ({ page }) => {
  // Every ready task of the board is hidden by a route that answers an empty page, so the test needs no empty board.
  await page.route('**/api/v1/tasks?*', (route) => route.fulfill({ json: { items: [] } }));
  await page.goto('/#/backlog');
  await expect(page.getByTestId('backlog-empty')).toContainText('quick-add box', FIVE_SECONDS);
  await expect(page.getByTestId('backlog-group')).toHaveCount(0);
});
