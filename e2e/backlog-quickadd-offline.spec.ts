import { expect, type APIRequestContext, type Page } from '@playwright/test';
import { test } from './fixtures';
import { logicViewports } from './viewports';

// The Backlog's quick-add with the stream unavailable (PRD R5, R6, SPEC 11): the create response is drawn at once under the same
// tag and initiative filter, and in the same initiative and rank order, as the authoritative read (`GET /tasks?sort=rank`).
// Each test compares the groups and tiles actually rendered with that read, taken from the API after the add.
const FIVE_SECONDS = { timeout: 5000 };

async function post<T = Record<string, never>>(api: APIRequestContext, path: string, data: object): Promise<T> {
  const response = await api.post(path, { data });
  expect(response.status(), `${path} ${await response.text()}`).toBe(201);
  return (await response.json()) as T;
}

/** The groups on screen, in order, each with its tile refs in order, read in one evaluation. */
const rendered = (page: Page) =>
  page.evaluate(() =>
    [...document.querySelectorAll('[data-testid=backlog-group]')].map((group) => ({
      initiative: group.getAttribute('data-initiative') ?? '',
      refs: [...group.querySelectorAll('[data-testid=backlog-tile]')].map((tile) => tile.getAttribute('data-ref') ?? ''),
    })),
  );

/**
 * What the server's read says the Backlog holds under the filter: the ready open tasks in rank order, grouped as they come. `filter`
 * is a tag, or the chip query itself (`tag=...&initiative=...`) when it holds an `=`.
 */
async function authoritative(api: APIRequestContext, filter: string) {
  const chips = filter.includes('=') ? filter : `tag=${encodeURIComponent(filter)}`;
  const response = await api.get(`/api/v1/tasks?status=open&sort=rank&ready=true&limit=1000&${chips}`);
  const items = ((await response.json()) as { items: { ref: string; initiative: string }[] }).items;
  const groups: { initiative: string; refs: string[] }[] = [];
  for (const item of items) {
    const last = groups.find((g) => g.initiative === item.initiative);
    if (last === undefined) groups.push({ initiative: item.initiative, refs: [item.ref] });
    else last.refs.push(item.ref);
  }
  return groups;
}

async function filed(page: Page, slug: string, title: string) {
  await page.getByTestId('backlog-quickadd-initiative').selectOption(slug);
  await page.getByTestId('backlog-quickadd-title').fill(title);
  await page.getByTestId('backlog-quickadd-title').press('Enter');
  await expect(page.getByTestId('backlog-quickadd-title')).toHaveValue('', FIVE_SECONDS);
}

