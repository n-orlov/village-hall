import { expect, type Locator, type Page, type PlaywrightTestArgs } from '@playwright/test';
import { test } from './fixtures';
import { actorApi, created, openFold, seedFlight } from './now';

// R6: the shared density preference changes the real row height on every list view at desktop, Now and Timeline included
// (Compact, the default, fits more rows; Sparse is the roomy layout), the Timeline's bars stay on their lanes of the row,
// and a phone keeps its 44 px targets in both densities. Each test seeds an initiative of its own and filters to it.
const DENSITY_KEY = 'vh.density.v1';
const DESKTOP = { width: 1440, height: 900 };
const PHONE = { width: 390, height: 844 };
const SNAP = 1 / 32;

const height = async (row: Locator) => (await row.boundingBox())!.height;

/** The row's height under Compact, then (switched with the sidebar's radio, no reload) under Sparse. */
async function compactThenSparse(page: Page, row: Locator): Promise<{ compact: number; sparse: number }> {
  await expect(page.locator('html')).toHaveAttribute('data-density', 'compact');
  await expect(row).toBeVisible();
  const compact = await height(row);
  await page.getByTestId('display-controls-sidebar').getByRole('radio', { name: 'Sparse' }).check({ force: true });
  await expect(page.locator('html')).toHaveAttribute('data-density', 'sparse');
  await expect.poll(() => height(row), { message: 'the row takes the Sparse height' }).not.toBe(compact);
  return { compact, sparse: await height(row) };
}

