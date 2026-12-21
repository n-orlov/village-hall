import { expect, type APIRequestContext, type Page, type PlaywrightTestArgs } from '@playwright/test';
import { test } from './fixtures';
import { actorApi, band, created, showAllBands } from './now';
import { layoutViewports } from './viewports';

// Closing the tasks of Now's Done, not closed band in bulk (PRD R4, R5, SPEC 11): a checkbox on every row, the select-all
// checkbox in the band header, the bulk bar's Close selected (N) and the header's Close all (N), both through one confirm,
// and one summary toast. Three done tasks on two initiatives (two on the first, one on the second) per test, each test its own
// pair of initiatives; the initiative filter scopes what the band shows, so the board the other specs share is left alone.
const FIVE_SECONDS = { timeout: 5000 };

interface Seed {
  first: string;
  second: string;
  /** The two done tasks of the first initiative and the one of the second, as `{ ref, title }`. */
  tasks: { ref: string; title: string }[];
  other: { ref: string; title: string };
  api: APIRequestContext;
}

async function seed(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, name: string): Promise<Seed> {
  const api = await actorApi(playwright, baseURL, `bulk-${name}`);
  const first = `e2e-bc-${name}-a`;
  const second = `e2e-bc-${name}-b`;
  const done = async (slug: string, title: string) => {
    const ref = (await created(api, '/api/v1/tasks', { initiative: slug, title })).ref;
    expect((await api.post(`/api/v1/tasks/${ref}/done`, { data: {} })).status()).toBe(200);
    return { ref, title };
  };
  await created(api, '/api/v1/initiatives', { slug: first, title: `Bulk close ${first}` });
  await created(api, '/api/v1/initiatives', { slug: second, title: `Bulk close ${second}` });
  const tasks = [await done(first, 'Finished one'), await done(first, 'Finished two')];
  const other = await done(second, 'Finished elsewhere');
  return { first, second, tasks, other, api };
}

const rowBox = (page: Page, task: { ref: string; title: string }) => band(page, 'done').getByRole('checkbox', { name: `Select ${task.ref} ${task.title}`, exact: true });
const selectAll = (page: Page) => band(page, 'done').getByRole('checkbox', { name: 'Select all Done, not closed', exact: true });
const closeAll = (page: Page) => band(page, 'done').getByRole('button', { name: /^Close all \(\d+\)$/ });
const rows = (page: Page) => band(page, 'done').getByTestId('attention-item');
const count = (page: Page) => page.getByTestId('bulk-count');

async function openDone(page: Page, ...slugs: string[]) {
  await showAllBands(page);
  await page.goto(`/#/now?${slugs.map((s) => `initiative=${s}`).join('&')}`);
  await expect(rows(page)).toHaveCount(slugs.length === 1 ? (slugs[0].endsWith('-a') ? 2 : 1) : 3, FIVE_SECONDS);
}

async function taskOf(api: APIRequestContext, ref: string) {
  return (await (await api.get(`/api/v1/tasks/${ref}`)).json()) as { status: string; resolution?: string };
}

