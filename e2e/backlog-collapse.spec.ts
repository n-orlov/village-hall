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
  const held = [
    await task(first, 'Collapse one'),
    await task(first, 'Collapse two'),
    await task(first, 'Collapse watch', { kind: 'watch', cadence_seconds: 900 }),
  ];
  const other = await task(second, 'Collapse other');
  return { api, first, second, task, held, other };
}

const groupOf = (page: Page, slug: string) => page.locator(`[data-testid=backlog-group][data-initiative="${slug}"]`);
const toggleOf = (page: Page, slug: string) => groupOf(page, slug).getByRole('button', { name: `Tasks in ${slug}`, exact: true });
// Read once, with no retry: a change is saved as it is made.
const saved = (page: Page) => page.evaluate((key) => localStorage.getItem(key), KEY);
const value = (...collapsed: string[]) => JSON.stringify({ v: 1, collapsed });

// A browser with no Web Locks, as on a plain http page: the app then takes its locks from IndexedDB.
const withoutWebLocks = () => Object.defineProperty(navigator, 'locks', { value: undefined });
// And one that offers no IndexedDB either: it saves with no lock.
const withoutAnyLock = () => {
  Object.defineProperty(navigator, 'locks', { value: undefined });
  Object.defineProperty(window, 'indexedDB', { value: undefined });
};

/**
 * Comes back when the saves a page without Web Locks has asked for have run: a `readwrite` transaction made now runs
 * after theirs (web/src/lib/transactionLocks.ts). With Web Locks a page in view saves at once: nothing to wait for.
 */
const savesRun = (page: Page) =>
  page.evaluate(async () => {
    if (navigator.locks || !window.indexedDB) return;
    await new Promise<void>((done) => {
      const open = indexedDB.open('vh.visit');
      open.onsuccess = () => {
        const transaction = open.result.transaction('vh.visit', 'readwrite');
        transaction.objectStore('vh.visit').count();
        transaction.oncomplete = () => {
          open.result.close();
          done();
        };
      };
    });
  });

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

/**
 * Runs in the page before its scripts and notes the ref of every tile that enters or leaves the document, so a tile
 * drawn for one moment is noted too.
 */
function recordTiles() {
  const seen = new Set<string>();
  Object.assign(window, { tilesSeen: seen });
  new MutationObserver((records) => {
    for (const node of records.flatMap((record) => [...record.addedNodes, ...record.removedNodes])) {
      if (!(node instanceof Element)) continue;
      const tiles = [...node.querySelectorAll('[data-testid=backlog-tile]')];
      if (node.matches('[data-testid=backlog-tile]')) tiles.push(node);
      for (const tile of tiles) seen.add(tile.getAttribute('data-ref') ?? '');
    }
  }).observe(document, { childList: true, subtree: true });
}

type Recorded = Window & { tilesSeen: Set<string> };
const tilesSeen = (page: Page) => page.evaluate(() => [...(window as unknown as Recorded).tilesSeen]);
// For the ways that keep the document: what was drawn before them is forgotten.
const forgetTiles = (page: Page) => page.evaluate(() => (window as unknown as Recorded).tilesSeen.clear());

const navigate = (page: Page, name: 'Now' | 'Backlog') => page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name }).click();

async function leaveBacklog(page: Page) {
  await navigate(page, 'Now');
  await expect(page).toHaveURL(/#\/now/, FIVE_SECONDS);
  await expect(page.getByTestId('backlog-view')).toHaveCount(0);
}

type Seeded = Awaited<ReturnType<typeof seed>>;

/** Closes the three tasks of the first initiative through the API; `closeFirst` then closes the initiative. */
async function closeTasks(s: Seeded) {
  for (const ref of s.held) expect((await s.api.post(`/api/v1/tasks/${ref}/close`, { data: { resolution: 'dropped' } })).status()).toBe(200);
}
const closeFirst = async (s: Seeded) => expect((await s.api.post(`/api/v1/initiatives/${s.first}/close`, { data: {} })).status()).toBe(200);

/** Holds every read of the task list until the returned function is called; reads after that pass. */
async function holdTaskReads(page: Page) {
  let open: () => void = () => undefined;
  const gate = new Promise<void>((resolve) => (open = resolve));
  const isTaskRead = (url: URL) => url.pathname === '/api/v1/tasks';
  await page.route(isTaskRead, async (route) => {
    await gate;
    await route.continue();
  });
  return () => open();
}

/** As `holdTaskReads`, but the server answers each read before it is held, so a sign out cannot turn it away. */
async function holdTaskAnswers(page: Page, answered: () => void) {
  const gate = Promise.withResolvers<void>();
  await page.route(
    (url) => url.pathname === '/api/v1/tasks',
    async (route) => {
      const response = await route.fetch();
      answered();
      await gate.promise;
      await route.fulfill({ response });
    },
  );
  return () => gate.resolve();
}

// The quick-add select offers what the accepted read of the open initiatives has.
const offered = (page: Page, slug: string) => page.getByTestId('backlog-quickadd-initiative').locator(`option[value="${slug}"]`);

const titleBox = (page: Page) => page.getByTestId('backlog-quickadd-title');
const chooseInitiative = (page: Page, slug: string) => page.getByTestId('backlog-quickadd-initiative').selectOption(slug);

// The two ways to file from the box; Add takes the focus off the title box, which the view puts back.
const FILINGS: { stream: 'up' | 'aborted'; file: (page: Page) => Promise<void> }[] = [
  { stream: 'up', file: (page) => page.getByTestId('backlog-quickadd-add').click() },
  { stream: 'aborted', file: (page) => titleBox(page).press('Enter') },
];

/** Opens the Backlog and collapses both seeded groups. */
async function collapseBoth(page: Page, s: Seeded) {
  await page.goto('/#/backlog');
  await expect(groupOf(page, s.second)).toBeVisible(FIVE_SECONDS);
  await toggleOf(page, s.first).click();
  await toggleOf(page, s.second).click();
  expect(await saved(page)).toBe(value(s.first, s.second));
}

// The bulk actions over a collapsed group (R2): the two seeded groups alone, the first with four ready tasks, in order.
async function openBulk(page: Page, playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, name: string) {
  const s = await seed(playwright, baseURL, name);
  const tiles = [s.held[0]!, s.held[1]!, await s.task(s.first, 'Collapse three'), await s.task(s.first, 'Collapse four')];
  await page.goto(`/#/backlog?initiative=${s.first}&initiative=${s.second}`);
  await expect(groupOf(page, s.second)).toBeVisible(FIVE_SECONDS);
  await expectExpanded(page, s.first, 4);
  expect(await drawn(page, s.first)).toEqual(tiles);
  return { ...s, tiles };
}

const tileBox = (page: Page, ref: string) => page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`).getByTestId('select-tile');
const groupBox = (page: Page, slug: string) => groupOf(page, slug).getByTestId('select-group');
const barButton = (page: Page, name: string) => page.getByTestId('bulk-bar').getByRole('button', { name, exact: true });
const expectSelected = (page: Page, n: number) => expect(page.getByTestId('bulk-count')).toHaveText(`${n} selected`);
const drawn = (page: Page, slug: string) =>
  groupOf(page, slug)
    .getByTestId('backlog-tile')
    .evaluateAll((tiles) => tiles.map((tile) => tile.getAttribute('data-ref')));

/** Which of the four tiles are ticked, read off their checkboxes. */
async function expectTicked(page: Page, tiles: string[], ticked: string[]) {
  for (const ref of tiles) await expect(tileBox(page, ref)).toBeChecked({ checked: ticked.includes(ref) });
}

// The ready tasks of the first initiative in the order the API returns them.
async function apiOrder(s: Seeded) {
  const response = await s.api.get(`/api/v1/tasks?initiative=${s.first}&status=open&ready=true&sort=rank`);
  expect(response.status()).toBe(200);
  return ((await response.json()) as { items: { ref: string }[] }).items.map((task) => task.ref);
}

// The reason a batch's refusal leaves on the tile `ref`.
const reasonOf = (page: Page, ref: string) => page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`).getByTestId('bulk-row-error');