test.describe('desktop 1440x900', () => {
  test.use({ viewport: DESKTOP });

  test('Now: a flight row is shorter in Compact than in Sparse', async ({ page, playwright, baseURL }) => {
    const seed = await seedFlight(playwright, baseURL, 'dens-flight');
    await page.goto(`/#/now?initiative=${seed.slug}`);
    const { compact, sparse } = await compactThenSparse(page, page.locator(`[data-testid="flight-row"][data-task="${seed.live}"]`));
    expect(compact, `compact ${compact}px, sparse ${sparse}px`).toBeLessThan(sparse - 8);
    await seed.api.dispose();
  });

  test('Now: a Recently touched row is shorter in Compact than in Sparse', async ({ page, playwright, baseURL }) => {
    const seed = await seedFlight(playwright, baseURL, 'dens-recent');
    await page.goto(`/#/now?initiative=${seed.slug}`);
    const { compact, sparse } = await compactThenSparse(page, page.locator(`[data-testid="recent-row"][data-task="${seed.ended}"]`));
    expect(compact, `compact ${compact}px, sparse ${sparse}px`).toBeLessThan(sparse - 8);
    await seed.api.dispose();
  });

  test('Now: an open ask in Needs me is shorter in Compact than in Sparse', async ({ page, playwright, baseURL }) => {
    const seed = await seedFlight(playwright, baseURL, 'dens-ask');
    const response = await seed.api.post('/api/v1/asks', { data: { task: seed.live, question: 'Which density?' } });
    expect(response.status(), await response.text()).toBe(201);
    await page.addInitScript(() => {
      const open = { asks: true, expired: true, watches: true, done: true };
      localStorage.setItem('vh.now.layout.v1', JSON.stringify({ columns: [{ width: 0.5, widgets: ['asks', 'expired', 'watches', 'done'] }, { width: 0.5, widgets: ['flight', 'recent'] }], heights: {}, open }));
    });
    await page.goto(`/#/now?initiative=${seed.slug}`);
    const { compact, sparse } = await compactThenSparse(page, page.locator('[data-testid="attention-item"][data-section="open_asks"]').first());
    expect(compact, `compact ${compact}px, sparse ${sparse}px`).toBeLessThan(sparse - 8);
    await seed.api.dispose();
  });

  test('Timeline: a task row and an initiative row are shorter in Compact, and the bars stay on their lanes', async ({ page, playwright, baseURL }) => {
    const seed = await seedFlight(playwright, baseURL, 'dens-tl');
    await page.goto(`/#/timeline?initiative=${seed.slug}`);
    const label = page.locator('.vis-labelset .vis-label.tl-task').filter({ hasText: seed.live }).first();
    const initiative = page.locator('.vis-labelset .vis-label.tl-initiative').first();
    await expect(initiative).toBeVisible();
    const lane = async () => {
      const bar = page.locator(`.vis-item.tl-actual[data-id="act:${seed.live}"]`);
      await expect(bar).toBeVisible();
      return { top: (await bar.boundingBox())!.y - (await label.boundingBox())!.y, barHeight: await height(bar), row: await height(label) };
    };
    await expect(label).toBeVisible();
    const compactLane = await lane();
    const compactInitiative = await height(initiative);
    expect(compactLane.row).toBeCloseTo(40, 0);
    expect(compactInitiative).toBeCloseTo(32, 0);
    expect(compactLane.top).toBeCloseTo(8, 0); // the actual span rides the row's lane
    expect(compactLane.top + compactLane.barHeight).toBeLessThanOrEqual(compactLane.row);

    await page.getByTestId('display-controls-sidebar').getByRole('radio', { name: 'Sparse' }).check({ force: true });
    await expect.poll(() => height(label)).toBeCloseTo(52, 0);
    expect(await height(initiative)).toBeCloseTo(44, 0);
    const sparseLane = await lane();
    expect(sparseLane.top).toBeCloseTo(12, 0);
    expect(sparseLane.top + sparseLane.barHeight).toBeLessThanOrEqual(sparseLane.row);

    await page.getByTestId('display-controls-sidebar').getByRole('radio', { name: 'Compact' }).check({ force: true });
    await expect.poll(() => height(label)).toBeCloseTo(40, 0); // and back: the chart follows the switch both ways
    await seed.api.dispose();
  });

  test('Timeline: the labels line up with their rows in Compact (every label sits under the one above)', async ({ page, playwright, baseURL }) => {
    const seed = await seedFlight(playwright, baseURL, 'dens-tl-align');
    await page.goto(`/#/timeline?initiative=${seed.slug}`);
    await expect(page.locator('.vis-labelset .vis-label.tl-task')).toHaveCount(2);
    const boxes = await page.locator('.vis-labelset .vis-label').evaluateAll((els) => els.map((el) => el.getBoundingClientRect()).map((r) => ({ top: r.top, bottom: r.bottom })));
    for (let i = 1; i < boxes.length; i += 1) expect(Math.abs(boxes[i]!.top - boxes[i - 1]!.bottom)).toBeLessThanOrEqual(1);
    const groups = await page.locator('.vis-panel.vis-center .vis-foreground > .vis-group').evaluateAll((els) => els.map((el) => el.getBoundingClientRect().height));
    expect(groups.map((h) => Math.round(h))).toEqual(boxes.map((b) => Math.round(b.bottom - b.top)));
    await seed.api.dispose();
  });

  test('Timeline: its controls keep a target of at least 24 px (WCAG 2.5.8) in Compact', async ({ page, playwright, baseURL }) => {
    const seed = await seedFlight(playwright, baseURL, 'dens-tl-targets');
    await page.goto(`/#/timeline?initiative=${seed.slug}`);
    await expect(page.locator('html')).toHaveAttribute('data-density', 'compact');
    for (const id of ['zoom-in', 'zoom-out']) {
      const box = (await page.getByTestId(id).boundingBox())!;
      expect(box.width, id).toBeGreaterThanOrEqual(24);
      expect(box.height, id).toBeGreaterThanOrEqual(24);
    }
    const label = page.locator('.vis-labelset .vis-label.tl-task').first();
    expect(await height(label)).toBeGreaterThanOrEqual(24);
    await seed.api.dispose();
  });

  test('Initiatives: a row is shorter in Compact than in Sparse', async ({ page, playwright, baseURL }) => {
    const seed = await seedFlight(playwright, baseURL, 'dens-init');
    await page.goto(`/#/initiatives`);
    const row = page.getByTestId('initiative-row').filter({ hasText: `Flight dens-init` });
    const { compact, sparse } = await compactThenSparse(page, row);
    expect(compact, `compact ${compact}px, sparse ${sparse}px`).toBeLessThan(sparse);
    await seed.api.dispose();
  });
});

