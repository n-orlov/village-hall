import { expect, type Page } from '@playwright/test';
import { test } from './fixtures';
import { desktop } from './viewports';

// A view whose code cannot be loaded says so (SPEC 11, R3). Timeline, Now, Backlog and Tasks are chunks of their own,
// loaded the first time they are shown; after a deploy the running page names files that are gone. The main area then
// shows an alert with Reload, which loads a new page at the same address. A test fails the view's script (its CSS and
// the chunks it shares are served as they are), and reads `window` to tell the old document from a new one.
const MESSAGE = 'This view could not be loaded. The app may have been updated. Reload the page to try again.';

const VIEWS = [
  { title: 'Timeline', hash: '#/timeline', script: /\/assets\/Timeline-[\w-]+\.js$/, view: 'timeline-view' },
  { title: 'Now', hash: '#/now', script: /\/assets\/Now-[\w-]+\.js$/, view: 'now-view' },
  { title: 'Backlog', hash: '#/backlog', script: /\/assets\/Backlog-[\w-]+\.js$/, view: 'backlog-view' },
  { title: 'Tasks', hash: '#/tasks', script: /\/assets\/Tasks-[\w-]+\.js$/, view: 'tasks-view' },
] as const;

type View = (typeof VIEWS)[number];
type Failure = 'abort' | 404;

// The login redirect drops the fragment, so the session is made first; the test then opens its address in a new document.
async function signIn(page: Page): Promise<void> {
  await page.goto('/');
  await expect(page.getByRole('heading', { level: 2, name: 'Now' })).toBeVisible();
  await page.goto('about:blank');
}

/**
 * Opens `address` with the view's script failing, sees the alert, lets the script through and presses Reload: a new
 * document at the same address, showing the view. Nothing but the button loads a new document.
 */
async function failThenReload(page: Page, view: View, address: string, failure: Failure): Promise<void> {
  await signIn(page);
  let failed = 0;
  await page.route(view.script, (route) => {
    failed += 1;
    return failure === 'abort' ? route.abort() : route.fulfill({ status: failure, contentType: 'text/plain', body: 'not found' });
  });
  let documents = 0;
  page.on('request', (request) => {
    if (request.isNavigationRequest()) documents += 1;
  });
  await page.goto(address);
  const url = page.url();
  expect(new URL(url).hash).toBe(address.slice(1));

  const alert = page.getByTestId('view-load-error');
  await expect(alert).toHaveText(MESSAGE);
  await expect(alert).toHaveRole('alert');
  const reload = page.getByTestId('view-reload');
  await expect(reload).toHaveRole('button');
  await expect(reload).toHaveAccessibleName('Reload');
  await expect(page.getByTestId(view.view)).toHaveCount(0);
  expect(failed).toBeGreaterThan(0);
  expect(page.url()).toBe(url);
  await page.evaluate(() => Object.assign(window, { oldDocument: true }));

  await page.unroute(view.script);
  expect(await page.evaluate(() => 'oldDocument' in window)).toBe(true);
  expect(documents).toBe(1);

  const loaded = page.waitForEvent('load');
  await reload.click();
  await loaded;
  await expect(page.getByTestId(view.view)).toBeVisible();
  expect(await page.evaluate(() => 'oldDocument' in window)).toBe(false);
  expect(documents).toBe(2);
  await expect(alert).toHaveCount(0);
  expect(page.url()).toBe(url);
}

test.describe(`a view that cannot be loaded at ${desktop.name} ${desktop.size.width}x${desktop.size.height}`, () => {
  test.use({ viewport: desktop.size });

  for (const view of VIEWS) {
    test(`${view.title}: the aborted script shows the alert, and Reload shows the view at the same address`, async ({ page }) => {
      await failThenReload(page, view, `/${view.hash}`, 'abort');
    });
  }

  test('a script that answers 404, as after a deploy, shows the same alert and Reload', async ({ page }) => {
    await failThenReload(page, VIEWS[1], '/#/now', 404);
  });

  test('Reload keeps the address and the filters of the Backlog', async ({ page, playwright, baseURL }) => {
    const api = await playwright.request.newContext({
      baseURL,
      extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'view-load-error' },
    });
    const [chosen, other] = ['e2e-vle-chosen', 'e2e-vle-other'];
    for (const slug of [chosen, other]) {
      expect((await api.post('/api/v1/initiatives', { data: { slug, title: slug } })).status()).toBe(201);
      expect((await api.post('/api/v1/tasks', { data: { initiative: slug, title: `Ready in ${slug}` } })).status()).toBe(201);
    }
    await api.dispose();

    await failThenReload(page, VIEWS[2], `/#/backlog?initiative=${chosen}&notready=1`, 'abort');
    await expect(page.locator(`[data-testid=backlog-group][data-initiative="${chosen}"]`)).toBeVisible();
    await expect(page.locator(`[data-testid=backlog-group][data-initiative="${other}"]`)).toHaveCount(0);
    await expect(page.getByTestId('backlog-notready')).toBeChecked();
  });
});
