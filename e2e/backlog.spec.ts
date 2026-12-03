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
    test.use({ viewport: vp.size, permissions: ['clipboard-read', 'clipboard-write'] });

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

    // A task with a description, own tags and an initiative tag, in its own initiative.
    async function richTask(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, name: string, title: string, description: string) {
      const api = await apiAs(playwright, baseURL, `backlog-${name}`);
      const slug = `e2e-bl-${name}`;
      await post(api, '/api/v1/initiatives', { slug, title: `Backlog ${name}`, tags: ['from-initiative'] });
      const { ref } = await post<{ ref: string }>(api, '/api/v1/tasks', { initiative: slug, title, description, tags: ['alpha', 'beta'] });
      await api.dispose();
      return { slug, ref };
    }

    test('a tile shows its title as a button, the ref, its own tags, its age and the hint', async ({ page, playwright, baseURL }) => {
      const s = await richTask(playwright, baseURL, `${vp.name}-tile`, 'Tile details', '\n## The **first** line with [a link](https://example.com)\nSecond line');
      await page.goto('/#/backlog');
      const t = tile(page, s.ref);
      await expect(t).toBeVisible(FIVE_SECONDS);
      await expect(t.getByRole('button', { name: 'Tile details', exact: true })).toBeVisible();
      await expect(t.getByTestId('backlog-tile-ref')).toHaveText(s.ref);
      await expect(t.getByTestId('backlog-tile-hint')).toHaveText('The first line with a link');
      await expect(t.getByTestId('backlog-tile-age')).toHaveText(/just now|minutes? ago/);
      // The task's own tags only: the initiative's tag is not a chip of the tile.
      await expect(t.getByTestId('task-tag')).toHaveText([/^alpha/, /^beta/]);
      await expect(t.getByTestId('backlog-tile-copy')).toHaveText('Copy vh start');
    });

    test('the hint keeps literal text: a heading\'s closing # run goes, a code span stays as written', async ({ page, playwright, baseURL }) => {
      const h = await richTask(playwright, baseURL, `${vp.name}-hinthead`, 'Closed heading', '## Build status ##\nmore');
      const c = await richTask(playwright, baseURL, `${vp.name}-hintcode`, 'Code span', 'Run `deploy_prod` after snake_case_name');
      await page.goto('/#/backlog');
      await expect(tile(page, h.ref).getByTestId('backlog-tile-hint')).toHaveText('Build status', FIVE_SECONDS);
      await expect(tile(page, c.ref).getByTestId('backlog-tile-hint')).toHaveText('Run deploy_prod after snake_case_name', FIVE_SECONDS);
    });

    test('a task without a description has no hint', async ({ page, playwright, baseURL }) => {
      const s = await richTask(playwright, baseURL, `${vp.name}-nohint`, 'No hint here', '');
      await page.goto('/#/backlog');
      await expect(tile(page, s.ref)).toBeVisible(FIVE_SECONDS);
      await expect(tile(page, s.ref).getByTestId('backlog-tile-hint')).toHaveCount(0);
    });

    test('clicking the title opens the task dialog on a new history entry, and Back closes it', async ({ page, playwright, baseURL }) => {
      const s = await richTask(playwright, baseURL, `${vp.name}-dialog`, 'Open me', 'Body');
      await page.goto('/#/backlog');
      await expect(tile(page, s.ref)).toBeVisible(FIVE_SECONDS);
      const before = await page.evaluate(() => history.length);
      await tile(page, s.ref).getByTestId('backlog-tile-title').click();
      const dialog = page.getByRole('dialog', { name: `Task ${s.ref}` });
      await expect(dialog.getByTestId('task-title')).toHaveText('Open me', FIVE_SECONDS);
      expect(await page.evaluate(() => history.length)).toBe(before + 1);
      expect(await page.evaluate(() => (history.state as { preview?: boolean } | null)?.preview === true)).toBe(true);
      expect(page.url()).toContain(`task=${s.ref}`);
      await page.goBack();
      await expect(dialog).toHaveCount(0);
      expect(page.url()).not.toContain('task=');
      await expect(page.getByTestId('backlog-view')).toBeVisible();
      await page.goForward();
      await expect(dialog).toBeVisible(FIVE_SECONDS);
    });

    test('Copy vh start puts the exact command on the clipboard, escaping quotes and backslashes, and toasts it', async ({ page, playwright, baseURL }) => {
      const title = 'Say "hi" in C:\\tmp';
      const s = await richTask(playwright, baseURL, `${vp.name}-copy`, title, '');
      await page.goto('/#/backlog');
      await expect(tile(page, s.ref)).toBeVisible(FIVE_SECONDS);
      await tile(page, s.ref).getByTestId('backlog-tile-copy').click();
      const command = `vh start ${s.ref} "Say \\"hi\\" in C:\\\\tmp"`;
      expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(command);
      await expect(page.getByTestId('toast')).toHaveText(`Copied: ${command}`, FIVE_SECONDS);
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

    test('Show not ready and Show watch add the held-up tasks, each with the chip that names why, and both start off', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-toggles`);
      await page.goto('/#/backlog');
      await expect(tile(page, s.ready[0]!)).toBeVisible(FIVE_SECONDS);
      await expect(page.getByTestId('backlog-notready')).not.toBeChecked();
      await expect(page.getByTestId('backlog-watch')).not.toBeChecked();
      for (const ref of Object.values(s.absent)) await expect(tile(page, ref)).toHaveCount(0);

      // Show not ready: the work tasks that are held up, each with its reason; a ready task has no chip and the watch task is still out.
      await page.getByTestId('backlog-notready').check();
      await expect(tile(page, s.absent.lease)).toBeVisible(FIVE_SECONDS);
      await expect(tile(page, s.absent.lease).getByTestId('backlog-tile-chip')).toHaveAttribute('data-chip', 'active');
      await expect(tile(page, s.absent.ask).getByTestId('backlog-tile-chip')).toHaveAttribute('data-chip', 'asking');
      await expect(tile(page, s.absent.blocked).getByTestId('backlog-tile-chip')).toHaveAttribute('data-chip', 'blocked');
      await expect(tile(page, s.ready[0]!).getByTestId('backlog-tile-chip')).toHaveCount(0);
      await expect(tile(page, s.absent.watch)).toHaveCount(0);
      expect(page.url()).toContain('notready=1');

      // Show watch too: the watch task joins with a watch chip.
      await page.getByTestId('backlog-watch').check();
      await expect(tile(page, s.absent.watch)).toBeVisible(FIVE_SECONDS);
      await expect(tile(page, s.absent.watch).getByTestId('backlog-tile-chip')).toHaveAttribute('data-chip', 'watch');
      await expect(tile(page, s.absent.lease)).toBeVisible();

      // Show watch alone: the watch task and the ready tasks, but nothing held up.
      await page.getByTestId('backlog-notready').uncheck();
      await expect(tile(page, s.absent.lease)).toHaveCount(0, FIVE_SECONDS);
      await expect(tile(page, s.absent.watch)).toBeVisible();
      await expect(tile(page, s.ready[0]!)).toBeVisible();

      await page.getByTestId('backlog-watch').uncheck();
      await expect(tile(page, s.absent.watch)).toHaveCount(0, FIVE_SECONDS);
      await s.api.dispose();
    });

    test('the tag and initiative filter and the toggles persist across a nav round trip with one GET /tasks, and Clear filters forgets them', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-persist`);
      const tag = `e2e-bl-tag-${vp.name}`;
      const tagged = (await post<{ ref: string }>(s.api, '/api/v1/tasks', { initiative: s.first, title: 'Tagged ready', tags: [tag] })).ref;
      const taggedLeased = (await post<{ ref: string }>(s.api, '/api/v1/tasks', { initiative: s.first, title: 'Tagged leased', tags: [tag] })).ref;
      await post(s.api, '/api/v1/leases', { task: taggedLeased, intent: 'working', resources: [`repo:e2e-bl-${vp.name}-persist-t`] });
      await page.goto('/#/backlog');
      await expect(tile(page, tagged)).toBeVisible(FIVE_SECONDS);
      if ((await page.getByTestId('chip-toggle').getAttribute('aria-expanded')) === 'false') await page.getByTestId('chip-toggle').click();
      await page.locator(`[data-testid=chip-tag][data-tag="${tag}"]`).click();
      await page.locator(`[data-testid=chip-initiative][data-initiative="${s.first}"]`).click();
      await page.getByTestId('backlog-notready').check();
      await expect(tile(page, taggedLeased)).toBeVisible(FIVE_SECONDS);
      await expect(tile(page, tagged)).toBeVisible();
      await expect(tile(page, s.ready[0]!)).toHaveCount(0);
      await expect(groupOf(page, s.second)).toHaveCount(0);
      const query = `initiative=${s.first}&tag=${tag}&notready=1`;
      expect(page.url()).toContain(`#/backlog?${query}`);
      expect(await page.evaluate(() => localStorage.getItem('vh.view.v1.backlog'))).toBe(JSON.stringify({ v: 1, query }));

      // Away to Tasks and back by the bare route: the saved query is restored before the one fetch.
      await page.evaluate(() => (window.location.hash = '#/tasks'));
      await expect(page.getByTestId('backlog-view')).toHaveCount(0, FIVE_SECONDS);
      await expect(page.getByTestId('tasks-view')).toBeVisible(FIVE_SECONDS);
      const reads: string[] = [];
      page.on('request', (request) => {
        const url = new URL(request.url());
        if (url.pathname === '/api/v1/tasks' && url.searchParams.get('sort') === 'rank') reads.push(url.search);
      });
      await page.evaluate(() => (window.location.hash = '#/backlog'));
      await expect(tile(page, taggedLeased)).toBeVisible(FIVE_SECONDS);
      await expect(tile(page, tagged)).toBeVisible();
      await expect(page.getByTestId('backlog-notready')).toBeChecked();
      expect(page.url()).toContain(`#/backlog?${query}`);
      expect(reads).toHaveLength(1);
      expect(new URLSearchParams(reads[0]).getAll('tag')).toEqual([tag]);
      expect(new URLSearchParams(reads[0]).getAll('initiative')).toEqual([s.first]);
      expect(new URLSearchParams(reads[0]).has('ready')).toBe(false);

      await page.getByTestId('clear-filters').click();
      await expect(page.getByTestId('backlog-notready')).not.toBeChecked();
      await expect(tile(page, s.ready[0]!)).toBeVisible(FIVE_SECONDS);
      await expect(tile(page, taggedLeased)).toHaveCount(0);
      expect(page.url()).toMatch(/#\/backlog$/);
      expect(await page.evaluate(() => localStorage.getItem('vh.view.v1.backlog'))).toBeNull();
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