test.describe('phone 390x844', () => {
  test.use({ viewport: PHONE, hasTouch: true });

  for (const density of ['compact', 'sparse'] as const) {
    test(`${density}: the Timeline keeps its 52 px task and 44 px initiative rows`, async ({ page, playwright, baseURL }) => {
      await page.addInitScript(([key, d]) => localStorage.setItem(key!, d!), [DENSITY_KEY, density]);
      const seed = await seedFlight(playwright, baseURL, `dens-tl-phone-${density}`);
      await page.goto(`/#/timeline?initiative=${seed.slug}`);
      await expect(page.locator('html')).toHaveAttribute('data-density', density);
      const label = page.locator('.vis-labelset .vis-label.tl-task').filter({ hasText: seed.live }).first();
      await expect(label).toBeVisible();
      expect(await height(label)).toBeCloseTo(52, 0);
      expect(await height(page.locator('.vis-labelset .vis-label.tl-initiative').first())).toBeCloseTo(44, 0);
      await seed.api.dispose();
    });

    test(`${density}: Now keeps 44 px links and buttons`, async ({ page, playwright, baseURL }) => {
      await page.addInitScript(([key, d]) => localStorage.setItem(key!, d!), [DENSITY_KEY, density]);
      const seed = await seedFlight(playwright, baseURL, `dens-now-phone-${density}`);
      await page.goto(`/#/now?initiative=${seed.slug}`);
      await openFold(page, 'flight');
      const link = page.locator(`[data-testid="flight-row"][data-task="${seed.live}"]`).getByTestId('flight-task');
      await expect(link).toBeVisible();
      const box = (await link.boundingBox())!;
      expect(box.height).toBeGreaterThanOrEqual(44 - SNAP);
      await seed.api.dispose();
    });
  }
});


// ---- R13: the Backlog, its dialogs and the five sorted tables --------------------------------------------------------------------
// The Backlog (Show not ready on, a drag in progress, empty, the task dialog open) and the Tasks, Initiatives, initiative page, Archive
// and Actors tables at the phone, the desktop and the wide viewport, in both densities: a phone keeps 44 px targets in both, and from
// 768 px Compact drops them to 28 px, which the Backlog's controls and the tables' rows follow like every other list page (the dialog
// is not a list page: it keeps 44 px). The phone case measures the 18 new controls and the sorted tables' SortSelect, and a
// landscape phone (844x390, touch) shows the table headers, so SortHeader keeps a 44 px target there.
const WIDE = { width: 2560, height: 1080 };
const LANDSCAPE = { width: 844, height: 390 };
const SLUG = 'e2e-dens-bl';
const ACTOR = 'dens-bl-a';
const MIN_HIT = 44;
const MIN_FONT = 16;
const FIVE_SECONDS = { timeout: 5000 };
const BL_VIEWPORTS = [
  { name: 'phone', size: PHONE, touch: true },
  { name: 'desktop', size: DESKTOP, touch: false },
  { name: 'wide', size: WIDE, touch: false },
] as const;
type Viewport = (typeof BL_VIEWPORTS)[number];

type BlSeed = { refs: string[]; blocked: string; closed: string };
let seededBl: Promise<BlSeed> | undefined;

// One initiative with four ready tasks (tags, a description) and a fifth that depends on the first, so it is not ready, a closed
// task for the Archive, and the actor that made them for Actors.
async function seedBacklog(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined): Promise<BlSeed> {
  const api = await actorApi(playwright, baseURL, ACTOR);
  const made = await api.post('/api/v1/initiatives', { data: { slug: SLUG, title: 'Density Backlog and tables', tags: ['dens'] } });
  expect([201, 409], `seed ${SLUG}: ${made.status()}`).toContain(made.status());
  const refs: string[] = [];
  for (const title of ['Dens bl a', 'Dens bl b', 'Dens bl c', 'Dens bl d']) {
    refs.push((await created(api, '/api/v1/tasks', { initiative: SLUG, title, description: `Body of ${title}`, tags: ['alpha', 'beta'] })).ref);
  }
  const blocked = (await created(api, '/api/v1/tasks', { initiative: SLUG, title: 'Dens bl not ready' })).ref;
  const dep = await api.post(`/api/v1/tasks/${blocked}/deps/${refs[0]}`, { data: {} });
  expect(dep.status(), await dep.text()).toBe(200);
  const closed = (await created(api, '/api/v1/tasks', { initiative: SLUG, title: 'Dens bl closed' })).ref;
  const close = await api.post(`/api/v1/tasks/${closed}/close`, { data: { resolution: 'dropped' } });
  expect(close.status(), await close.text()).toBe(200);
  await api.dispose();
  return { refs, blocked, closed };
}

