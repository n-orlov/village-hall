import { expect, type APIRequestContext, type Page, type PlaywrightTestArgs } from '@playwright/test';
import { test } from './fixtures';
import { phone } from './viewports';

// R13 caps (SPEC 11, Wide layout): at 2560x1080 and 3440x1440 the single-table views keep their content at most 1280 px
// wide, centred in the main column (left and right margins equal within 2 px), the Timeline frame takes the whole main
// column, and long text (a task description) is held to 75 characters a line. Everything is measured by bounding box and
// computed style, never by pixels. At the phone viewport (a layout spec keeps its phone variant, SPEC 15.2) the same
// views are below the cap: each takes the whole main column, and the description keeps its 75ch measure.
const viewports = [
  { name: 'wide', size: { width: 2560, height: 1080 } },
  { name: 'ultrawide', size: { width: 3440, height: 1440 } },
] as const;
const CAP = 1280;
const FIVE_SECONDS = { timeout: 5000 };

async function post<T = Record<string, never>>(api: APIRequestContext, path: string, data: object, status = 201): Promise<T> {
  const response = await api.post(path, { data });
  expect(response.status(), `${path} ${await response.text()}`).toBe(status);
  return (await response.json()) as T;
}

function apiContext(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined) {
  return playwright.request.newContext({
    baseURL,
    extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'playwright' },
  });
}

// The content box of the main column: its bounding box less its padding.
async function mainColumn(page: Page) {
  return page.locator('#main').evaluate((el) => {
    const box = el.getBoundingClientRect();
    const style = getComputedStyle(el);
    const left = box.left + parseFloat(style.paddingLeft);
    const right = box.right - parseFloat(style.paddingRight);
    return { left, right, width: right - left };
  });
}

async function expectCappedAndCentred(page: Page, table: string) {
  const box = (await page.locator(table).boundingBox())!;
  const column = await mainColumn(page);
  expect(box.width).toBeLessThanOrEqual(CAP);
  // The column is wider than the cap, so a capped table leaves a margin on each side.
  expect(column.width).toBeGreaterThan(CAP);
  const left = box.x - column.left;
  const right = column.right - (box.x + box.width);
  expect(left).toBeGreaterThan(0);
  expect(Math.abs(left - right)).toBeLessThanOrEqual(2);
}