for (const vp of layoutViewports) {
  test.describe(`${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size, hasTouch: vp.name === 'phone' });

    test('ticking two rows and confirming closes both as completed', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-two`);
      await openDone(page, s.first);
      await expect(page.getByTestId('bulk-bar')).toBeHidden();
      for (const task of s.tasks) await rowBox(page, task).check();
      await expect(count(page)).toHaveText('2 selected');
      await expect(selectAll(page)).toBeChecked();
      await page.getByRole('button', { name: 'Close selected (2)' }).click();
      const dialog = page.getByRole('dialog', { name: 'Close tasks' });
      await expect(dialog.getByTestId('bulk-close-row')).toHaveCount(2);
      await expect(dialog.getByRole('combobox', { name: 'Resolution' })).toHaveValue('completed');
      await dialog.getByRole('button', { name: 'Close 2', exact: true }).click();
      await expect(page.getByTestId('toast')).toHaveText('Closed 2', FIVE_SECONDS);
      await expect(rows(page)).toHaveCount(0, FIVE_SECONDS);
      await expect(page.getByTestId('bulk-bar')).toBeHidden();
      for (const task of s.tasks) expect(await taskOf(s.api, task.ref)).toMatchObject({ status: 'closed', resolution: 'completed' });
      expect(await taskOf(s.api, s.other.ref)).toMatchObject({ status: 'done' });
      await s.api.dispose();
    });

    test('Close all (N) under an initiative filter closes only the rows shown and leaves the other initiative', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-all`);
      await openDone(page, s.first, s.second);
      await page.goto(`/#/now?initiative=${s.first}`);
      await expect(rows(page)).toHaveCount(2, FIVE_SECONDS);
      const closeAll = page.getByRole('button', { name: 'Close all (2)', exact: true });
      await expect(closeAll).toBeEnabled();
      await closeAll.click();
      const dialog = page.getByRole('dialog', { name: 'Close tasks' });
      await dialog.getByRole('combobox', { name: 'Resolution' }).selectOption('dropped');
      await expect(dialog.getByTestId('bulk-close-row')).toHaveCount(2);
      await dialog.getByRole('button', { name: 'Close 2', exact: true }).click();
      await expect(page.getByTestId('toast')).toHaveText('Closed 2', FIVE_SECONDS);
      await expect(rows(page)).toHaveCount(0, FIVE_SECONDS);
      for (const task of s.tasks) expect(await taskOf(s.api, task.ref)).toMatchObject({ status: 'closed', resolution: 'dropped' });
      expect(await taskOf(s.api, s.other.ref)).toMatchObject({ status: 'done' });
      // The other initiative's task is still waiting under its own filter.
      await page.goto(`/#/now?initiative=${s.second}`);
      await expect(rowBox(page, s.other)).toBeVisible(FIVE_SECONDS);
      await s.api.dispose();
    });

    test('Cancel closes the confirm and leaves the selection and the tasks as they were', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-cancel`);
      await openDone(page, s.first);
      await rowBox(page, s.tasks[0]).check();
      await page.getByRole('button', { name: 'Close selected (1)' }).click();
      await page.getByRole('dialog', { name: 'Close tasks' }).getByRole('button', { name: 'Cancel' }).click();
      await expect(page.getByRole('dialog')).toBeHidden();
      await expect(count(page)).toHaveText('1 selected');
      await expect(rowBox(page, s.tasks[0])).toBeChecked();
      await expect(rowBox(page, s.tasks[1])).not.toBeChecked();
      await expect(page.getByRole('button', { name: 'Close selected (1)' })).toBeFocused();
      expect(await taskOf(s.api, s.tasks[0].ref)).toMatchObject({ status: 'done' });
      await s.api.dispose();
    });

    test('a refused close leaves its row ticked with the error under it, and the summary counts it', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-fail`);
      const refused = s.tasks[1];
      await page.route(`**/api/v1/tasks/${refused.ref}/close`, (route) =>
        route.fulfill({
          status: 409,
          contentType: 'application/problem+json',
          body: JSON.stringify({ type: 'about:blank', title: 'Conflict', status: 409, detail: 'already closed elsewhere', next: 'Read what exists, or choose another name.' }),
        }),
      );
      await openDone(page, s.first);
      await page.getByRole('button', { name: 'Close all (2)', exact: true }).click();
      await page.getByRole('dialog', { name: 'Close tasks' }).getByRole('button', { name: 'Close 2', exact: true }).click();
      await expect(page.getByTestId('toast')).toHaveText(`Closed 1, 1 failed: ${refused.ref} already closed elsewhere`, FIVE_SECONDS);
      await expect(rows(page)).toHaveCount(1, FIVE_SECONDS);
      await expect(rowBox(page, refused)).toBeChecked();
      await expect(count(page)).toHaveText('1 selected');
      await expect(band(page, 'done').getByTestId('bulk-row-error')).toHaveText('already closed elsewhere');
      // The batch disabled Close all while it ran; focus comes back to it once the batch ends (SPEC 11, the dialog's opener).
      await expect(page.getByRole('button', { name: 'Close all (1)', exact: true })).toBeFocused();
      expect(await taskOf(s.api, s.tasks[0].ref)).toMatchObject({ status: 'closed' });
      expect(await taskOf(s.api, refused.ref)).toMatchObject({ status: 'done' });
      await s.api.dispose();
    });

    test('the confirm keeps its list when a listed task closes elsewhere, and focus returns to Close selected', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-frozen`);
      await openDone(page, s.first, s.second);
      for (const task of s.tasks) await rowBox(page, task).check();
      await page.getByRole('button', { name: 'Close selected (2)' }).click();
      const dialog = page.getByRole('dialog', { name: 'Close tasks' });
      await expect(dialog.getByTestId('bulk-close-row')).toHaveCount(2);
      expect((await s.api.post(`/api/v1/tasks/${s.tasks[0].ref}/close`, { data: { resolution: 'completed' } })).status()).toBe(200);
      await expect(rows(page)).toHaveCount(2, FIVE_SECONDS);
      await expect(dialog.getByTestId('bulk-close-row')).toHaveCount(2);
      await dialog.getByRole('button', { name: 'Close 2', exact: true }).click();
      await expect(page.getByTestId('toast')).toHaveText(new RegExp(`^Closed 1, 1 failed: ${s.tasks[0].ref} `), FIVE_SECONDS);
      await expect(rows(page)).toHaveCount(1, FIVE_SECONDS);
      // Nothing failed is still shown, so nothing is ticked and the bar has gone: focus has nowhere to come back to.
      await expect(page.getByTestId('bulk-bar')).toBeHidden();
      await rowBox(page, s.other).check();
      await page.getByRole('button', { name: 'Close selected (1)' }).click();
      await page.route(`**/api/v1/tasks/${s.other.ref}/close`, (route) =>
        route.fulfill({
          status: 409,
          contentType: 'application/problem+json',
          body: JSON.stringify({ type: 'about:blank', title: 'Conflict', status: 409, detail: 'refused here', next: 'Read what exists, or choose another name.' }),
        }),
      );
      await dialog.getByRole('button', { name: 'Close 1', exact: true }).click();
      await expect(page.getByTestId('toast')).toHaveText(`Closed 0, 1 failed: ${s.other.ref} refused here`, FIVE_SECONDS);
      await expect(rowBox(page, s.other)).toBeChecked();
      await expect(page.getByRole('button', { name: 'Close selected (1)' })).toBeFocused();
      await s.api.dispose();
    });

    test('a ticked task closed through the API leaves the band and the selection', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-gone`);
      await openDone(page, s.first);
      for (const task of s.tasks) await rowBox(page, task).check();
      await expect(count(page)).toHaveText('2 selected');
      expect((await s.api.post(`/api/v1/tasks/${s.tasks[0].ref}/close`, { data: { resolution: 'completed' } })).status()).toBe(200);
      await expect(rows(page)).toHaveCount(1, FIVE_SECONDS);
      await expect(count(page)).toHaveText('1 selected', FIVE_SECONDS);
      await expect(rowBox(page, s.tasks[1])).toBeChecked();
      await expect(selectAll(page)).toBeChecked();
      await s.api.dispose();
    });

    test('a ticked task closed through the API while its close is held leaves the band, counts as failed and is not ticked again', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-held`);
      const held = s.tasks[0];
      let release: () => void = () => undefined;
      const gate = new Promise<void>((resolve) => (release = resolve));
      let reached: () => void = () => undefined;
      const arrived = new Promise<void>((resolve) => (reached = resolve));
      await page.route(`**/api/v1/tasks/${held.ref}/close`, async (route) => {
        reached();
        await gate;
        await route.continue();
      });
      // Three rows shown: the held task and its neighbour ticked, the other initiative's task left unticked, so a row stays
      // drawn after the batch and the bar (drawn only while something is ticked) can show whether the held task came back.
      await openDone(page, s.first, s.second);
      await rowBox(page, held).check();
      await rowBox(page, s.tasks[1]).check();
      await expect(count(page)).toHaveText('2 selected');
      await page.getByRole('button', { name: 'Close selected (2)' }).click();
      await page.getByRole('dialog', { name: 'Close tasks' }).getByRole('button', { name: 'Close 2', exact: true }).click();
      await arrived;
      expect((await s.api.post(`/api/v1/tasks/${held.ref}/close`, { data: { resolution: 'completed' } })).status()).toBe(200);
      await expect(rowBox(page, held)).toHaveCount(0, FIVE_SECONDS);
      release();
      await expect(page.getByTestId('toast')).toHaveText(new RegExp(`^Closed 1, 1 failed: ${held.ref} `), FIVE_SECONDS);
      await expect(rows(page)).toHaveCount(1, FIVE_SECONDS);
      await expect(rowBox(page, held)).toHaveCount(0);
      await expect(rowBox(page, s.other)).not.toBeChecked();
      // Nothing is ticked: not the closed neighbour, and not the failed held task either, shown or not.
      await expect(page.getByTestId('bulk-bar')).toBeHidden();
      await expect(selectAll(page)).not.toBeChecked();
      // Ticking the one row left counts one, and the confirm lists that row alone.
      await rowBox(page, s.other).check();
      await expect(count(page)).toHaveText('1 selected');
      await expect(selectAll(page)).toBeChecked();
      await page.getByRole('button', { name: 'Close selected (1)' }).click();
      const dialog = page.getByRole('dialog', { name: 'Close tasks' });
      await expect(dialog.getByTestId('bulk-close-row')).toHaveCount(1);
      await expect(dialog.getByTestId('bulk-close-row')).toContainText(s.other.ref);
      await dialog.getByRole('button', { name: 'Cancel' }).click();
      await expect(count(page)).toHaveText('1 selected');
      expect(await taskOf(s.api, s.tasks[1].ref)).toMatchObject({ status: 'closed' });
      await s.api.dispose();
    });

    // The filter changes to the first initiative alone while its read is held or refused: the rows drawn are still the ones the
    // previous filter read, so the three controls are off and the ticks stay as they are until a read lands (SPEC 11).
    const controls = (page: Page) => [
      page.getByRole('button', { name: /^Close all \(\d+\)$/ }),
      page.getByRole('button', { name: /^Close selected \(\d+\)$/ }),
      selectAll(page),
    ];
    const firstOnly = (s: Seed) => (url: URL) => url.pathname === '/api/v1/attention/now' && url.searchParams.getAll('initiative').join(',') === s.first;

    test('a filter change whose read is held turns Close all, Close selected and the header checkbox off, keeps the ticks, and turns them on when the read lands', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-held-read`);
      await openDone(page, s.first, s.second);
      for (const task of s.tasks) await rowBox(page, task).check();
      await expect(count(page)).toHaveText('2 selected');
      let release: () => void = () => undefined;
      const gate = new Promise<void>((resolve) => (release = resolve));
      let reached: () => void = () => undefined;
      const arrived = new Promise<void>((resolve) => (reached = resolve));
      await page.route('**/api/v1/attention/now?**', async (route) => {
        if (!firstOnly(s)(new URL(route.request().url()))) return route.continue();
        reached();
        await gate;
        await route.continue();
      });
      await page.goto(`/#/now?initiative=${s.first}`);
      await arrived;
      for (const control of controls(page)) await expect(control).toBeDisabled(FIVE_SECONDS);
      await expect(rows(page)).toHaveCount(3);
      for (const task of s.tasks) await expect(rowBox(page, task)).toBeChecked();
      await expect(count(page)).toHaveText('2 selected');
      release();
      await expect(rows(page)).toHaveCount(2, FIVE_SECONDS);
      for (const control of controls(page)) await expect(control).toBeEnabled(FIVE_SECONDS);
      for (const task of s.tasks) await expect(rowBox(page, task)).toBeChecked();
      await expect(count(page)).toHaveText('2 selected');
      await s.api.dispose();
    });

    test('a filter change whose read is refused with a 500 keeps the previous rows, the three controls off and the ticks', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-failed-read`);
      await openDone(page, s.first, s.second);
      for (const task of s.tasks) await rowBox(page, task).check();
      await expect(count(page)).toHaveText('2 selected');
      await page.route('**/api/v1/attention/now?**', (route) =>
        firstOnly(s)(new URL(route.request().url()))
          ? route.fulfill({
              status: 500,
              contentType: 'application/problem+json',
              body: JSON.stringify({ type: 'about:blank', title: 'Internal Server Error', status: 500, detail: 'read refused', next: 'Try again.' }),
            })
          : route.continue(),
      );
      await page.goto(`/#/now?initiative=${s.first}`);
      // The read has ended: the error is shown, and the rows are the previous filter's (the other initiative's still drawn).
      await expect(page.getByRole('alert').filter({ hasText: /\S/ }).first()).toBeVisible(FIVE_SECONDS);
      await expect(rows(page)).toHaveCount(3);
      for (const control of controls(page)) await expect(control).toBeDisabled();
      for (const task of s.tasks) await expect(rowBox(page, task)).toBeChecked();
      await expect(count(page)).toHaveText('2 selected');
      await s.api.dispose();
    });

    test('collapsing the band hides the bulk bar, and opening it again shows the bar and the same ticked rows', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-collapse`);
      await openDone(page, s.first);
      for (const task of s.tasks) await rowBox(page, task).check();
      await expect(count(page)).toHaveText('2 selected');
      const toggle = band(page, 'done').getByTestId('band-toggle');
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-expanded', 'false');
      await expect(page.getByTestId('bulk-bar')).toBeHidden();
      // Collapsed, the band draws no row, so its header offers no "all": no select-all and no Close all.
      await expect(selectAll(page)).toBeHidden();
      await expect(closeAll(page)).toBeHidden();
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-expanded', 'true');
      await expect(page.getByTestId('bulk-bar')).toBeVisible();
      await expect(count(page)).toHaveText('2 selected');
      for (const task of s.tasks) await expect(rowBox(page, task)).toBeChecked();
      await expect(selectAll(page)).toBeEnabled();
      await expect(closeAll(page)).toBeEnabled();
      await s.api.dispose();
    });

    test('a collapsed band cannot be ticked or closed through its header, and opening it makes Close all act on exactly the rows shown', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-hidden`);
      await openDone(page, s.first);
      const toggle = band(page, 'done').getByTestId('band-toggle');
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-expanded', 'false');
      await expect(rows(page).first()).toBeHidden();
      await expect(selectAll(page)).toBeHidden();
      await expect(closeAll(page)).toBeHidden();
      await expect(page.getByTestId('bulk-bar')).toBeHidden();
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-expanded', 'true');
      await expect(rows(page)).toHaveCount(2);
      await expect(closeAll(page)).toHaveText('Close all (2)');
      await closeAll(page).click();
      const dialog = page.getByRole('dialog', { name: 'Close tasks' });
      for (const task of s.tasks) await expect(dialog.getByText(task.ref)).toBeVisible();
      await expect(dialog.getByRole('button', { name: 'Close 2', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Cancel' }).click();
      for (const task of s.tasks) expect(await taskOf(s.api, task.ref)).toMatchObject({ status: 'done' });
      await s.api.dispose();
    });

    test('two batches in a row with the same summary each show a fresh toast', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-again`);
      await openDone(page, s.first, s.second);
      await rowBox(page, s.tasks[0]).check();
      await page.getByRole('button', { name: 'Close selected (1)' }).click();
      const dialog = page.getByRole('dialog', { name: 'Close tasks' });
      await dialog.getByRole('button', { name: 'Close 1', exact: true }).click();
      await expect(page.getByTestId('toast')).toHaveText('Closed 1', FIVE_SECONDS);
      await page.getByTestId('toast').evaluate((el) => el.setAttribute('data-first', 'yes'));
      await rowBox(page, s.tasks[1]).check();
      await page.getByRole('button', { name: 'Close selected (1)' }).click();
      // The first summary is still on screen when the second batch ends with the very same words.
      await expect(page.getByTestId('toast')).toHaveAttribute('data-first', 'yes');
      await dialog.getByRole('button', { name: 'Close 1', exact: true }).click();
      await expect(page.getByTestId('toast')).not.toHaveAttribute('data-first', 'yes', FIVE_SECONDS);
      await expect(page.getByTestId('toast')).toHaveText('Closed 1');
      await expect(page.getByTestId('toast')).toHaveCount(1);
      expect(await taskOf(s.api, s.tasks[1].ref)).toMatchObject({ status: 'closed' });
      await s.api.dispose();
    });

    test('shift-click ticks a range and the select-all checkbox goes mixed, then all', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-range`);
      await openDone(page, s.first, s.second);
      const boxes = band(page, 'done').getByTestId('select-row');
      await expect(selectAll(page)).not.toBeChecked();
      await boxes.nth(0).check();
      await expect(selectAll(page)).toHaveAttribute('aria-checked', 'mixed');
      expect(await selectAll(page).evaluate((el: HTMLInputElement) => el.indeterminate)).toBe(true);
      await boxes.nth(2).click({ modifiers: ["Shift"] });
      await expect(count(page)).toHaveText('3 selected');
      for (let n = 0; n < 3; n++) await expect(boxes.nth(n)).toBeChecked();
      await expect(selectAll(page)).toHaveAttribute('aria-checked', 'true');
      await selectAll(page).click();
      await expect(page.getByTestId('bulk-bar')).toBeHidden();
      await selectAll(page).click();
      await expect(count(page)).toHaveText('3 selected');
      await s.api.dispose();
    });
  });
}