const seedOnce = (playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined) => (seededBl ??= seedBacklog(playwright, baseURL));
const tile = (page: Page, ref: string) => page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`);
const setDensity = (page: Page, density: string) => page.addInitScript(([key, d]) => localStorage.setItem(key!, d!), [DENSITY_KEY, density]);

async function openBacklog(page: Page, seed: BlSeed): Promise<void> {
  await page.goto('/#/backlog');
  await expect(tile(page, seed.refs[0]!)).toBeVisible();
}

async function openTaskDialog(page: Page, seed: BlSeed, ref: string) {
  await openBacklog(page, seed);
  await tile(page, ref).getByTestId('backlog-tile-title').click();
  const dialog = page.getByRole('dialog', { name: `Task ${ref}` });
  await expect(dialog.getByTestId('edit-task-form')).toBeVisible();
  return dialog;
}

/** Each state opens the Backlog as it is named and answers the control whose height follows the density. */
const BACKLOG_STATES: { name: string; open: (page: Page, seed: BlSeed) => Promise<Locator>; dense: boolean }[] = [
  {
    name: 'Show not ready on',
    dense: true,
    open: async (page, seed) => {
      await openBacklog(page, seed);
      await page.getByTestId('backlog-notready').check();
      await expect(tile(page, seed.blocked)).toBeVisible();
      return tile(page, seed.blocked).getByTestId('backlog-tile-title');
    },
  },
  {
    name: 'a drag in progress',
    dense: true,
    open: async (page, seed) => {
      await openBacklog(page, seed);
      await page.locator(`[data-testid=backlog-group][data-initiative="${SLUG}"]`).evaluate((el) => el.scrollIntoView());
      await page.evaluate(() => window.scrollBy(0, -140));
      const handle = (await tile(page, seed.refs[0]!).getByTestId('backlog-tile-handle').boundingBox())!;
      const target = (await tile(page, seed.refs[2]!).boundingBox())!;
      const from = { x: handle.x + handle.width / 2, y: handle.y + handle.height / 2 };
      await page.mouse.move(from.x, from.y);
      await page.mouse.down();
      await page.mouse.move(from.x + 6, from.y + 6, { steps: 3 });
      await page.mouse.move(target.x + target.width * 0.25, target.y + target.height * 0.25, { steps: 12 });
      await expect(tile(page, seed.refs[0]!)).toHaveAttribute('data-dragging', 'true');
      return tile(page, seed.refs[1]!).getByTestId('backlog-tile-title');
    },
  },
  {
    name: 'empty',
    dense: true,
    open: async (page) => {
      await page.route('**/api/v1/tasks?*', (route) => route.fulfill({ json: { items: [] } }));
      await page.goto('/#/backlog');
      await expect(page.getByTestId('backlog-empty')).toBeVisible();
      return page.getByTestId('backlog-quickadd-add');
    },
  },
  {
    name: 'the task dialog open',
    dense: false,
    open: async (page, seed) => (await openTaskDialog(page, seed, seed.refs[3]!)).getByTestId('edit-cancel'),
  },
];

/** What a control's height must be: 44 px on a phone and in Sparse, shorter in Compact from 768 px when the page is a list page. */
function expectTargetHeight(height: number, vp: Viewport, density: string, dense: boolean, what: string): void {
  if (vp.name === 'phone' || density === 'sparse' || !dense) {
    expect(height, `${what} at ${vp.name}, ${density}`).toBeGreaterThanOrEqual(MIN_HIT - SNAP);
  } else {
    expect(height, `${what} at ${vp.name}, ${density}`).toBeLessThan(MIN_HIT - 8);
    expect(height, `${what} at ${vp.name}, ${density}`).toBeGreaterThanOrEqual(24);
  }
}

for (const vp of BL_VIEWPORTS) {
  test.describe(`Backlog states at ${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size, hasTouch: vp.touch });

    for (const density of ['compact', 'sparse'] as const) {
      for (const state of BACKLOG_STATES) {
        test(`${density}: ${state.name}, its controls follow the density`, async ({ page, playwright, baseURL }) => {
          const seed = await seedOnce(playwright, baseURL);
          await setDensity(page, density);
          const control = await state.open(page, seed);
          await expect(page.locator('html')).toHaveAttribute('data-density', density);
          await expect(control).toBeVisible();
          expectTargetHeight(await height(control), vp, density, state.dense, state.name);
        });
      }
    }
  });
}