for (const vp of viewports) {
  test.describe(`${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size });

    test('the Initiatives table is at most 1280 px wide and centred in the main column', async ({ page }) => {
      await page.goto('/#/initiatives');
      await expect(page.locator('section[aria-labelledby=initiatives-heading] table')).toBeVisible(FIVE_SECONDS);
      await expectCappedAndCentred(page, 'section[aria-labelledby=initiatives-heading] table');
    });

    test('the Archive table is at most 1280 px wide and centred in the main column', async ({ page, playwright, baseURL }) => {
      const api = await apiContext(playwright, baseURL);
      const slug = `e2e-wide-arc-${vp.name}`;
      await post(api, '/api/v1/initiatives', { slug, title: `Wide archive ${vp.name}` });
      const task = await post<{ ref: string }>(api, '/api/v1/tasks', { initiative: slug, title: 'Closed for the wide archive' });
      await post(api, `/api/v1/tasks/${task.ref}/close`, { resolution: 'dropped' }, 200);
      await page.goto('/#/archive?window=7');
      await expect(page.getByTestId('archive-view').locator('table')).toBeVisible(FIVE_SECONDS);
      await expectCappedAndCentred(page, '[data-testid=archive-view] table');
    });

    test('Notes, API keys and Actors keep their content at most 1280 px wide and centred', async ({ page }) => {
      for (const [hash, section] of [
        ['#/notes', '[data-testid=notes-view]'],
        ['#/actors', '[data-testid=actors-view]'],
        ['#/settings/keys', 'section[aria-labelledby=keys-heading]'],
      ]) {
        await page.goto(`/${hash}`);
        await expect(page.locator(section)).toBeVisible(FIVE_SECONDS);
        await expectCappedAndCentred(page, section);
      }
    });

    test('the Timeline frame is as wide as the main column', async ({ page }) => {
      await page.goto('/#/timeline');
      const chart = page.getByTestId('timeline-chart');
      await expect(chart).toBeVisible(FIVE_SECONDS);
      const box = (await chart.boundingBox())!;
      const column = await mainColumn(page);
      expect(column.width).toBeGreaterThan(CAP);
      expect(Math.abs(box.width - column.width)).toBeLessThanOrEqual(2);
      expect(Math.abs(box.x - column.left)).toBeLessThanOrEqual(2);
    });

    // R13: the Backlog is one list and keeps the single-list cap in each of its states (SPEC 11, Backlog view). Each test seeds
    // an initiative of its own: three ready tasks and a fourth that waits on the first, so Show not ready adds a tile with a chip.
    async function seedBacklog(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, name: string) {
      const api = await apiContext(playwright, baseURL);
      const slug = `e2e-wide-bl-${vp.name}-${name}`;
      await post(api, '/api/v1/initiatives', { slug, title: `Wide backlog ${name} ${vp.name}` });
      const refs: string[] = [];
      for (const title of ['First ready', 'Second ready', 'Third ready']) refs.push((await post<{ ref: string }>(api, '/api/v1/tasks', { initiative: slug, title })).ref);
      const blocked = (await post<{ ref: string }>(api, '/api/v1/tasks', { initiative: slug, title: 'Waits on the first' })).ref;
      await post(api, `/api/v1/tasks/${blocked}/deps/${refs[0]}`, {}, 200);
      return { slug, refs, blocked };
    }

    // The cap holds for the view and for what is drawn in it: the group's tiles stay inside the view's box, and the quick-add form too.
    // Every box is read in one DOM snapshot: with Show not ready on, the worker's shared board lists hundreds of groups, and one
    // round trip per group both outran the test timeout on CI and raced live refresh re-rendering the list mid-loop (Jenkins 636).
    async function expectBacklogCapped(page: Page) {
      await expectCappedAndCentred(page, '[data-testid=backlog-view]');
      const { view, inners } = await page.getByTestId('backlog-view').evaluate((el) => {
        const rect = (e: Element) => {
          const r = e.getBoundingClientRect();
          return { x: r.x, width: r.width };
        };
        const all = (id: string) => Array.from(document.querySelectorAll(`[data-testid="${id}"]`), rect);
        return { view: rect(el), inners: { 'backlog-quickadd': all('backlog-quickadd'), 'backlog-tiles': all('backlog-tiles') } };
      });
      for (const [inner, boxes] of Object.entries(inners)) {
        for (const box of boxes) {
          expect(box.width, inner).toBeLessThanOrEqual(CAP);
          expect(box.x, inner).toBeGreaterThanOrEqual(view.x - 0.5);
          expect(box.x + box.width, inner).toBeLessThanOrEqual(view.x + view.width + 0.5);
        }
      }
    }

    const tile = (page: Page, ref: string) => page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`);

    test('the Backlog keeps the single-list cap with Show not ready on', async ({ page, playwright, baseURL }) => {
      const seed = await seedBacklog(playwright, baseURL, 'notready');
      await page.goto('/#/backlog');
      await expect(tile(page, seed.refs[0]!)).toBeVisible(FIVE_SECONDS);
      await page.getByTestId('backlog-notready').check();
      await expect(tile(page, seed.blocked).getByTestId('backlog-tile-chip')).toHaveCount(1, FIVE_SECONDS);
      await expectBacklogCapped(page);
    });

    test('the Backlog keeps the single-list cap with a drag in progress', async ({ page, playwright, baseURL }) => {
      const seed = await seedBacklog(playwright, baseURL, 'drag');
      await page.goto('/#/backlog');
      await expect(tile(page, seed.refs[0]!)).toBeVisible(FIVE_SECONDS);
      // Earlier tests of this worker's board leave groups above this one: the first tile's handle is brought into view first.
      const grip = tile(page, seed.refs[0]!).getByTestId('backlog-tile-handle');
      await grip.scrollIntoViewIfNeeded();
      const handle = (await grip.boundingBox())!;
      const from = { x: handle.x + handle.width / 2, y: handle.y + handle.height / 2 };
      await page.mouse.move(from.x, from.y);
      await page.mouse.down();
      await page.mouse.move(from.x + 6, from.y + 6, { steps: 3 });
      await expect(tile(page, seed.refs[0]!)).toHaveAttribute('data-dragging', 'true');
      await tile(page, seed.refs[1]!).evaluate((el) => el.scrollIntoView({ block: 'center' }));
      const target = (await tile(page, seed.refs[1]!).boundingBox())!;
      await page.mouse.move(target.x + target.width * 0.25, target.y + target.height / 2, { steps: 12 });
      // The button stays down for the measurement: the tile is lifted and the placeholder shows the drop position.
      await expect(page.getByTestId('backlog-drop-placeholder')).toHaveCount(1, FIVE_SECONDS);
      try {
        await expectBacklogCapped(page);
      } finally {
        await page.keyboard.press('Escape');
        await page.mouse.up();
      }
    });

    test('an empty Backlog keeps the single-list cap', async ({ page }) => {
      // Every ready task of the board is hidden by a route that answers an empty page, so the view needs no empty board.
      await page.route('**/api/v1/tasks?*', (route) => route.fulfill({ json: { items: [] } }));
      await page.goto('/#/backlog');
      await expect(page.getByTestId('backlog-empty')).toBeVisible(FIVE_SECONDS);
      await expectBacklogCapped(page);
    });

    test('the Backlog keeps the single-list cap behind its open task dialog', async ({ page, playwright, baseURL }) => {
      const seed = await seedBacklog(playwright, baseURL, 'dialog');
      await page.goto('/#/backlog');
      await tile(page, seed.refs[0]!).getByTestId('backlog-tile-title').click();
      await expect(page.getByRole('dialog', { name: `Task ${seed.refs[0]}` })).toBeVisible(FIVE_SECONDS);
      await expectBacklogCapped(page);
    });

    // R11/R13: from 768 px every sorted table sorts through the buttons of its column headers. The three capped tables keep the cap
    // once sorted; the Tasks list and the initiative page's table are not capped (SPEC 11) and stay inside the main column.
    const sortedTables = [
      { name: 'Initiatives', hash: '#/initiatives', table: 'section[aria-labelledby=initiatives-heading] table', header: 'sort-title', capped: true },
      { name: 'Archive', hash: '#/archive?window=7', table: '[data-testid=archive-view] table', header: 'sort-item', capped: true },
      { name: 'Actors', hash: '#/actors', table: '[data-testid=actors-view] table', header: 'sort-leases', capped: true },
      { name: 'Tasks', hash: '#/tasks', table: '#main table', header: 'sort-holder', capped: false },
      { name: 'initiative page', hash: '', table: '[data-testid=initiative-page] table', header: 'sort-holder', capped: false },
    ] as const;
    for (const t of sortedTables) {
      test(`the sorted ${t.name} table sorts through its header buttons and ${t.capped ? 'keeps the cap' : 'stays inside the main column'}`, async ({ page, playwright, baseURL }) => {
        const api = await apiContext(playwright, baseURL);
        const slug = `e2e-wide-sort-${vp.name}-${t.name.toLowerCase().replace(' ', '-')}`;
        await post(api, '/api/v1/initiatives', { slug, title: `Wide sorted ${t.name} ${vp.name}` });
        const task = await post<{ ref: string }>(api, '/api/v1/tasks', { initiative: slug, title: 'Sorted at wide' });
        // The Archive lists closed work; the other tables list the open task.
        if (t.name === 'Archive') await post(api, `/api/v1/tasks/${task.ref}/close`, { resolution: 'dropped' }, 200);
        await page.goto(`/${t.hash || `#/i/${slug}`}`);
        const header = page.getByTestId(t.header);
        await expect(header).toBeVisible(FIVE_SECONDS);
        await expect(page.locator(`${t.table} th button`).first()).toBeVisible();
        await header.click();
        await expect(header.locator('xpath=..')).toHaveAttribute('aria-sort', 'ascending', FIVE_SECONDS);
        await header.click();
        await expect(header.locator('xpath=..')).toHaveAttribute('aria-sort', 'descending', FIVE_SECONDS);
        if (t.capped) {
          await expectCappedAndCentred(page, t.table);
        } else {
          const box = (await page.locator(t.table).boundingBox())!;
          const column = await mainColumn(page);
          expect(box.x).toBeGreaterThanOrEqual(column.left - 0.5);
          expect(box.x + box.width).toBeLessThanOrEqual(column.right + 0.5);
        }
      });
    }

    test('a long task description has a max-width of at most 75ch and wraps inside it', async ({ page, playwright, baseURL }) => {
      const api = await apiContext(playwright, baseURL);
      const slug = `e2e-wide-desc-${vp.name}`;
      await post(api, '/api/v1/initiatives', { slug, title: `Wide description ${vp.name}` });
      const words = Array.from({ length: 300 }, (_, i) => `word${i}`).join(' ');
      const task = await post<{ ref: string }>(api, '/api/v1/tasks', { initiative: slug, title: 'Long description', description: words });
      await page.goto(`/#/t/${task.ref}`);
      const description = page.getByTestId('task-description');
      await expect(description).toBeVisible(FIVE_SECONDS);
      // max-width is computed in px; one `ch` is the width of "0" in the element's own font.
      const measured = await description.evaluate((el) => {
        const probe = document.createElement('span');
        probe.style.cssText = 'position:absolute;visibility:hidden;width:1ch';
        el.appendChild(probe);
        const ch = probe.getBoundingClientRect().width;
        probe.remove();
        return { maxWidth: getComputedStyle(el).maxWidth, ch };
      });
      expect(measured.maxWidth).not.toBe('none');
      expect(parseFloat(measured.maxWidth)).toBeLessThanOrEqual(75 * measured.ch + 0.5);
      const width = (await description.boundingBox())!.width;
      expect(width).toBeLessThanOrEqual(75 * measured.ch + 0.5);
    });
  });
}