/** Refuses the `endpoint` request of the one task `ref` with `detail`; the others reach the server. */
async function refuse(page: Page, endpoint: 'move' | 'close', ref: string, detail: string) {
  await page.route(`**/api/v1/tasks/${ref}/${endpoint}`, (route) =>
    route.fulfill({
      status: 409,
      contentType: 'application/problem+json',
      body: JSON.stringify({ type: 'about:blank', title: 'Conflict', status: 409, detail, next: 'Read what exists, or choose another name.' }),
    }),
  );
}

/**
 * Ticks the third and fourth tiles, collapses their group and presses To top with the third tile's move refused and the
 * read the batch makes when it ends held: it comes back with that read asked for and unanswered, and what releases it.
 */
async function refusedMoveHeld(page: Page, s: Awaited<ReturnType<typeof openBulk>>, hold: (page: Page) => Promise<() => void> = holdTaskReads) {
  const [, , three, four] = s.tiles as [string, string, string, string];
  await tileBox(page, three).check();
  await tileBox(page, four).check();
  await toggleOf(page, s.first).click();
  await expectCollapsed(page, s.first, 4);
  await refuse(page, 'move', three, 'moved elsewhere');
  const release = await hold(page);
  const asked = page.waitForRequest((request) => new URL(request.url()).pathname === '/api/v1/tasks', FIVE_SECONDS);
  await barButton(page, 'To top (2)').click();
  await asked;
  return release;
}

// A bare fragment, and a query that still draws both groups and adds the watch task to the first one.
const FRAGMENTS = [
  { name: 'a bare fragment', query: '', count: 2, filters: null },
  { name: 'a query in the fragment', query: '?watch=1', count: 3, filters: JSON.stringify({ v: 1, query: 'watch=1' }) },
];

// The two ways to collapse the group of a tile being dragged, each from the keyboard, as the mouse is holding the handle.
const DRAG_COLLAPSES: { name: string; slug: string; collapse: (page: Page, slug: string) => Promise<void> }[] = [
  { name: 'its toggle', slug: 'toggle', collapse: (page, slug) => toggleOf(page, slug).press('Enter') },
  { name: 'Collapse all', slug: 'all', collapse: (page) => page.getByTestId('backlog-collapse-all').press('Enter') },
];

const handleOf = (page: Page, ref: string) => page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`).getByTestId('backlog-tile-handle');

async function centre(target: Locator) {
  const box = (await target.boundingBox())!;
  return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
}

/** Presses the mouse on the handle of the tile `ref` and moves it far enough to be a drag; the button stays down. */
async function startDrag(page: Page, ref: string) {
  const from = await centre(handleOf(page, ref));
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x, from.y + 12, { steps: 3 });
  await expect(page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`)).toHaveAttribute('data-dragging', 'true');
}

const WAYS: { name: string; use: (toggle: Locator) => Promise<void> }[] = [
  { name: 'click', use: (toggle) => toggle.click() },
  { name: 'Enter', use: (toggle) => toggle.press('Enter') },
  { name: 'Space', use: (toggle) => toggle.press(' ') },
];

const SAVES = `${KEY}-saves`;
const preferences = (page: Page) => page.evaluate((keys) => keys.map((key) => localStorage.getItem(key)), [KEY, SAVES]);

const pressSignOut = (page: Page) => page.getByTestId('sidebar-foot').getByRole('button', { name: 'Sign out' }).click();

async function signOut(page: Page) {
  await pressSignOut(page);
  await expect(page.getByTestId('signed-out')).toBeVisible(FIVE_SECONDS);
  expect(await preferences(page)).toEqual([null, null]);
}

/**
 * Lets `release` answer a request held at `path`, and comes back once the page has read the answer's body and run what
 * follows from it: the mark is set by a task of its own, after every microtask the answer started.
 */
async function answer(page: Page, path: string, release: () => void) {
  await page.evaluate((read) => {
    const parse = Response.prototype.json;
    Response.prototype.json = async function () {
      const body: unknown = await parse.call(this);
      if (new URL(this.url).pathname === read) setTimeout(() => (document.documentElement.dataset.answered = 'yes'));
      return body;
    };
  }, path);
  release();
  await expect(page.locator('html')).toHaveAttribute('data-answered', 'yes', FIVE_SECONDS);
}

