import { expect, type APIRequestContext, type Page, type PlaywrightTestArgs } from '@playwright/test';
import { test } from './fixtures';
import { desktop, phone } from './viewports';

// The Backlog's quick-add box (PRD R6, SPEC 11): a title and an open initiative (the inbox until another is chosen) file a work
// task on Enter or Add. The title clears, the initiative and the focus stay, and the new tile comes last in its group. An empty
// title files nothing and shows the field's error; a create the server refuses (the initiative was closed behind the page) shows
// its message and keeps the text. On the phone a tap files the task, with a 16 px input and a 44 px Add button.
const FIVE_SECONDS = { timeout: 5000 };

async function post<T = Record<string, never>>(api: APIRequestContext, path: string, data: object, status = 201): Promise<T> {
  const response = await api.post(path, { data });
  expect(response.status(), `${path} ${await response.text()}`).toBe(status);
  return (await response.json()) as T;
}

const apiAs = (playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, handle: string) =>
  playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': handle } });

const groupOf = (page: Page, slug: string) => page.locator(`[data-testid=backlog-group][data-initiative="${slug}"]`);
const titlesIn = (page: Page, slug: string) => groupOf(page, slug).getByTestId('backlog-tile-title').allInnerTexts();
const box = (page: Page) => page.getByTestId('backlog-quickadd-title');
const initiative = (page: Page) => page.getByTestId('backlog-quickadd-initiative');
const focusedTestId = (page: Page) => page.evaluate(() => document.activeElement?.getAttribute('data-testid'));
let unique = 0;
const nextTitle = (what: string) => `${what} ${Date.now().toString(36)}-${(unique += 1)}`;