// Below 1280 px of main column the capped views take the whole column as before (SPEC 11, Wide layout caps), so at the
// phone viewport each section and the Timeline frame are as wide as the main column, with no margin, and a long
// description is held to 75ch and to the column.
async function expectWholeColumn(page: Page, selector: string) {
  const box = (await page.locator(selector).boundingBox())!;
  const column = await mainColumn(page);
  expect(column.width).toBeLessThan(CAP);
  expect(Math.abs(box.width - column.width)).toBeLessThanOrEqual(2);
  expect(Math.abs(box.x - column.left)).toBeLessThanOrEqual(2);
}

test.describe(`${phone.name} ${phone.size.width}x${phone.size.height}`, () => {
  test.use({ viewport: phone.size });

  test('below the cap the Initiatives view takes the whole main column', async ({ page }) => {
    await page.goto('/#/initiatives');
    const section = 'section[aria-labelledby=initiatives-heading]';
    await expect(page.locator(section)).toBeVisible(FIVE_SECONDS);
    await expectWholeColumn(page, section);
  });

  test('below the cap the Archive view takes the whole main column', async ({ page, playwright, baseURL }) => {
    const api = await apiContext(playwright, baseURL);
    const slug = `e2e-wide-arc-${phone.name}`;
    await post(api, '/api/v1/initiatives', { slug, title: `Wide archive ${phone.name}` });
    const task = await post<{ ref: string }>(api, '/api/v1/tasks', { initiative: slug, title: 'Closed for the wide archive' });
    await post(api, `/api/v1/tasks/${task.ref}/close`, { resolution: 'dropped' }, 200);
    await page.goto('/#/archive?window=7');
    await expect(page.getByTestId('archive-view')).toBeVisible(FIVE_SECONDS);
    await expect(page.getByTestId('archive-view').getByText('Closed for the wide archive').first()).toBeVisible(FIVE_SECONDS);
    await expectWholeColumn(page, '[data-testid=archive-view]');
  });

  test('below the cap Notes, API keys and Actors take the whole main column', async ({ page }) => {
    for (const [hash, section] of [
      ['#/notes', '[data-testid=notes-view]'],
      ['#/actors', '[data-testid=actors-view]'],
      ['#/settings/keys', 'section[aria-labelledby=keys-heading]'],
    ]) {
      await page.goto(`/${hash}`);
      await expect(page.locator(section)).toBeVisible(FIVE_SECONDS);
      await expectWholeColumn(page, section);
    }
  });

  test('the Timeline frame is as wide as the main column', async ({ page }) => {
    await page.goto('/#/timeline');
    await expect(page.getByTestId('timeline-chart')).toBeVisible(FIVE_SECONDS);
    await expectWholeColumn(page, '[data-testid=timeline-chart]');
  });

  test('a long task description keeps a max-width of at most 75ch and stays inside the main column', async ({ page, playwright, baseURL }) => {
    const api = await apiContext(playwright, baseURL);
    const slug = `e2e-wide-desc-${phone.name}`;
    await post(api, '/api/v1/initiatives', { slug, title: `Wide description ${phone.name}` });
    const words = Array.from({ length: 300 }, (_, i) => `word${i}`).join(' ');
    const task = await post<{ ref: string }>(api, '/api/v1/tasks', { initiative: slug, title: 'Long description', description: words });
    await page.goto(`/#/t/${task.ref}`);
    const description = page.getByTestId('task-description');
    await expect(description).toBeVisible(FIVE_SECONDS);
    const measured = await description.evaluate((el) => {
      const probe = document.createElement('span');
      probe.style.cssText = 'position:absolute;visibility:hidden;width:1ch';
      el.appendChild(probe);
      const ch = probe.getBoundingClientRect().width;
      probe.remove();
      return { maxWidth: getComputedStyle(el).maxWidth, ch };
    });
    expect(measured.maxWidth).not.toBe('none');
    expect(parseFloat(measured.maxWidth)).toBeLessThanOrEqual(75 * measured.ch + 0.5);
    const box = (await description.boundingBox())!;
    const column = await mainColumn(page);
    expect(box.width).toBeLessThanOrEqual(75 * measured.ch + 0.5);
    expect(box.x).toBeGreaterThanOrEqual(column.left - 0.5);
    expect(box.x + box.width).toBeLessThanOrEqual(column.right + 0.5);
  });
});