type SortedTable = { name: string; url: (seed: BlSeed) => string; row: (seed: BlSeed) => string };
const SORTED: SortedTable[] = [
  { name: 'Tasks', url: () => `/#/tasks?initiative=${SLUG}`, row: (seed) => `[data-testid=task-row][data-ref=${seed.refs[0]}]` },
  { name: 'Initiatives', url: () => '/#/initiatives', row: () => `[data-testid=initiative-row][data-slug=${SLUG}]` },
  { name: 'initiative page', url: () => `/#/i/${SLUG}`, row: (seed) => `[data-testid=task-row][data-ref=${seed.refs[0]}]` },
  { name: 'Archive', url: () => '/#/archive?window=7', row: (seed) => `[data-testid=archive-row][data-ref="${seed.closed}"]` },
  { name: 'Actors', url: () => '/#/actors', row: () => `[data-testid=actor-row][data-handle="${ACTOR}"]` },
];

for (const vp of BL_VIEWPORTS.filter((v) => !v.touch)) {
  test.describe(`sorted tables at ${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size });

    for (const table of SORTED) {
      test(`${table.name}: a row is shorter in Compact than in Sparse and the headers are buttons`, async ({ page, playwright, baseURL }) => {
        const seed = await seedOnce(playwright, baseURL);
        await page.goto(table.url(seed));
        const row = page.locator(table.row(seed)).first();
        await expect(page.locator('table th button').first()).toBeVisible();
        await expect(page.getByTestId('sort-select')).toBeHidden();
        const { compact, sparse } = await compactThenSparse(page, row);
        expect(compact, `compact ${compact}px, sparse ${sparse}px`).toBeLessThan(sparse);
      });
    }
  });
}

test.describe('phone 390x844, the new controls', () => {
  test.use({ viewport: PHONE, hasTouch: true });

  const hit = async (locator: Locator, what: string) => {
    await expect(locator, what).toBeVisible();
    const box = (await locator.boundingBox())!;
    return { what, width: box.width, height: box.height };
  };
  const small = (found: { what: string; width: number; height: number }[]) =>
    found.filter((m) => m.width < MIN_HIT - SNAP || m.height < MIN_HIT - SNAP).map((m) => `${m.what} ${m.width}x${m.height}`);

  for (const density of ['compact', 'sparse'] as const) {
    test(`${density}: the Backlog's controls and a 16 px quick-add input measure 44 px`, async ({ page, playwright, baseURL }) => {
      const seed = await seedOnce(playwright, baseURL);
      await setDensity(page, density);
      await openBacklog(page, seed);
      const middle = tile(page, seed.refs[1]!);
      const found = [
        await hit(page.getByTestId('backlog-notready'), 'Show not ready toggle'),
        await hit(page.getByTestId('backlog-watch'), 'Show watch toggle'),
        await hit(middle.getByTestId('backlog-tile-title'), 'Backlog tile title'),
        await hit(page.getByTestId('backlog-quickadd-initiative'), 'quick-add initiative picker'),
        await hit(page.getByTestId('backlog-quickadd-add'), 'quick-add Add'),
        await hit(middle.getByTestId('backlog-tile-copy'), 'Copy vh start'),
        await hit(middle.getByTestId('backlog-move-top'), 'To top'),
        await hit(middle.getByTestId('backlog-move-bottom'), 'To bottom'),
        await hit(middle.getByTestId('backlog-move-up'), 'Move up'),
        await hit(middle.getByTestId('backlog-move-down'), 'Move down'),
        await hit(middle.getByTestId('backlog-tile-handle'), 'drag handle'),
      ];
      expect(small(found), 'controls under 44x44').toEqual([]);
      const input = page.getByTestId('backlog-quickadd-title');
      await expect(input).toBeVisible();
      expect(await input.evaluate((el) => parseFloat(getComputedStyle(el).fontSize)), 'quick-add input font size').toBeGreaterThanOrEqual(MIN_FONT);
      expect((await input.boundingBox())!.height, 'quick-add input height').toBeGreaterThanOrEqual(MIN_HIT - SNAP);
    });

    test(`${density}: the task dialog's tag removal, conflict Reload, Apply, Save and close, Cancel, Keep editing and Discard measure 44 px`, async ({ page, playwright, baseURL }) => {
      const seed = await seedOnce(playwright, baseURL);
      const ref = seed.refs[2]!;
      await setDensity(page, density);
      const dialog = await openTaskDialog(page, seed, ref);
      const form = dialog.getByTestId('edit-task-form');
      await form.getByLabel('Description').fill(`Typed in ${density}`);
      // The task changes behind the dirty form: the conflict banner and its Reload.
      const api = await actorApi(playwright, baseURL, ACTOR);
      expect((await api.patch(`/api/v1/tasks/${ref}`, { data: { description: `Changed behind ${density}` } })).status()).toBe(200);
      await api.dispose();
      await expect(form.getByTestId('edit-conflict')).toBeVisible(FIVE_SECONDS);
      const found = [
        await hit(form.getByTestId('edit-tag-remove').first(), 'tag removal'),
        await hit(form.getByTestId('edit-reload'), 'conflict Reload'),
        await hit(form.getByTestId('edit-apply'), 'Apply'),
        await hit(form.getByTestId('edit-save-close'), 'Save and close'),
        await hit(form.getByTestId('edit-cancel'), 'Cancel'),
      ];
      await form.getByTestId('edit-cancel').click();
      await expect(form.getByTestId('discard-confirm')).toBeVisible();
      found.push(await hit(form.getByTestId('keep-editing'), 'Keep editing'), await hit(form.getByTestId('discard'), 'Discard'));
      expect(small(found), 'controls under 44x44').toEqual([]);
    });
  }

  for (const table of SORTED) {
    test(`${table.name}: no header row and a Sort select 44 px high with 16 px text`, async ({ page, playwright, baseURL }) => {
      const seed = await seedOnce(playwright, baseURL);
      await page.goto(table.url(seed));
      await expect(page.locator(table.row(seed)).first()).toBeVisible();
      await expect(page.locator('table th:visible')).toHaveCount(0);
      const select = page.getByTestId('sort-select');
      await expect(select).toBeVisible();
      expect((await select.boundingBox())!.height, 'Sort select height').toBeGreaterThanOrEqual(MIN_HIT - SNAP);
      expect(await select.evaluate((el) => parseFloat(getComputedStyle(el).fontSize)), 'Sort select font size').toBeGreaterThanOrEqual(MIN_FONT);
    });
  }
});