// Work still out when the person signs out must not write the collapsed groups back. Sign out is in the sidebar here.
test.describe('Backlog collapse and sign-out', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test('a quick-add answered after sign-out writes neither key back', async ({ page, playwright, baseURL }) => {
    const s = await seed(playwright, baseURL, 'out-quickadd');
    const title = 'Quick-add filed just before sign-out';
    await page.goto(`/#/backlog?initiative=${s.first}`);
    await toggleOf(page, s.first).click();
    await expectCollapsed(page, s.first, 2);

    const committed = Promise.withResolvers<number>();
    const release = Promise.withResolvers<void>();
    await page.route('**/api/v1/tasks', async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      const response = await route.fetch();
      committed.resolve(response.status());
      await release.promise;
      await route.fulfill({ response });
    });
    await chooseInitiative(page, s.first);
    await titleBox(page).fill(title);
    await titleBox(page).press('Enter');
    expect(await committed.promise).toBe(201);
    await signOut(page);
    await answer(page, '/api/v1/tasks', release.resolve);
    expect(await preferences(page)).toEqual([null, null]);
    await s.api.dispose();
  });

  test('a bulk move that ends with a refused tile after sign-out writes neither key back', async ({ page, playwright, baseURL }) => {
    const s = await openBulk(page, playwright, baseURL, 'out-bulk');
    const answered = Promise.withResolvers<void>();
    const release = await refusedMoveHeld(page, s, (on) => holdTaskAnswers(on, answered.resolve));
    await answered.promise;
    await signOut(page);
    await answer(page, '/api/v1/tasks', release);
    expect(await preferences(page)).toEqual([null, null]);
    await s.api.dispose();
  });

  test('a read of the open initiatives that drops a closed one after sign-out writes neither key back', async ({ page, playwright, baseURL }) => {
    const s = await seed(playwright, baseURL, 'out-read');
    await collapseBoth(page, s);
    // The filter hides the first group, so the read that finds its initiative closed drops the slug.
    await page.goto(`/#/backlog?initiative=${s.second}`);
    await expect(groupOf(page, s.first)).toHaveCount(0, FIVE_SECONDS);
    await expect(offered(page, s.first)).toHaveCount(1, FIVE_SECONDS);

    const asked = Promise.withResolvers<void>();
    const release = Promise.withResolvers<void>();
    await page.route(
      (url) => url.pathname === '/api/v1/initiatives',
      async (route) => {
        if (new URL(route.request().url()).searchParams.get('status') !== 'open') return route.continue();
        const response = await route.fetch();
        asked.resolve();
        await release.promise;
        await route.fulfill({ response });
      },
    );
    await closeTasks(s);
    await closeFirst(s);
    await asked.promise;
    expect(await saved(page)).toBe(value(s.first, s.second));
    await signOut(page);
    await answer(page, '/api/v1/initiatives', release.resolve);
    expect(await preferences(page)).toEqual([null, null]);
    await s.api.dispose();
  });

  /** Signs in again on the Signed out view of `page` and collapses the first group anew; returns what is then saved. */
  async function collapseInNewVisit(page: Page, s: Seeded, count: number) {
    await page.getByRole('link', { name: 'Sign in' }).click();
    await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible(FIVE_SECONDS);
    expect(await preferences(page)).toEqual([null, null]);
    await page.goto(`/#/backlog?initiative=${s.first}&initiative=${s.second}`);
    await expectExpanded(page, s.first, count);
    await toggleOf(page, s.first).click();
    await savesRun(page);
    const kept = await preferences(page);
    expect(kept[0]).toBe(value(s.first));
    expect(Object.keys((JSON.parse(kept[1]!) as { saves: object }).saves)).toEqual([s.first]);
    return kept;
  }

  /** Files a task into the first group with the server's answer held; comes back once the server has filed it. */
  async function fileHeld(page: Page, s: Seeded) {
    const committed = Promise.withResolvers<number>();
    const release = Promise.withResolvers<void>();
    await page.route('**/api/v1/tasks', async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      const response = await route.fetch();
      committed.resolve(response.status());
      await release.promise;
      await route.fulfill({ response });
    });
    await chooseInitiative(page, s.first);
    await titleBox(page).fill('Filed in the visit before');
    await titleBox(page).press('Enter');
    expect(await committed.promise).toBe(201);
    return () => release.resolve();
  }

  // The first tab's work is still out when the person signs out, signs in again and collapses the same group in a second.
  const LATE: { name: string; slug: string; count: number; start: (page: Page, s: Awaited<ReturnType<typeof openBulk>>) => Promise<() => void> }[] = [
    {
      name: 'a refused bulk Close',
      slug: 'close',
      count: 4,
      start: async (page, s) => {
        await tileBox(page, s.tiles[2]!).check();
        await toggleOf(page, s.first).click();
        await refuse(page, 'close', s.tiles[2]!, 'closed elsewhere');
        const answered = Promise.withResolvers<void>();
        const release = await holdTaskAnswers(page, answered.resolve);
        await barButton(page, 'Close (1)').click();
        await page.getByRole('dialog', { name: 'Close 1 task' }).getByRole('button', { name: 'Close 1', exact: true }).click();
        await answered.promise;
        return release;
      },
    },
    {
      name: 'a refused To top',
      slug: 'top',
      count: 4,
      start: async (page, s) => {
        const answered = Promise.withResolvers<void>();
        const release = await refusedMoveHeld(page, s, (on) => holdTaskAnswers(on, answered.resolve));
        await answered.promise;
        return release;
      },
    },
    {
      name: 'a quick-add',
      slug: 'file',
      count: 5,
      start: async (page, s) => {
        await toggleOf(page, s.first).click();
        return fileHeld(page, s);
      },
    },
  ];
  for (const late of [...LATE.map((late) => ({ ...late, locks: true })), { ...LATE[2]!, locks: false }]) {
    const browser = late.locks ? '' : ' with no Web Locks';
    test(`${late.name} answered in the old tab after signing in again in another${browser} leaves what is saved there`, async ({ page, context, playwright, baseURL }) => {
      if (!late.locks) await context.addInitScript(withoutWebLocks);
      const s = await openBulk(page, playwright, baseURL, `again-${late.slug}${late.locks ? '' : '-bare'}`);
      const release = await late.start(page, s);
      const tab = await context.newPage();
      await tab.goto('/#/now');
      await signOut(tab);
      const kept = await collapseInNewVisit(tab, s, late.count);

      await answer(page, '/api/v1/tasks', release);
      await expect(toggleOf(page, s.first)).toHaveAttribute('aria-expanded', 'true', FIVE_SECONDS); // the answer did its work here
      await savesRun(page);
      expect(await preferences(page)).toEqual(kept);
      await tab.reload();
      await expectCollapsed(tab, s.first, late.count);
      await toggleOf(tab, s.first).click();
      await savesRun(tab);
      expect(await saved(tab)).toBe(value());
      await s.api.dispose();
    });
  }

  test('a quick-add answered after the same page is signed in again, with no reload, leaves what is saved', async ({ page, context, playwright, baseURL }) => {
    const s = await openBulk(page, playwright, baseURL, 'again-back');
    await toggleOf(page, s.first).click();
    const release = await fileHeld(page, s);
    await signOut(page);
    const tab = await context.newPage();
    await tab.goto('/#/signed-out');
    const kept = await collapseInNewVisit(tab, s, 5);

    await page.goBack();
    await expectCollapsed(page, s.first, 5);
    await answer(page, '/api/v1/tasks', release);
    expect(await preferences(page)).toEqual(kept);
    await toggleOf(page, s.second).click(); // the view opened since saves as before
    expect(await saved(page)).toBe(value(s.first, s.second));
    await s.api.dispose();
  });

  // A save that has begun in one tab and is stopped before one of its two writes while the person signs out in another:
  // the sign out waits for it, so it clears what the save wrote, and nothing comes back after it.
  const STOPPED: { name: string; slug: string; key: string; press: (page: Page, s: Seeded) => Locator }[] = [
    { name: 'Expand all before its first write', slug: 'expand', key: SAVES, press: (page) => page.getByTestId('backlog-expand-all') },
    { name: 'Expand all between its two writes', slug: 'between', key: KEY, press: (page) => page.getByTestId('backlog-expand-all') },
    { name: 'Collapse all before its first write', slug: 'collapse', key: SAVES, press: (page) => page.getByTestId('backlog-collapse-all') },
    { name: 'the toggle of another group between its two writes', slug: 'toggle', key: KEY, press: (page, s) => toggleOf(page, s.second) },
  ];
  const stops = [
    ...STOPPED.map((stopped) => ({ ...stopped, locks: true })),
    ...[STOPPED[1]!, STOPPED[2]!].map((stopped) => ({ ...stopped, locks: false })),
  ];
  for (const stopped of stops) {
    const browser = stopped.locks ? '' : ' with no Web Locks';
    test(`a sign-out in another tab waits for ${stopped.name}${browser}, and neither key comes back`, async ({ page, context, playwright, baseURL }) => {
      if (!stopped.locks) await context.addInitScript(withoutWebLocks);
      const s = await openBulk(page, playwright, baseURL, `stop-${stopped.slug}${stopped.locks ? '' : '-bare'}`);
      await toggleOf(page, s.first).click();
      await savesRun(page);
      const tab = await context.newPage();
      await tab.goto('/#/now');
      await tab.evaluate((keys) => {
        window.addEventListener('storage', () => {
          const signedOut = document.querySelector('[data-testid=signed-out]') !== null;
          if (signedOut && keys.some((key) => localStorage.getItem(key) !== null)) document.documentElement.dataset.written = 'after sign-out';
        });
      }, [KEY, SAVES]);

      const session = await context.newCDPSession(page);
      await session.send('Debugger.enable');
      await page.evaluate((stopAt) => {
        const write = Storage.prototype.setItem;
        Storage.prototype.setItem = function (name, text) {
          if (name === stopAt) {
            Storage.prototype.setItem = write;
            // eslint-disable-next-line no-debugger -- the test stops the page here
            debugger;
          }
          write.call(this, name, text);
        };
      }, stopped.key);
      const paused = new Promise<void>((resolve) => session.once('Debugger.paused', () => resolve()));
      const pressed = stopped.press(page, s).dispatchEvent('click');
      await paused;
      const loggedOut = tab.waitForResponse('**/auth/logout');
      await pressSignOut(tab);
      expect((await loggedOut).ok()).toBe(true);
      // The sign out has asked for the lock once it has taken the visit's id away.
      const waiting = () => tab.evaluate(async () => (await navigator.locks.query()).pending?.map(({ name, mode }) => `${name} ${mode}`));
      if (stopped.locks) await expect.poll(waiting, FIVE_SECONDS).toEqual(['vh.visit exclusive']);
      else await expect.poll(() => tab.evaluate(() => localStorage.getItem('vh.visit')), FIVE_SECONDS).toBeNull();
      await expect(tab.getByTestId('signed-out')).toHaveCount(0);

      await session.send('Debugger.resume');
      await pressed;
      await expect(tab.getByTestId('signed-out')).toBeVisible(FIVE_SECONDS);
      expect(await preferences(tab)).toEqual([null, null]);
      await toggleOf(page, s.first).click(); // the old tab goes on, unsaved
      await savesRun(page);
      await expect(tab.locator('html')).not.toHaveAttribute('data-written', 'after sign-out');
      await tab.reload();
      await expect(tab.getByTestId('signed-out')).toBeVisible(FIVE_SECONDS);
      expect(await preferences(tab)).toEqual([null, null]);
      expect(await preferences(page)).toEqual([null, null]);
      await s.api.dispose();
    });
  }

  test('a Backlog whose session was being read when the person signed out in another tab writes neither key', async ({ page, context, playwright, baseURL }) => {
    const s = await seed(playwright, baseURL, 'out-session');
    const tab = await context.newPage();
    await tab.goto('/#/now');
    await expect(tab.getByRole('navigation', { name: 'Main' })).toBeVisible(FIVE_SECONDS);

    // The old session's answers: the server gives them before the sign out, and the page gets them after it.
    const answered = Promise.withResolvers<void>();
    const release = Promise.withResolvers<void>();
    await page.route('**/auth/session', async (route) => {
      const response = await route.fetch();
      answered.resolve();
      await release.promise;
      await route.fulfill({ response });
    });
    const tasks = await tab.request.get('/api/v1/tasks?limit=200');
    const body = await tasks.text();
    await page.route((url) => url.pathname === '/api/v1/tasks', (route) => route.fulfill({ status: 200, contentType: 'application/json', body }));
    await page.goto(`/#/backlog?initiative=${s.first}`);
    await answered.promise;
    await signOut(tab);
    release.resolve();
    await page.getByTestId('backlog-collapse-all').click();
    await expect(page.getByTestId('backlog-tile')).toHaveCount(0);
    expect(await preferences(page)).toEqual([null, null]);
    expect(await preferences(tab)).toEqual([null, null]);
    await s.api.dispose();
  });

  test('a tab out of view saves the expansion of a quick-add during the visit, and not after a sign-out', async ({ page, context, playwright, baseURL }) => {
    const s = await openBulk(page, playwright, baseURL, 'hidden');
    const hide = () =>
      page.evaluate(() => {
        Object.defineProperty(document, 'hidden', { configurable: true, get: () => true });
        document.dispatchEvent(new Event('visibilitychange'));
      });
    await page.getByTestId('backlog-collapse-all').click();
    const first = await fileHeld(page, s);
    await hide();
    await answer(page, '/api/v1/tasks', first);
    await expect.poll(() => saved(page), FIVE_SECONDS).toBe(value(s.second));

    await page.unrouteAll({ behavior: 'wait' });
    await page.evaluate(() => delete document.documentElement.dataset.answered);
    await toggleOf(page, s.first).click();
    await expect.poll(() => saved(page), FIVE_SECONDS).toBe(value(s.second, s.first));
    const second = await fileHeld(page, s);
    const tab = await context.newPage();
    await tab.goto('/#/now');
    await signOut(tab);
    await answer(page, '/api/v1/tasks', second);
    await expect(toggleOf(page, s.first)).toHaveAttribute('aria-expanded', 'true', FIVE_SECONDS); // the answer did its work here
    await page.evaluate(() => navigator.locks.request('vh.visit', { mode: 'exclusive' }, () => undefined)); // after its save would have run
    expect(await preferences(page)).toEqual([null, null]);
    expect(await preferences(tab)).toEqual([null, null]);
    await s.api.dispose();
  });

  test('a toggle pressed in a tab left open after sign-out in another writes neither key', async ({ page, context, playwright, baseURL }) => {
    const s = await openBulk(page, playwright, baseURL, 'left-open');
    await toggleOf(page, s.first).click();
    const tab = await context.newPage();
    await tab.goto('/#/now');
    await signOut(tab);
    await toggleOf(page, s.first).click();
    await toggleOf(page, s.second).click();
    await expect(toggleOf(page, s.first)).toHaveAttribute('aria-expanded', 'true');
    await expect(toggleOf(page, s.second)).toHaveAttribute('aria-expanded', 'false');
    expect(await preferences(page)).toEqual([null, null]);
    await s.api.dispose();
  });
});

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

    test('Collapse all and Expand all act on the groups drawn, both hold after a reload, and they show only with a group', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-all`);
      // The two initiative chips make the seeded groups the only ones drawn.
      await page.goto(`/#/backlog?initiative=${s.first}&initiative=${s.second}`);
      await expect(groupOf(page, s.second)).toBeVisible(FIVE_SECONDS);
      await expect(page.getByTestId('backlog-group')).toHaveCount(2);
      const collapseAll = page.getByTestId('backlog-toggles').getByTestId('backlog-collapse-all');
      const expandAll = page.getByTestId('backlog-toggles').getByTestId('backlog-expand-all');
      await expect(collapseAll).toHaveRole('button');
      await expect(collapseAll).toHaveAccessibleName('Collapse all');
      await expect(expandAll).toHaveRole('button');
      await expect(expandAll).toHaveAccessibleName('Expand all');

      await collapseAll.click();
      expect(await saved(page)).toBe(value(s.first, s.second));
      await expectCollapsed(page, s.first, 2);
      await expectCollapsed(page, s.second, 1);
      await page.reload();
      await expect(groupOf(page, s.second)).toBeVisible(FIVE_SECONDS);
      await expectCollapsed(page, s.first, 2);
      await expectCollapsed(page, s.second, 1);

      await expandAll.click();
      expect(await saved(page)).toBe(value());
      await expectExpanded(page, s.first, 2);
      await expectExpanded(page, s.second, 1);
      await page.reload();
      await expect(groupOf(page, s.second)).toBeVisible(FIVE_SECONDS);
      await expectExpanded(page, s.first, 2);
      await expectExpanded(page, s.second, 1);

      // A tag no task has: no group is drawn, so neither button is there.
      await page.goto(`/#/backlog?tag=e2e-blc-${vp.name}-none`);
      await expect(page.getByTestId('backlog-empty')).toBeVisible(FIVE_SECONDS);
      await expect(page.getByTestId('backlog-collapse-all')).toHaveCount(0);
      await expect(page.getByTestId('backlog-expand-all')).toHaveCount(0);
      await s.api.dispose();
    });

    test('Collapse all and Expand all leave a group that a filter hides as it is', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-all-hidden`);
      const underFilter = async () => {
        await page.goto(`/#/backlog?initiative=${s.second}`);
        await expect(groupOf(page, s.second)).toBeVisible(FIVE_SECONDS);
        await expect(groupOf(page, s.first)).toHaveCount(0);
      };
      const clearFilter = async () => {
        await page.getByTestId('clear-filters').click();
        await expect(groupOf(page, s.first)).toBeVisible(FIVE_SECONDS);
      };

      await underFilter();
      await page.getByTestId('backlog-collapse-all').click();
      expect(await saved(page)).toBe(value(s.second));
      await expectCollapsed(page, s.second, 1);
      await clearFilter();
      await expectExpanded(page, s.first, 2);
      await expectCollapsed(page, s.second, 1);

      await toggleOf(page, s.first).click();
      await underFilter();
      await page.getByTestId('backlog-expand-all').click();
      expect(await saved(page)).toBe(value(s.first));
      await expectExpanded(page, s.second, 1);
      await clearFilter();
      await expectCollapsed(page, s.first, 2);
      await expectExpanded(page, s.second, 1);
      await s.api.dispose();
    });

    for (const filing of FILINGS) {
      test(`a task filed by quick-add expands its collapsed group, saved, with the focus in the title box, with the stream ${filing.stream}`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `${vp.name}-add-${filing.stream}`);
        if (filing.stream === 'aborted') await page.route('**/api/v1/stream', (route) => route.abort());
        await collapseBoth(page, s);
        const indicator = page.getByTestId('live-indicator').first();
        if (filing.stream === 'up') await expect(indicator).toHaveAttribute('data-state', 'live', FIVE_SECONDS);
        else await expect(indicator).not.toHaveAttribute('data-state', 'live');
        const titles = groupOf(page, s.first).getByTestId('backlog-tile-title');
        const file = async (title: string) => {
          await chooseInitiative(page, s.first);
          await titleBox(page).fill(title);
          await filing.file(page);
          await expect(titleBox(page)).toHaveValue('', FIVE_SECONDS);
        };

        await file('Collapse filed');
        await expect(titles.last()).toHaveText('Collapse filed', FIVE_SECONDS);
        await expectExpanded(page, s.first, 3);
        await expect(titleBox(page)).toBeFocused();
        // Only the group filed into was expanded.
        expect(await saved(page)).toBe(value(s.second));
        await expectCollapsed(page, s.second, 1);
        await page.reload();
        await expect(groupOf(page, s.second)).toBeVisible(FIVE_SECONDS);
        await expectExpanded(page, s.first, 3);
        await expect(titles.last()).toHaveText('Collapse filed');
        await expectCollapsed(page, s.second, 1);

        // A group drawn expanded here that another tab has saved as collapsed stays saved so.
        await page.evaluate(([key, text]) => localStorage.setItem(key, text), [KEY, value(s.first, s.second)]);
        await file('Collapse filed again');
        await expect(titles.last()).toHaveText('Collapse filed again', FIVE_SECONDS);
        await expectExpanded(page, s.first, 4);
        expect(await saved(page)).toBe(value(s.first, s.second));
        await s.api.dispose();
      });
    }

    test('an empty title and a title the server refuses leave the group collapsed', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-add-refused`);
      await collapseBoth(page, s);
      await chooseInitiative(page, s.first);
      const stillCollapsed = async () => {
        await expectCollapsed(page, s.first, 2);
        expect(await saved(page)).toBe(value(s.first, s.second));
      };
      for (const title of ['', '   ']) {
        await titleBox(page).fill(title);
        await titleBox(page).press('Enter');
        await expect(page.getByTestId('backlog-quickadd-title-error')).toBeVisible();
        await stillCollapsed();
      }
      // One character more than the server takes.
      const long = 'x'.repeat(201);
      await titleBox(page).fill(long);
      await titleBox(page).press('Enter');
      await expect(page.getByTestId('backlog-quickadd-error')).toBeVisible(FIVE_SECONDS);
      await expect(titleBox(page)).toHaveValue(long);
      await stillCollapsed();
      await s.api.dispose();
    });

    test('two ticked tiles stay ticked and counted through a collapse, and To top moves them while the group is collapsed', async ({ page, playwright, baseURL }) => {
      const s = await openBulk(page, playwright, baseURL, `${vp.name}-bulk-top`);
      const [one, two, three, four] = s.tiles as [string, string, string, string];
      await tileBox(page, three).check();
      await tileBox(page, four).check();
      await expectSelected(page, 2);

      await toggleOf(page, s.first).click();
      await expectCollapsed(page, s.first, 4);
      await expectSelected(page, 2);
      await expect(groupBox(page, s.first)).toHaveAttribute('aria-checked', 'mixed');
      await toggleOf(page, s.first).click();
      await expectExpanded(page, s.first, 4);
      await expectTicked(page, s.tiles, [three, four]);

      await toggleOf(page, s.first).click();
      await expectCollapsed(page, s.first, 4);
      await expectSelected(page, 2);
      await barButton(page, 'To top (2)').click();
      await expect(page.getByTestId('toast')).toHaveText('Moved 2', FIVE_SECONDS);
      await expectCollapsed(page, s.first, 4);
      await toggleOf(page, s.first).click();
      await expectExpanded(page, s.first, 4);
      expect(await drawn(page, s.first)).toEqual([three, four, one, two]);
      expect(await apiOrder(s)).toEqual([three, four, one, two]);
      await s.api.dispose();
    });

    test('To bottom moves two ticked tiles of a collapsed group in their order, and the group stays collapsed', async ({ page, playwright, baseURL }) => {
      const s = await openBulk(page, playwright, baseURL, `${vp.name}-bulk-bottom`);
      const [one, two, three, four] = s.tiles as [string, string, string, string];
      await tileBox(page, one).check();
      await tileBox(page, three).check();
      await toggleOf(page, s.first).click();
      await expectCollapsed(page, s.first, 4);
      await expectSelected(page, 2);

      await barButton(page, 'To bottom (2)').click();
      // The toast comes once the batch has ended and the list was read again.
      await expect(page.getByTestId('toast')).toHaveText('Moved 2', FIVE_SECONDS);
      expect(await apiOrder(s)).toEqual([two, four, one, three]);
      await expectCollapsed(page, s.first, 4);
      expect(await saved(page)).toBe(value(s.first));
      await toggleOf(page, s.first).click();
      await expectExpanded(page, s.first, 4);
      expect(await drawn(page, s.first)).toEqual([two, four, one, three]);
      await s.api.dispose();
    });

    test('the checkbox of a collapsed group ticks its tiles, which the bar counts and which are ticked after expanding', async ({ page, playwright, baseURL }) => {
      const s = await openBulk(page, playwright, baseURL, `${vp.name}-bulk-group`);
      await toggleOf(page, s.first).click();
      await expectCollapsed(page, s.first, 4);
      await groupBox(page, s.first).check();
      await expectSelected(page, 4);
      await expect(groupBox(page, s.first)).toBeChecked();
      await toggleOf(page, s.first).click();
      await expectExpanded(page, s.first, 4);
      await expectTicked(page, s.tiles, s.tiles);
      await expect(tileBox(page, s.other)).not.toBeChecked();
      await s.api.dispose();
    });

    test('Close from the bar closes the ticked tiles of a collapsed group', async ({ page, playwright, baseURL }) => {
      const s = await openBulk(page, playwright, baseURL, `${vp.name}-bulk-close`);
      const [one, two, three, four] = s.tiles as [string, string, string, string];
      await tileBox(page, one).check();
      await tileBox(page, three).check();
      await toggleOf(page, s.first).click();
      await expectCollapsed(page, s.first, 4);

      await barButton(page, 'Close (2)').click();
      const dialog = page.getByRole('dialog', { name: 'Close 2 tasks' });
      await expect(dialog.getByTestId('bulk-confirm-row')).toHaveCount(2);
      await dialog.getByRole('button', { name: 'Close 2', exact: true }).click();
      await expect(page.getByTestId('toast')).toHaveText('Closed 2', FIVE_SECONDS);
      for (const [ref, status] of [[one, 'closed'], [two, 'open'], [three, 'closed'], [four, 'open']] as const) {
        const task = (await (await s.api.get(`/api/v1/tasks/${ref}`)).json()) as { status: string };
        expect(task.status, ref).toBe(status);
      }
      await expectCollapsed(page, s.first, 2);
      await s.api.dispose();
    });

    test('a refused move expands the collapsed group once the list is read again, with the reason on the tile, saved', async ({ page, playwright, baseURL }) => {
      const s = await openBulk(page, playwright, baseURL, `${vp.name}-bulk-refused`);
      const [one, two, three, four] = s.tiles as [string, string, string, string];
      const release = await refusedMoveHeld(page, s);
      await expectCollapsed(page, s.first, 4);
      expect(await saved(page)).toBe(value(s.first));
      release();
      await expectExpanded(page, s.first, 4);
      await expect(reasonOf(page, three)).toHaveText('moved elsewhere');
      await expect(page.getByTestId('bulk-row-error')).toHaveCount(1);
      expect(await saved(page)).toBe(value());
      expect(await drawn(page, s.first)).toEqual([four, one, two, three]);
      await page.reload();
      await expectExpanded(page, s.first, 4);
      await s.api.dispose();
    });

    test('a refused tile that has left the result when the list is read again leaves its group collapsed', async ({ page, playwright, baseURL }) => {
      const s = await openBulk(page, playwright, baseURL, `${vp.name}-bulk-left`);
      const three = s.tiles[2]!;
      const release = await refusedMoveHeld(page, s);
      // Closed elsewhere before the held read reaches the server, so that read no longer has the tile.
      expect((await s.api.post(`/api/v1/tasks/${three}/close`, { data: { resolution: 'dropped' } })).status()).toBe(200);
      release();
      // The toast comes once the list was read again.
      await expect(page.getByTestId('toast')).toHaveText(`Moved 1, 1 failed: ${three} moved elsewhere`, FIVE_SECONDS);
      await expectCollapsed(page, s.first, 3);
      expect(await saved(page)).toBe(value(s.first));
      await s.api.dispose();
    });

    test('a refused Close of a tile in a collapsed group expands it with the reason', async ({ page, playwright, baseURL }) => {
      const s = await openBulk(page, playwright, baseURL, `${vp.name}-bulk-noclose`);
      const [one, , three] = s.tiles as [string, string, string, string];
      await tileBox(page, one).check();
      await tileBox(page, three).check();
      await toggleOf(page, s.first).click();
      await expectCollapsed(page, s.first, 4);
      await refuse(page, 'close', three, 'closed elsewhere');

      await barButton(page, 'Close (2)').click();
      await page.getByRole('dialog', { name: 'Close 2 tasks' }).getByRole('button', { name: 'Close 2', exact: true }).click();
      await expect(page.getByTestId('toast')).toHaveText(`Closed 1, 1 failed: ${three} closed elsewhere`, FIVE_SECONDS);
      await expectExpanded(page, s.first, 3);
      await expect(reasonOf(page, three)).toHaveText('closed elsewhere');
      await expect(tileBox(page, three)).toBeChecked();
      expect(await saved(page)).toBe(value());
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

    test('closing the tasks and then the initiative of a collapsed group removes its slug from the saved value', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-closed`);
      await collapseBoth(page, s);
      await expect(offered(page, s.first)).toHaveCount(1, FIVE_SECONDS);
      await closeTasks(s);
      // Its group is gone, but the initiative is open: the slug stays.
      await expect(groupOf(page, s.first)).toHaveCount(0, FIVE_SECONDS);
      expect(await saved(page)).toBe(value(s.first, s.second));
      await closeFirst(s);
      await expect.poll(() => saved(page), FIVE_SECONDS).toBe(value(s.second));
      await expect(offered(page, s.first)).toHaveCount(0);
      await expectCollapsed(page, s.second, 1);
      await s.api.dispose();
    });

    test('while the task read is held the slug of a closed initiative stays saved, and it goes once the read lands', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-held`);
      await collapseBoth(page, s);
      await expect(offered(page, s.first)).toHaveCount(1, FIVE_SECONDS);

      await test.step('a live refresh: the group is still drawn', async () => {
        const release = await holdTaskReads(page);
        await closeTasks(s);
        await closeFirst(s);
        // The initiative read has ended and was taken.
        await expect(offered(page, s.first)).toHaveCount(0, FIVE_SECONDS);
        await expectCollapsed(page, s.first, 2);
        expect(await saved(page)).toBe(value(s.first, s.second));
        release();
        await expect(groupOf(page, s.first)).toHaveCount(0, FIVE_SECONDS);
        await expect.poll(() => saved(page), FIVE_SECONDS).toBe(value(s.second));
      });

      await test.step('the first read after a reload: no group is drawn yet', async () => {
        await page.evaluate(([key, text]) => localStorage.setItem(key, text), [KEY, value(s.first, s.second)]);
        const release = await holdTaskReads(page);
        await page.reload();
        await expect(offered(page, s.second)).toHaveCount(1, FIVE_SECONDS);
        await expect(page.getByTestId('backlog-skeleton')).toBeVisible();
        expect(await saved(page)).toBe(value(s.first, s.second));
        release();
        await expect(groupOf(page, s.second)).toBeVisible(FIVE_SECONDS);
        await expect.poll(() => saved(page), FIVE_SECONDS).toBe(value(s.second));
        await expectCollapsed(page, s.second, 1);
      });
      await s.api.dispose();
    });

    test('a filter that hides a collapsed group leaves its slug saved, and the group is collapsed when the filter is cleared', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-hidden`);
      await collapseBoth(page, s);
      await page.goto(`/#/backlog?initiative=${s.second}`);
      await expect(groupOf(page, s.first)).toHaveCount(0, FIVE_SECONDS);
      // A read of the open initiatives taken while the group is hidden: after a reload, under the same filter.
      await page.reload();
      await expect(offered(page, s.first)).toHaveCount(1, FIVE_SECONDS);
      await expect(groupOf(page, s.second)).toBeVisible(FIVE_SECONDS);
      await expect(groupOf(page, s.first)).toHaveCount(0);
      expect(await saved(page)).toBe(value(s.first, s.second));
      await page.getByTestId('clear-filters').click();
      await expect(groupOf(page, s.first)).toBeVisible(FIVE_SECONDS);
      await expectCollapsed(page, s.first, 2);
      expect(await saved(page)).toBe(value(s.first, s.second));
      await s.api.dispose();
    });

    for (const [index, fragment] of FRAGMENTS.entries()) {
      test(`the group is collapsed from the first draw after a reload, in a new tab, through the navigation, Back and Forward, with ${fragment.name}`, async ({ context, page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `${vp.name}-restore-${index}`);
        await context.addInitScript(recordTiles);
        const hash = `#/backlog${fragment.query}`;
        const restored = async (on: Page) => {
          await expect(groupOf(on, s.second)).toBeVisible(FIVE_SECONDS);
          await expect(on).toHaveURL((url) => url.hash === hash, FIVE_SECONDS);
          await expectCollapsed(on, s.first, fragment.count);
          await expectExpanded(on, s.second, 1);
          const seen = await tilesSeen(on);
          // The recorder is at work: it has the tile of the expanded group.
          expect(seen).toContain(s.other);
          expect(seen.filter((ref) => s.held.includes(ref))).toEqual([]);
        };

        await page.goto(`/${hash}`);
        await expect(groupOf(page, s.first)).toBeVisible(FIVE_SECONDS);
        await expectExpanded(page, s.first, fragment.count);
        // Before the collapse the recorder notes the tiles of this group as well.
        expect(await tilesSeen(page)).toEqual(expect.arrayContaining(s.held.slice(0, fragment.count)));
        await toggleOf(page, s.first).click();
        await expectCollapsed(page, s.first, fragment.count);

        await test.step('reload', async () => {
          await page.reload();
          await restored(page);
        });
        await test.step('a new tab', async () => {
          const tab = await context.newPage();
          await tab.goto(`/${hash}`);
          await restored(tab);
          await tab.close();
        });
        await test.step('the navigation', async () => {
          await leaveBacklog(page);
          await forgetTiles(page);
          await navigate(page, 'Backlog');
          await restored(page);
        });
        await test.step('Back', async () => {
          await leaveBacklog(page);
          await forgetTiles(page);
          await page.goBack();
          await restored(page);
        });
        await test.step('Forward', async () => {
          await page.goBack();
          await expect(page).toHaveURL(/#\/now/, FIVE_SECONDS);
          await expect(page.getByTestId('backlog-view')).toHaveCount(0);
          await forgetTiles(page);
          await page.goForward();
          await restored(page);
        });
        await s.api.dispose();
      });

      test(`collapsing and expanding leave the fragment, the history and the saved filters alone, with ${fragment.name}`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `${vp.name}-history-${index}`);
        const state = () => page.evaluate(() => ({ hash: location.hash, entries: history.length, filters: localStorage.getItem('vh.view.v1.backlog') }));
        await page.goto('/#/now');
        await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible(FIVE_SECONDS);
        await page.goto(`/#/backlog${fragment.query}`);
        await expect(groupOf(page, s.first)).toBeVisible(FIVE_SECONDS);
        await expectExpanded(page, s.first, fragment.count);
        const before = await state();
        expect(before).toMatchObject({ hash: `#/backlog${fragment.query}`, filters: fragment.filters });

        await toggleOf(page, s.first).click();
        await expectCollapsed(page, s.first, fragment.count);
        expect(await state()).toEqual(before);
        await toggleOf(page, s.first).click();
        await expectExpanded(page, s.first, fragment.count);
        expect(await state()).toEqual(before);
        await toggleOf(page, s.first).click();
        await expectCollapsed(page, s.first, fragment.count);
        expect(await state()).toEqual(before);

        await page.goBack();
        await expect(page).toHaveURL(/#\/now/, FIVE_SECONDS);
        await expect(page.getByTestId('backlog-view')).toHaveCount(0);
        await s.api.dispose();
      });
    }

    for (const way of DRAG_COLLAPSES) {
      test(`collapsing the group of a tile being dragged with ${way.name} cancels the drag`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `${vp.name}-drag-${way.slug}`);
        const [one, two] = s.held as [string, string];
        const moves: string[] = [];
        page.on('request', (request) => {
          if (request.method() === 'POST' && request.url().endsWith('/move')) moves.push(request.url());
        });
        await page.goto(`/#/backlog?initiative=${s.first}&initiative=${s.second}`);
        await expect(groupOf(page, s.second)).toBeVisible(FIVE_SECONDS);
        await expectExpanded(page, s.first, 2);

        await startDrag(page, one);
        await way.collapse(page, s.first);
        await expectCollapsed(page, s.first, 2);
        // The release is over the header: over another handle it would end a drag that was still followed.
        const header = await centre(groupOf(page, s.first).getByTestId('backlog-group-count'));
        await page.mouse.move(header.x, header.y);
        await page.mouse.up();
        expect(moves).toEqual([]);

        // The live refreshes are not on hold: a task made behind the page is counted.
        const three = await s.task(s.first, 'Collapse three');
        await expectCollapsed(page, s.first, 3);
        await toggleOf(page, s.first).click();
        await expectExpanded(page, s.first, 3);
        expect(await drawn(page, s.first)).toEqual([one, two, three]);
        expect(moves).toEqual([]);

        // A new drag, of the second tile onto the upper half of the first.
        await groupOf(page, s.first).evaluate((el) => el.scrollIntoView());
        await page.evaluate(() => window.scrollBy(0, -40));
        await startDrag(page, two);
        const target = (await page.locator(`[data-testid=backlog-tile][data-ref="${one}"]`).boundingBox())!;
        await page.mouse.move(target.x + target.width * 0.25, target.y + target.height * 0.25, { steps: 8 });
        await expect(groupOf(page, s.first).getByTestId('backlog-drop-placeholder')).toHaveCount(1);
        const answered = page.waitForResponse((response) => response.url().endsWith('/move'), FIVE_SECONDS);
        await page.mouse.up();
        expect((await answered).status()).toBe(200);
        expect(await drawn(page, s.first)).toEqual([two, one, three]);
        expect(moves).toEqual([expect.stringContaining(`/api/v1/tasks/${two}/move`)]);
        await s.api.dispose();
      });
    }
  });
}