test.describe(`Backlog quick-add at desktop ${desktop.size.width}x${desktop.size.height}`, () => {
  test.use({ viewport: desktop.size });

  test('Enter files the title in the inbox at the bottom of its group, clears the box and keeps the focus', async ({ page }) => {
    await page.goto('/#/backlog');
    await expect(initiative(page)).toHaveValue('inbox');
    const first = nextTitle('First quick');
    const second = nextTitle('Second quick');
    await box(page).fill(`  ${first}  `);
    await box(page).press('Enter');
    await expect(groupOf(page, 'inbox').getByTestId('backlog-tile-title').last()).toHaveText(first, FIVE_SECONDS);
    await expect(box(page)).toHaveValue('');
    expect(await focusedTestId(page)).toBe('backlog-quickadd-title');
    await box(page).type(second);
    await box(page).press('Enter');
    await expect(groupOf(page, 'inbox').getByTestId('backlog-tile-title').last()).toHaveText(second, FIVE_SECONDS);
    const titles = await titlesIn(page, 'inbox');
    expect(titles.indexOf(first)).toBeGreaterThanOrEqual(0);
    expect(titles.indexOf(first)).toBeLessThan(titles.indexOf(second));
    await expect(page.getByTestId('backlog-quickadd-error')).toHaveCount(0);
  });

  test('another initiative files there, and the Add button files too, keeping the initiative', async ({ page, playwright, baseURL }) => {
    const api = await apiAs(playwright, baseURL, 'quickadd-other');
    const slug = 'e2e-qa-other';
    await post(api, '/api/v1/initiatives', { slug, title: 'Quick-add other' });
    await post(api, '/api/v1/tasks', { initiative: slug, title: 'Already there' });
    await page.goto('/#/backlog');
    await initiative(page).selectOption(slug);
    const one = nextTitle('Other one');
    const two = nextTitle('Other two');
    await box(page).fill(one);
    await box(page).press('Enter');
    await expect(groupOf(page, slug).getByTestId('backlog-tile-title').last()).toHaveText(one, FIVE_SECONDS);
    await box(page).fill(two);
    await page.getByTestId('backlog-quickadd-add').click();
    await expect(groupOf(page, slug).getByTestId('backlog-tile-title').last()).toHaveText(two, FIVE_SECONDS);
    expect(await titlesIn(page, slug)).toEqual(['Already there', one, two]);
    await expect(initiative(page)).toHaveValue(slug);
    await expect(box(page)).toHaveValue('');
    expect(await focusedTestId(page)).toBe('backlog-quickadd-title');
    // The task went to the initiative that was chosen, as a work task.
    const created = await api.get(`/api/v1/tasks?initiative=${slug}&kind=work&limit=10`);
    expect(((await created.json()) as { items: { title: string }[] }).items.map((t) => t.title)).toEqual(['Already there', one, two]);
    // A reload goes back to the inbox: the choice is kept for the page visit only.
    await page.reload();
    await expect(initiative(page)).toHaveValue('inbox');
  });

  test('an empty or whitespace title files nothing and shows the field error, which goes when typing starts', async ({ page }) => {
    const requests: string[] = [];
    page.on('request', (r) => {
      if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/v1/tasks') requests.push(r.url());
    });
    await page.goto('/#/backlog');
    await expect(initiative(page)).toBeVisible(FIVE_SECONDS);
    // The box is drawn before the read lands: count the tiles only once the skeleton is gone.
    await expect(page.getByTestId('backlog-skeleton')).toHaveCount(0, FIVE_SECONDS);
    const before = await page.getByTestId('backlog-tile').count();
    await box(page).press('Enter');
    await expect(page.getByTestId('backlog-quickadd-title-error')).toBeVisible(FIVE_SECONDS);
    await expect(box(page)).toHaveAttribute('aria-invalid', 'true');
    await box(page).fill('    ');
    await box(page).press('Enter');
    await expect(page.getByTestId('backlog-quickadd-title-error')).toBeVisible();
    await page.getByTestId('backlog-quickadd-add').click();
    await expect(page.getByTestId('backlog-quickadd-title-error')).toBeVisible();
    expect(await focusedTestId(page)).toBe('backlog-quickadd-title');
    await box(page).type('x');
    await expect(page.getByTestId('backlog-quickadd-title-error')).toHaveCount(0);
    expect(requests).toEqual([]);
    expect(await page.getByTestId('backlog-tile').count()).toBe(before);
  });

  test('a create refused because the initiative was closed behind the page shows the message and keeps the text', async ({ page, playwright, baseURL }) => {
    const api = await apiAs(playwright, baseURL, 'quickadd-closed');
    const slug = 'e2e-qa-closed';
    await post(api, '/api/v1/initiatives', { slug, title: 'Quick-add closed' });
    await page.goto('/#/backlog');
    await initiative(page).selectOption(slug);
    await post(api, `/api/v1/initiatives/${slug}/close`, {}, 200);
    const title = nextTitle('Refused quick');
    await box(page).fill(title);
    await box(page).press('Enter');
    const error = page.getByTestId('backlog-quickadd-error');
    await expect(error).toBeVisible(FIVE_SECONDS);
    await expect(error).not.toHaveText('');
    expect(await error.evaluate((e) => e.closest('[role=alert]') !== null)).toBe(true);
    await expect(box(page)).toHaveValue(title);
    await expect(initiative(page)).toHaveValue(slug);
    await expect(page.locator('[data-testid=backlog-tile-title]', { hasText: title })).toHaveCount(0);
    // Choosing the inbox and trying again files the same text and clears the message.
    await initiative(page).selectOption('inbox');
    await box(page).press('Enter');
    await expect(groupOf(page, 'inbox').getByTestId('backlog-tile-title').last()).toHaveText(title, FIVE_SECONDS);
    await expect(error).toHaveCount(0);
  });

  test('a second Enter while the request is in flight files one task', async ({ page }) => {
    const posts: string[] = [];
    await page.route('**/api/v1/tasks', async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      posts.push(route.request().postData() ?? '');
      await new Promise((resolve) => setTimeout(resolve, 600));
      return route.continue();
    });
    await page.goto('/#/backlog');
    const title = nextTitle('Once only');
    await box(page).fill(title);
    await box(page).press('Enter');
    await box(page).press('Enter');
    await expect(groupOf(page, 'inbox').getByTestId('backlog-tile-title').last()).toHaveText(title, FIVE_SECONDS);
    expect(posts).toHaveLength(1);
  });
  test('with the stream live the tile comes from its refresh, not the create response', async ({ page }) => {
    await page.goto('/#/backlog');
    await expect(page.getByTestId('live-indicator').first()).toHaveAttribute('data-state', 'live', FIVE_SECONDS);
    await expect(page.getByTestId('backlog-skeleton')).toHaveCount(0, FIVE_SECONDS);
    // Hold every list read from here on, so the only way the tile can show before the release is the create response.
    let release: () => void = () => undefined;
    const held = new Promise<void>((resolve) => (release = resolve));
    await page.route(
      (url) => url.pathname === '/api/v1/tasks',
      async (route) => {
        if (route.request().method() === 'GET') await held;
        return route.continue();
      },
    );
    const title = nextTitle('Streamed quick');
    await box(page).fill(title);
    await box(page).press('Enter');
    // The box clears in the same update the create response would have drawn the tile in.
    await expect(box(page)).toHaveValue('', FIVE_SECONDS);
    await expect(page.locator('[data-testid=backlog-tile-title]', { hasText: title })).toHaveCount(0);
    release();
    await expect(groupOf(page, 'inbox').getByTestId('backlog-tile-title').last()).toHaveText(title, FIVE_SECONDS);
  });

  test('with the stream down a create filed while the first read is out shows once that older read lands', async ({ page }) => {
    await page.route('**/api/v1/stream', (route) => route.abort());
    // The first list read is answered by the server at once (before the create), and handed to the page only after the create.
    let release: () => void = () => undefined;
    const held = new Promise<void>((resolve) => (release = resolve));
    await page.route(
      (url) => url.pathname === '/api/v1/tasks',
      async (route) => {
        if (route.request().method() !== 'GET') return route.continue();
        const response = await route.fetch();
        await held;
        return route.fulfill({ response });
      },
    );
    await page.goto('/#/backlog');
    await expect(page.getByTestId('backlog-skeleton')).toBeVisible(FIVE_SECONDS);
    await expect(page.getByTestId('live-indicator').first()).not.toHaveAttribute('data-state', 'live');
    const title = nextTitle('Loading quick');
    await box(page).fill(title);
    await box(page).press('Enter');
    await expect(box(page)).toHaveValue('', FIVE_SECONDS);
    release();
    await expect(page.getByTestId('backlog-skeleton')).toHaveCount(0, FIVE_SECONDS);
    await expect(groupOf(page, 'inbox').getByTestId('backlog-tile-title').last()).toHaveText(title, FIVE_SECONDS);
    await expect(page.locator('[data-testid=backlog-tile-title]', { hasText: title })).toHaveCount(1);
  });
});

test.describe(`Backlog quick-add at phone ${phone.size.width}x${phone.size.height}`, () => {
  test.use({ viewport: phone.size, hasTouch: true });

  test('a tap on Add files the task, with a 16 px input and a 44 px Add button and no sideways scroll', async ({ page }) => {
    await page.goto('/#/backlog');
    await expect(box(page)).toBeVisible(FIVE_SECONDS);
    expect(await box(page).evaluate((e) => getComputedStyle(e).fontSize)).toBe('16px');
    expect(await initiative(page).evaluate((e) => getComputedStyle(e).fontSize)).toBe('16px');
    const add = page.getByTestId('backlog-quickadd-add');
    const size = (await add.boundingBox())!;
    expect(size.height).toBeGreaterThanOrEqual(44);
    expect(size.width).toBeGreaterThanOrEqual(44);
    expect((await initiative(page).boundingBox())!.height).toBeGreaterThanOrEqual(44);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    const title = nextTitle('Tapped quick');
    await box(page).fill(title);
    await add.tap();
    await expect(groupOf(page, 'inbox').getByTestId('backlog-tile-title').last()).toHaveText(title, FIVE_SECONDS);
    await expect(box(page)).toHaveValue('');
  });
});