for (const vp of logicViewports) {
  test.describe(`Backlog quick-add with the stream down at ${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size });

    test('a task that matches the tag only through its initiative is drawn, one that does not match is not, and a new initiative takes its creation-order place', async ({ page, playwright, baseURL }) => {
      await page.route('**/api/v1/stream', (route) => route.abort());
      const api = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'quickadd-offline' } });
      const tag = `e2e-qo-${vp.name}`;
      const a = `e2e-qo-${vp.name}-a`;
      const b = `e2e-qo-${vp.name}-b`;
      const c = `e2e-qo-${vp.name}-c`;
      // Three initiatives made in the order a, b, c, all carrying the tag; b has no task yet, so the page opens with a and c only.
      for (const slug of [a, b, c]) await post(api, '/api/v1/initiatives', { slug, title: slug, tags: [tag] });
      await post(api, '/api/v1/tasks', { initiative: a, title: 'A first' });
      await post(api, '/api/v1/tasks', { initiative: c, title: 'C first' });
      await page.goto(`/#/backlog?tag=${tag}`);
      await expect.poll(() => rendered(page).then((g) => g.map((x) => x.initiative)), FIVE_SECONDS).toEqual([a, c]);
      await expect(page.getByTestId('live-indicator').first()).not.toHaveAttribute('data-state', 'live');

      // Matches by the initiative's tag alone (the task has no own tag): drawn in b's creation-order place, between a and c.
      await filed(page, b, `B inherited ${vp.name}`);
      await expect.poll(() => rendered(page).then((g) => g.map((x) => x.initiative)), FIVE_SECONDS).toEqual([a, b, c]);
      // Another task at the bottom of an existing group.
      await filed(page, a, `A second ${vp.name}`);
      await expect.poll(() => rendered(page).then((g) => g[0]?.refs.length), FIVE_SECONDS).toBe(2);
      // The inbox does not carry the tag: nothing is drawn for it.
      await filed(page, 'inbox', `Inbox nonmatch ${vp.name}`);
      // A matching task filed after it settles the order of the two adds, so a wrongly drawn inbox tile would be on screen by now.
      await filed(page, b, `B second ${vp.name}`);
      await expect.poll(() => rendered(page).then((g) => g[1]?.refs.length), FIVE_SECONDS).toBe(2);
      const shown = await rendered(page);
      expect(shown.map((g) => g.initiative)).toEqual([a, b, c]);
      // What is on screen is what the server's filtered rank-sorted read holds.
      expect(shown).toEqual(await authoritative(api, tag));
    });

    test('a task with its own tag in an initiative without it matches, and a different tag does not', async ({ page, playwright, baseURL }) => {
      await page.route('**/api/v1/stream', (route) => route.abort());
      const api = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'quickadd-offline' } });
      const tag = `e2e-qo-own-${vp.name}`;
      const slug = `e2e-qo-own-${vp.name}`;
      await post(api, '/api/v1/initiatives', { slug, title: slug });
      await post(api, '/api/v1/tasks', { initiative: slug, title: 'Own first', tags: [tag] });
      await page.goto(`/#/backlog?tag=${tag}`);
      await expect.poll(() => rendered(page).then((g) => g.length), FIVE_SECONDS).toBe(1);
      // The quick-add files a task with no tag: it lacks the chosen tag (own or inherited), so it stays out of the view.
      await filed(page, slug, `Untagged ${vp.name}`);
      const shown = await rendered(page);
      expect(shown).toEqual(await authoritative(api, tag));
      expect(shown[0]?.refs).toHaveLength(1);
    });

    // The server reads an initiative chip as a slug or a ULID in either letter case (SPEC 6.4), and so does the drawn create response.
    const aliases: [string, (slug: string, id: string) => string][] = [
      ['the slug in capitals', (slug) => slug.toUpperCase()],
      ['the slug in mixed case', (slug) => slug.charAt(0).toUpperCase() + slug.slice(1)],
      ['the ULID', (_slug, id) => id],
      ['the ULID in lower case', (_slug, id) => id.toLowerCase()],
    ];
    for (const [i, [name, alias]] of aliases.entries()) {
      test(`an initiative chip given as ${name} draws a matching task in its creation-order place and keeps others out`, async ({ page, playwright, baseURL }) => {
        await page.route('**/api/v1/stream', (route) => route.abort());
        const api = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'quickadd-offline' } });
        const tag = `e2e-qa-${i}-${vp.name}`;
        const [a, b, c] = ['a', 'b', 'c'].map((x) => `e2e-qa-${i}-${vp.name}-${x}`);
        // Made in the order a, b, c, all carrying the tag; the chips choose a (by its alias) and b, and only b has a task yet.
        const made: Record<string, string> = {};
        for (const slug of [a, b, c]) made[slug] = (await post<{ id: string }>(api, '/api/v1/initiatives', { slug, title: slug, tags: [tag] })).id;
        await post(api, '/api/v1/tasks', { initiative: b, title: 'B first' });
        const chips = `tag=${tag}&initiative=${encodeURIComponent(alias(a, made[a] ?? ''))}&initiative=${b}`;
        await page.goto(`/#/backlog?${chips}`);
        await expect.poll(() => rendered(page).then((g) => g.map((x) => x.initiative)), FIVE_SECONDS).toEqual([b]);
        await expect(page.getByTestId('live-indicator').first()).not.toHaveAttribute('data-state', 'live');

        // c is not chosen: its task stays out. a is chosen through the alias and matches by its initiative's tag: drawn before b.
        await filed(page, c, `C nonmatch ${vp.name}`);
        await filed(page, a, `A inherited ${vp.name}`);
        await expect.poll(() => rendered(page).then((g) => g.map((x) => x.initiative)), FIVE_SECONDS).toEqual([a, b]);
        const shown = await rendered(page);
        expect(shown.map((g) => g.refs.length)).toEqual([1, 1]);
        expect(shown).toEqual(await authoritative(api, chips));
      });
    }
  });
}