// Without Web Locks the collapsed groups are saved and restored as with them (the sign-out tests above run so too).
test.describe('Backlog collapse with no Web Locks', () => {
  const BROWSERS = [
    { name: 'no Web Locks', slug: 'bare', without: withoutWebLocks },
    { name: 'neither Web Locks nor IndexedDB', slug: 'none', without: withoutAnyLock },
  ];
  for (const browser of BROWSERS) {
    test(`with ${browser.name} a toggle is saved and restored on the first draw after a reload`, async ({ page, context, playwright, baseURL }) => {
      await context.addInitScript(browser.without);
      await context.addInitScript(recordTiles);
      const s = await seed(playwright, baseURL, `toggle-${browser.slug}`);
      await page.goto(`/#/backlog?initiative=${s.first}`);
      await expectExpanded(page, s.first, 2);
      expect(await page.evaluate(() => typeof navigator.locks)).toBe('undefined');

      await toggleOf(page, s.first).click();
      await expectCollapsed(page, s.first, 2);
      await savesRun(page);
      expect(await saved(page)).toBe(value(s.first));
      await page.reload();
      await expectCollapsed(page, s.first, 2);
      expect(await tilesSeen(page)).toEqual([]);
      await s.api.dispose();
    });
  }

  test('Collapse all and the expansion of a quick-add are saved, and a new tab opens with them', async ({ page, context, playwright, baseURL }) => {
    await context.addInitScript(withoutWebLocks);
    await context.addInitScript(recordTiles);
    const s = await seed(playwright, baseURL, 'all-bare');
    const address = `/#/backlog?initiative=${s.first}&initiative=${s.second}`;
    await page.goto(address);
    await expectExpanded(page, s.first, 2);
    await page.getByTestId('backlog-collapse-all').click();
    await savesRun(page);
    expect(await saved(page)).toBe(value(s.first, s.second));

    await chooseInitiative(page, s.first);
    await titleBox(page).fill('Filed without Web Locks');
    await titleBox(page).press('Enter');
    await expectExpanded(page, s.first, 3);
    await savesRun(page);
    expect(await saved(page)).toBe(value(s.second));

    const tab = await context.newPage();
    await tab.goto(address);
    await expectCollapsed(tab, s.second, 1);
    await expectExpanded(tab, s.first, 3);
    expect(await tilesSeen(tab)).not.toContain(s.other);
    await s.api.dispose();
  });
});