test.describe('phone 390x844: the checkbox and the title link', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

  test('tapping the checkbox ticks without opening the task; tapping the title link opens it', async ({ page, playwright, baseURL }) => {
    const s = await seed(playwright, baseURL, 'phone-tap');
    await openDone(page, s.first);
    const task = s.tasks[0];
    const box = rowBox(page, task);
    const size = (await box.boundingBox())!;
    expect(size.width).toBeGreaterThanOrEqual(44);
    expect(size.height).toBeGreaterThanOrEqual(44);
    await box.tap();
    await expect(box).toBeChecked();
    await expect(count(page)).toHaveText('1 selected');
    expect(new URL(page.url()).hash).toBe(`#/now?initiative=${s.first}`);
    await band(page, 'done').getByRole('link', { name: `${task.ref} ${task.title}`, exact: true }).tap();
    await expect(page).toHaveURL(new RegExp(`#/t/${task.ref}$`));
    await s.api.dispose();
  });

  test('the bulk bar sits at the bottom above the tab bar and the last row stays tappable', async ({ page, playwright, baseURL }) => {
    const s = await seed(playwright, baseURL, 'phone-bar');
    await openDone(page, s.first);
    await rowBox(page, s.tasks[0]).tap();
    const bar = page.getByTestId('bulk-bar');
    await expect(bar).toBeVisible();
    const panel = band(page, 'done').getByTestId('band-rows');
    const padding = await panel.evaluate((el) => parseFloat(getComputedStyle(el).paddingBottom));
    const height = (await bar.boundingBox())!.height;
    expect(Math.abs(padding - height)).toBeLessThanOrEqual(1);
    const tabs = (await page.getByRole('navigation').last().boundingBox())!;
    const at = (await bar.boundingBox())!;
    expect(at.y + at.height).toBeLessThanOrEqual(tabs.y + 1);
    // The last row's own controls are not under the bar: the element at the point of its Close button is the button.
    const last = rows(page).last().getByRole('button', { name: /^Close / });
    await last.scrollIntoViewIfNeeded();
    const point = (await last.boundingBox())!;
    const hit = await page.evaluate(([x, y]) => document.elementFromPoint(x, y)?.getAttribute('data-testid') ?? '', [point.x + point.width / 2, point.y + point.height / 2]);
    expect(hit).toBe('action-close');
    await s.api.dispose();
  });

  test("with the bar up, the last row's checkbox and title link are the elements at their points", async ({ page, playwright, baseURL }) => {
    const s = await seed(playwright, baseURL, 'phone-last');
    await openDone(page, s.first);
    await rowBox(page, s.tasks[0]).tap();
    await expect(page.getByTestId('bulk-bar')).toBeVisible();
    const lastRow = rows(page).last();
    const box = lastRow.getByTestId('select-row');
    const link = lastRow.getByTestId('item-link');
    await box.scrollIntoViewIfNeeded();
    const bar = (await page.getByTestId('bulk-bar').boundingBox())!;
    for (const target of [box, link]) {
      const at = (await target.boundingBox())!;
      // The control is above the bar, and the element at its centre is the control itself (or inside it).
      expect(at.y + at.height).toBeLessThanOrEqual(bar.y + 1);
      const own = await target.evaluate((el) => {
        const r = el.getBoundingClientRect();
        const hit = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
        return hit !== null && el.contains(hit);
      });
      expect(own).toBe(true);
    }
    await s.api.dispose();
  });
});
