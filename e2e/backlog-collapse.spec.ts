import { expect, type APIRequestContext, type Locator, type Page, type PlaywrightTestArgs } from '@playwright/test';
import { test } from './fixtures';
import { layoutViewports } from './viewports';

// The collapsed groups of the Backlog (PRD R1, SPEC 11 Collapsed Backlog groups): a group's header starts with a toggle
// that hides its tiles and remembers that in this browser. The server is shared with every other spec, so each test
// reads only the groups of the initiatives it seeded.
const FIVE_SECONDS = { timeout: 5000 };
const KEY = 'vh.view.v1.backlog-collapsed';

async function post<T = Record<string, never>>(api: APIRequestContext, path: string, data: object): Promise<T> {
  const response = await api.post(path, { data });
  expect(response.status(), `${path} ${await response.text()}`).toBe(201);
  return (await response.json()) as T;
}

// Two initiatives, the first created first: the first with two ready tasks and a watch task, the second with one task.
async function seed(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, name: string) {
  const api = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': `blc-${name}` } });
  const first = `e2e-blc-${name}-a`;
  const second = `e2e-blc-${name}-b`;
  await post(api, '/api/v1/initiatives', { slug: first, title: `Collapse ${name} first` });
  await post(api, '/api/v1/initiatives', { slug: second, title: `Collapse ${name} second` });
  const task = async (initiative: string, title: string, extra: object = {}) =>
    (await post<{ ref: string }>(api, '/api/v1/tasks', { initiative, title, ...extra })).ref;
  await task(first, 'Collapse one');
  await task(first, 'Collapse two');
  await task(first, 'Collapse watch', { kind: 'watch', cadence_seconds: 900 });
  await task(second, 'Collapse other');
  return { api, first, second, task };
}

const groupOf = (page: Page, slug: string) => page.locator(`[data-testid=backlog-group][data-initiative="${slug}"]`);
const toggleOf = (page: Page, slug: string) => groupOf(page, slug).getByRole('button', { name: `Tasks in ${slug}`, exact: true });
// Read once, with no retry: a change is saved as it is made.
const saved = (page: Page) => page.evaluate((key) => localStorage.getItem(key), KEY);
const value = (...collapsed: string[]) => JSON.stringify({ v: 1, collapsed });

/** The group shows its header and nothing else: the toggle, the checkbox, the link and the count. */
async function expectCollapsed(page: Page, slug: string, count: number) {
  const group = groupOf(page, slug);
  await expect(toggleOf(page, slug)).toHaveAttribute('aria-expanded', 'false');
  await expect(group.getByTestId('backlog-tile')).toHaveCount(0);
  await expect(group.getByTestId('backlog-tiles')).toHaveCount(0);
  await expect(group.getByTestId('select-group')).toBeVisible();
  await expect(group.getByTestId('backlog-group-link')).toBeVisible();
  await expect(group.getByTestId('backlog-group-count')).toHaveText(String(count));
  await expect(group.locator('a, button, input, [tabindex]')).toHaveCount(3);
}

async function expectExpanded(page: Page, slug: string, count: number) {
  await expect(toggleOf(page, slug)).toHaveAttribute('aria-expanded', 'true');
  await expect(groupOf(page, slug).getByTestId('backlog-tile')).toHaveCount(count);
  await expect(groupOf(page, slug).getByTestId('backlog-group-count')).toHaveText(String(count));
}

const WAYS: { name: string; use: (toggle: Locator) => Promise<void> }[] = [
  { name: 'click', use: (toggle) => toggle.click() },
  { name: 'Enter', use: (toggle) => toggle.press('Enter') },
  { name: 'Space', use: (toggle) => toggle.press(' ') },
];

for (const vp of layoutViewports) {
  test.describe(`Backlog collapse at ${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size });

    test('a click, Enter and Space collapse one group and expand it again, keep the focus and save at once', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-ways`);
      await page.goto('/#/backlog');
      await expect(groupOf(page, s.first)).toBeVisible(FIVE_SECONDS);
      await expectExpanded(page, s.first, 2);
      await expectExpanded(page, s.second, 1);
      const toggle = toggleOf(page, s.first);
      await expect(toggle).toHaveAttribute('data-testid', 'backlog-group-toggle');
      // It starts the header.
      expect(await toggle.evaluate((el) => el.parentElement?.firstElementChild === el)).toBe(true);
      for (const way of WAYS) {
        await test.step(way.name, async () => {
          await way.use(toggle);
          expect(await saved(page)).toBe(value(s.first));
          await expectCollapsed(page, s.first, 2);
          await expectExpanded(page, s.second, 1);
          await expect(toggle).toBeFocused();
          const box = (await toggle.boundingBox())!;
          expect(box.width).toBeGreaterThanOrEqual(44);
          expect(box.height).toBeGreaterThanOrEqual(44);
          await way.use(toggle);
          expect(await saved(page)).toBe(value());
          await expectExpanded(page, s.first, 2);
          await expect(toggle).toBeFocused();
        });
      }
      await s.api.dispose();
    });

    test('Clear filters and a task created elsewhere leave the group collapsed', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-stays`);
      await page.goto('/#/backlog?watch=1');
      await expect(groupOf(page, s.first)).toBeVisible(FIVE_SECONDS);
      await expectExpanded(page, s.first, 3);
      await toggleOf(page, s.first).click();
      await expectCollapsed(page, s.first, 3);
      await page.getByTestId('clear-filters').click();
      // The count drops by the watch task: what is checked next is the view as read without the filter.
      await expect(groupOf(page, s.first).getByTestId('backlog-group-count')).toHaveText('2', FIVE_SECONDS);
      expect(page.url()).toMatch(/#\/backlog$/);
      await expectCollapsed(page, s.first, 2);
      await expectExpanded(page, s.second, 1);
      const ref = await s.task(s.first, 'Collapse three');
      await expect(groupOf(page, s.first).getByTestId('backlog-group-count')).toHaveText('3', FIVE_SECONDS);
      await expectCollapsed(page, s.first, 3);
      await expect(page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`)).toHaveCount(0);
      expect(await saved(page)).toBe(value(s.first));
      await s.api.dispose();
    });
  });
}