test.describe('landscape phone 844x390 with touch', () => {
  test.use({ viewport: LANDSCAPE, hasTouch: true });

  for (const density of ['compact', 'sparse'] as const) {
    test(`${density}: Tasks shows its header row and a SortHeader button is 44 px high`, async ({ page, playwright, baseURL }) => {
      const seed = await seedOnce(playwright, baseURL);
      await setDensity(page, density);
      await page.goto(`/#/tasks?initiative=${SLUG}`);
      await expect(page.locator(`[data-testid=task-row][data-ref=${seed.refs[0]}]`)).toBeVisible();
      const header = page.locator('table th[scope=col]:visible').first();
      await expect(header).toBeVisible();
      const button = page.locator('table th button[data-testid^=sort-]:visible').first();
      await expect(button).toBeVisible();
      expect(await height(button), 'a SortHeader button on a touch layout').toBeGreaterThanOrEqual(MIN_HIT - SNAP);
    });
  }
});

test.describe('desktop 1440x900 without touch', () => {
  test.use({ viewport: DESKTOP });

  test('a SortHeader button keeps its height: 28 px in Compact, 32 px in Sparse', async ({ page, playwright, baseURL }) => {
    const seed = await seedOnce(playwright, baseURL);
    await page.goto(`/#/tasks?initiative=${SLUG}`);
    await expect(page.locator(`[data-testid=task-row][data-ref=${seed.refs[0]}]`)).toBeVisible();
    const button = page.locator('table th button[data-testid^=sort-]').first();
    const { compact, sparse } = await compactThenSparse(page, button);
    expect(compact).toBeCloseTo(28, 0);
    expect(sparse).toBeCloseTo(32, 0);
  });
});
