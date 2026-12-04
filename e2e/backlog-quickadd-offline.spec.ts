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

    // Each quick-add with the stream down reads the initiatives before it draws its create response; when those reads land out of
    // order the responses are drawn out of order, and each tile still takes its stored rank's place (what `sort=rank` gives).
    const outOfOrder: { name: string; held: number[]; release: number[]; into: 'new' | 'existing' }[] = [
      { name: 'the first held until the second is drawn, opening a new group', held: [1], release: [1], into: 'new' },
      { name: 'the first two held and let go last first, in a group already drawn', held: [1, 2], release: [2, 1], into: 'existing' },
    ];
    for (const [i, { name, held, release, into }] of outOfOrder.entries()) {
      test(`quick-adds whose initiative reads land out of order are drawn in stored rank order: ${name}`, async ({ page, playwright, baseURL }) => {
        await page.route('**/api/v1/stream', (route) => route.abort());
        const api = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'quickadd-offline' } });
        const tag = `e2e-qr-${i}-${vp.name}`;
        // Made z first, so z's group comes before a's although a sorts first by name.
        const [z, a] = ['z', 'a'].map((x) => `e2e-qr-${i}-${vp.name}-${x}`);
        for (const slug of [z, a]) await post(api, '/api/v1/initiatives', { slug, title: slug, tags: [tag] });
        if (into === 'existing') await post(api, '/api/v1/tasks', { initiative: z, title: 'Z first' });
        await post(api, '/api/v1/tasks', { initiative: a, title: 'A first' });
        const chips = `tag=${tag}&initiative=${a}&initiative=${z}`;
        await page.goto(`/#/backlog?${chips}`);
        const initial = into === 'existing' ? [z, a] : [a];
        await expect.poll(() => rendered(page).then((g) => g.map((x) => x.initiative)), FIVE_SECONDS).toEqual(initial);
        await expect(page.getByTestId('live-indicator').first()).not.toHaveAttribute('data-state', 'live');

        // From here on the initiative reads are counted, and the ones in `held` wait until let go.
        const isCatalog = (url: URL) => url.pathname === '/api/v1/initiatives' && url.searchParams.get('status') === 'all';
        const waiting = new Map<number, PromiseWithResolvers<void>>();
        let reads = 0;
        await page.route(isCatalog, async (route) => {
          reads += 1;
          if (!held.includes(reads)) return route.continue();
          const done = Promise.withResolvers<void>();
          waiting.set(reads, done);
          await done.promise;
          await route.continue();
        });
        const titles = [1, 2, 3].map((n) => `Z quick ${n} ${vp.name}`);
        for (const title of titles) await filed(page, z, title);
        // Every create not held is drawn while the held ones still wait.
        await expect.poll(() => waiting.size, FIVE_SECONDS).toBe(held.length);
        const drawnEarly = titles.filter((_, n) => !held.includes(n + 1));
        for (const title of drawnEarly) await expect(page.getByTestId('backlog-tile').filter({ hasText: title })).toHaveCount(1, FIVE_SECONDS);
        for (const n of release) waiting.get(n)?.resolve();
        for (const title of titles) await expect(page.getByTestId('backlog-tile').filter({ hasText: title })).toHaveCount(1, FIVE_SECONDS);

        const shown = await rendered(page);
        expect(shown.map((g) => g.initiative)).toEqual([z, a]);
        expect(shown[0]?.refs).toHaveLength(into === 'existing' ? 4 : 3);
        expect(shown).toEqual(await authoritative(api, chips));
      });
    }

    // A move that is refused after Quick-adds were drawn puts back the moved group's prior order only: the creates stay (they are
    // committed), each where its stored rank and the filter put it, and the page ends as the filtered rank-sorted read says.
    const refused: { name: string; status: number; button: 'To bottom' | 'To top'; first: 'a' | 'c' }[] = [
      { name: 'To bottom of the first tile, refused with a conflict', status: 409, button: 'To bottom', first: 'a' },
      { name: 'To top of the last tile, failing on the server', status: 500, button: 'To top', first: 'c' },
    ];
    for (const [i, { name, status, button, first }] of refused.entries()) {
      test(`a refused move keeps the quick-adds drawn while it was out, in the moved group and in a newly visible one: ${name}`, async ({ page, playwright, baseURL }) => {
        await page.route('**/api/v1/stream', (route) => route.abort());
        const api = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'quickadd-offline' } });
        const tag = `e2e-qm-${i}-${vp.name}`;
        const [z, n] = ['z', 'n'].map((x) => `e2e-qm-${i}-${vp.name}-${x}`);
        // z is made first, so its group is drawn first; n has no task, so its group opens with the quick-add.
        for (const slug of [z, n]) await post(api, '/api/v1/initiatives', { slug, title: slug, tags: [tag] });
        const seeded: Record<string, string> = {};
        for (const key of ['a', 'b', 'c']) seeded[key] = (await post<{ ref: string }>(api, '/api/v1/tasks', { initiative: z, title: `Z ${key} ${vp.name}` })).ref;
        await page.goto(`/#/backlog?tag=${tag}`);
        await expect.poll(() => rendered(page).then((g) => g.flatMap((x) => x.refs)), FIVE_SECONDS).toEqual([seeded.a, seeded.b, seeded.c]);
        await expect(page.getByTestId('live-indicator').first()).not.toHaveAttribute('data-state', 'live');

        // The move's answer is held while two quick-adds are filed and drawn.
        const answer = Promise.withResolvers<void>();
        const reached = Promise.withResolvers<void>();
        await page.route('**/move', async (route) => {
          reached.resolve();
          await answer.promise;
          await route.fulfill({ status, contentType: 'application/problem+json', body: JSON.stringify({ title: 'refused', status }) });
        });
        const tile = page.locator(`[data-testid=backlog-tile][data-ref="${seeded[first]}"]`);
        await tile.getByRole('button', { name: button }).click();
        await reached.promise;
        const moved = first === 'a' ? [seeded.b, seeded.c, seeded.a] : [seeded.c, seeded.a, seeded.b];
        await expect.poll(() => rendered(page).then((g) => g[0]?.refs), FIVE_SECONDS).toEqual(moved);
        await filed(page, z, `Z during ${vp.name}`);
        await filed(page, n, `N during ${vp.name}`);
        await expect.poll(() => rendered(page).then((g) => g.map((x) => x.refs.length)), FIVE_SECONDS).toEqual([4, 1]);
        answer.resolve();

        // The moved group is back in its prior order with the create at its end; the create that opened a group is still there.
        const expected = await authoritative(api, tag);
        expect(expected.map((g) => g.refs.length)).toEqual([4, 1]);
        await expect.poll(() => rendered(page), FIVE_SECONDS).toEqual(expected);
        expect((await rendered(page))[0]?.refs.slice(0, 3)).toEqual([seeded.a, seeded.b, seeded.c]);
      });
    }

    // Two moves of one group out at once, then answered: each refused one is dropped and the page is drawn again from the order the
    // server holds with the moves still out applied, so a second rollback never puts back a list that still holds the first refused
    // move. Creates drawn meanwhile in the moved group and in an older initiative that had no tile stay where their stored rank and
    // the filter put them, and the page ends as the filtered rank-sorted read says.
    const overlapping: { name: string; order: [number, number]; outcome: ['refuse' | 'pass', 'refuse' | 'pass'] }[] = [
      { name: 'both refused, the first answered first', order: [0, 1], outcome: ['refuse', 'refuse'] },
      { name: 'both refused, the second answered first', order: [1, 0], outcome: ['refuse', 'refuse'] },
      { name: 'the first refused, the second going through', order: [0, 1], outcome: ['refuse', 'pass'] },
    ];
    for (const [i, { name, order, outcome }] of overlapping.entries()) {
      test(`two overlapping moves of one group settle to the filtered rank-sorted read with the quick-adds kept: ${name}`, async ({ page, playwright, baseURL }) => {
        await page.route('**/api/v1/stream', (route) => route.abort());
        const api = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'quickadd-offline' } });
        const tag = `e2e-qo-${i}-${vp.name}`;
        // o is made first and has no task, so the quick-add into it opens a group drawn before z's.
        const [o, z] = ['o', 'z'].map((x) => `e2e-qo-${i}-${vp.name}-${x}`);
        for (const slug of [o, z]) await post(api, '/api/v1/initiatives', { slug, title: slug, tags: [tag] });
        const seeded: Record<string, string> = {};
        for (const key of ['a', 'b', 'c']) seeded[key] = (await post<{ ref: string }>(api, '/api/v1/tasks', { initiative: z, title: `Z ${key} ${vp.name}` })).ref;
        await page.goto(`/#/backlog?tag=${tag}`);
        await expect.poll(() => rendered(page).then((g) => g.flatMap((x) => x.refs)), FIVE_SECONDS).toEqual([seeded.a, seeded.b, seeded.c]);
        await expect(page.getByTestId('live-indicator').first()).not.toHaveAttribute('data-state', 'live');

        // Every move is held until let go, then refused with a conflict or passed on to the server.
        const held: { let: (how: 'refuse' | 'pass') => void }[] = [];
        const settled: Promise<void>[] = [];
        await page.route('**/move', async (route) => {
          const go = Promise.withResolvers<'refuse' | 'pass'>();
          const done = Promise.withResolvers<void>();
          held.push({ let: go.resolve });
          settled.push(done.promise);
          const how = await go.promise;
          // A passed move is fetched before it is answered, so the server has committed it before the read below compares.
          if (how === 'pass') await route.fulfill({ response: await route.fetch() });
          else await route.fulfill({ status: 409, contentType: 'application/problem+json', body: JSON.stringify({ title: 'refused', status: 409 }) });
          done.resolve();
        });
        const tile = (key: string) => page.locator(`[data-testid=backlog-tile][data-ref="${seeded[key]}"]`);
        await tile('a').getByRole('button', { name: 'To bottom' }).click();
        await expect.poll(() => held.length, FIVE_SECONDS).toBe(1);
        await expect.poll(() => rendered(page).then((g) => g[0]?.refs), FIVE_SECONDS).toEqual([seeded.b, seeded.c, seeded.a]);
        await tile('c').getByRole('button', { name: 'To top' }).click();
        await expect.poll(() => held.length, FIVE_SECONDS).toBe(2);
        await expect.poll(() => rendered(page).then((g) => g[0]?.refs), FIVE_SECONDS).toEqual([seeded.c, seeded.b, seeded.a]);
        await filed(page, z, `Z during 1 ${vp.name}`);
        await filed(page, o, `O during ${vp.name}`);
        await filed(page, z, `Z during 2 ${vp.name}`);
        await expect.poll(() => rendered(page).then((g) => g.map((x) => [x.initiative, x.refs.length])), FIVE_SECONDS).toEqual([
          [o, 1],
          [z, 5],
        ]);

        for (const n of order) {
          held[n]!.let(outcome[n]!);
          await settled[n];
        }
        const expected = await authoritative(api, tag);
        expect(expected.map((g) => [g.initiative, g.refs.length])).toEqual([
          [o, 1],
          [z, 5],
        ]);
        const seededOrder = outcome[1] === 'pass' ? [seeded.c, seeded.a, seeded.b] : [seeded.a, seeded.b, seeded.c];
        expect(expected[1]?.refs.slice(0, 3)).toEqual(seededOrder);
        await expect.poll(() => rendered(page), FIVE_SECONDS).toEqual(expected);
      });
    }

    // Moves that went through, answered in another order than the server committed them (each held until committed, then held
    // again until answered), beside Quick-adds into the moved group and into an older initiative that had no tile. Whatever the
    // order of the answers, and whether a move out beside them is refused, the page ends as the filtered rank-sorted read says: an
    // answer never puts back the order of a commit the server has already overtaken.
    type Step = ['commit' | 'deliver' | 'refuse', number];
    const reordered: { name: string; moves: [string, 'To top' | 'To bottom'][]; steps: Step[]; seeded: string[] }[] = [
      {
        name: 'one tile to the bottom then the top, answered top first, beside a refused move of another tile',
        moves: [['c', 'To top'], ['a', 'To bottom'], ['a', 'To top']],
        steps: [['commit', 1], ['commit', 2], ['deliver', 2], ['deliver', 1], ['refuse', 0]],
        seeded: ['a', 'b', 'c'],
      },
      {
        name: 'one tile to the bottom then the top, answered top first, nothing refused',
        moves: [['a', 'To bottom'], ['a', 'To top']],
        steps: [['commit', 0], ['commit', 1], ['deliver', 1], ['deliver', 0]],
        seeded: ['a', 'b', 'c'],
      },
      {
        name: 'two tiles to the top, answered in reverse, nothing refused',
        moves: [['c', 'To top'], ['b', 'To top']],
        steps: [['commit', 0], ['commit', 1], ['deliver', 1], ['deliver', 0]],
        seeded: ['b', 'c', 'a'],
      },
      {
        name: 'two tiles to the top committed in reverse, the middle move refused before the first is answered',
        moves: [['c', 'To top'], ['b', 'To top'], ['a', 'To top']],
        steps: [['commit', 0], ['commit', 2], ['deliver', 2], ['refuse', 1], ['deliver', 0]],
        seeded: ['a', 'c', 'b'],
      },
    ];
    for (const [i, { name, moves, steps, seeded: settledOrder }] of reordered.entries()) {
      test(`moves answered out of commit order settle to the filtered rank-sorted read with the quick-adds kept: ${name}`, async ({ page, playwright, baseURL }) => {
        await page.route('**/api/v1/stream', (route) => route.abort());
        const api = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'quickadd-offline' } });
        const tag = `e2e-qx-${i}-${vp.name}`;
        // o is made first and has no task, so the quick-add into it opens a group drawn before z's.
        const [o, z] = ['o', 'z'].map((x) => `e2e-qx-${i}-${vp.name}-${x}`);
        for (const slug of [o, z]) await post(api, '/api/v1/initiatives', { slug, title: slug, tags: [tag] });
        const seeded: Record<string, string> = {};
        for (const key of ['a', 'b', 'c']) seeded[key] = (await post<{ ref: string }>(api, '/api/v1/tasks', { initiative: z, title: `Z ${key} ${vp.name}` })).ref;
        await page.goto(`/#/backlog?tag=${tag}`);
        await expect.poll(() => rendered(page).then((g) => g.flatMap((x) => x.refs)), FIVE_SECONDS).toEqual([seeded.a, seeded.b, seeded.c]);
        await expect(page.getByTestId('live-indicator').first()).not.toHaveAttribute('data-state', 'live');

        // Each move is held until told to commit (passed on to the server) or be refused, and a committed one again until answered.
        const gates: { act: (how: 'commit' | 'refuse') => void; committed: Promise<void>; deliver: () => void; done: Promise<void> }[] = [];
        await page.route('**/move', async (route) => {
          const how = Promise.withResolvers<'commit' | 'refuse'>();
          const committed = Promise.withResolvers<void>();
          const deliver = Promise.withResolvers<void>();
          const done = Promise.withResolvers<void>();
          gates.push({ act: how.resolve, committed: committed.promise, deliver: deliver.resolve, done: done.promise });
          if ((await how.promise) === 'refuse') {
            await route.fulfill({ status: 409, contentType: 'application/problem+json', body: JSON.stringify({ title: 'refused', status: 409 }) });
          } else {
            const response = await route.fetch();
            expect(response.status()).toBe(200);
            committed.resolve();
            await deliver.promise;
            await route.fulfill({ response });
          }
          done.resolve();
        });
        for (const [n, [key, button]] of moves.entries()) {
          await page.locator(`[data-testid=backlog-tile][data-ref="${seeded[key]}"]`).getByRole('button', { name: button }).click();
          await expect.poll(() => gates.length, FIVE_SECONDS).toBe(n + 1);
        }
        await filed(page, z, `Z during 1 ${vp.name}`);
        await filed(page, o, `O during ${vp.name}`);
        await filed(page, z, `Z during 2 ${vp.name}`);
        await expect.poll(() => rendered(page).then((g) => g.map((x) => [x.initiative, x.refs.length])), FIVE_SECONDS).toEqual([
          [o, 1],
          [z, 5],
        ]);

        for (const [what, n] of steps) {
          const gate = gates[n]!;
          if (what === 'commit') {
            gate.act('commit');
            await gate.committed;
          } else if (what === 'deliver') {
            gate.deliver();
            await gate.done;
          } else {
            gate.act('refuse');
            await gate.done;
          }
        }
        const expected = await authoritative(api, tag);
        expect(expected.map((g) => [g.initiative, g.refs.length])).toEqual([
          [o, 1],
          [z, 5],
        ]);
        expect(expected[1]?.refs.filter((ref) => Object.values(seeded).includes(ref))).toEqual(settledOrder.map((key) => seeded[key]));
        await expect.poll(() => rendered(page), FIVE_SECONDS).toEqual(expected);
      });
    }

    // A move changes the ranks of other tasks, not only its own: after a move that renumbers the group, the ranks the page holds
    // for the tasks that did not move are the old ones, and the create's rank (seq * 1024 or the group's top + 1024, on the new scale)
    // must not be compared with them. The page draws the create where the filtered rank-sorted read puts it, and the tile order
    // equals that read.
    const renumbering: { name: string; press: 'Move down' | 'To top' | 'To bottom'; renumbers: boolean; extraGroup: boolean }[] = [
      { name: 'a Move down that renumbers the group, then a create in it', press: 'Move down', renumbers: true, extraGroup: false },
      { name: 'a Move down that renumbers the group, then creates in it and in a second initiative', press: 'Move down', renumbers: true, extraGroup: true },
      { name: 'a To top that does not renumber, then a create in the group', press: 'To top', renumbers: false, extraGroup: false },
      { name: 'a To bottom that does not renumber, then creates in the group and in a second initiative', press: 'To bottom', renumbers: false, extraGroup: true },
    ];
    for (const [i, { name, press, renumbers, extraGroup }] of renumbering.entries()) {
      test(`the rendered refs equal the filtered rank-sorted read after a successful move and a create: ${name}`, async ({ page, playwright, baseURL }) => {
        await page.route('**/api/v1/stream', (route) => route.abort());
        const api = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'quickadd-offline' } });
        const tag = `e2e-qs-${i}-${vp.name}`;
        const [g, h] = ['g', 'h'].map((x) => `e2e-qs-${i}-${vp.name}-${x}`);
        for (const slug of [g, h]) await post(api, '/api/v1/initiatives', { slug, title: slug, tags: [tag] });
        const make = async (title: string, slug = g) => (await post<{ ref: string }>(api, '/api/v1/tasks', { initiative: slug, title })).ref;
        const move = async (ref: string, body: object) => {
          const response = await api.post(`/api/v1/tasks/${ref}/move`, { data: body });
          expect(response.status(), await response.text()).toBe(200);
        };
        const order = async () => (await authoritative(api, `tag=${tag}&initiative=${g}`)).flatMap((x) => x.refs);
        const [a, b, c] = [await make('R a'), await make('R b'), await make('R c')];
        // Push the group's ranks high: every bottom move ranks the task 1024 past the top.
        for (let n = 0; n < 20; n++) await move([a, b, c][n % 3]!, { bottom: true });
        const [x, y] = await order();
        // Squeeze ten tasks between the first two: each lands halfway, so the gap after the first is down to 1 and the next move
        // that needs room there renumbers the group.
        const squeezed: string[] = [];
        for (let n = 0; n < 10; n++) {
          const ref = await make(`R squeeze ${n}`);
          await move(ref, { before: n === 0 ? y! : squeezed[n - 1]! });
          squeezed.push(ref);
        }
        await page.goto(`/#/backlog?tag=${tag}`);
        const before = await order();
        await expect.poll(() => rendered(page).then((groups) => groups.flatMap((q) => q.refs)), FIVE_SECONDS).toEqual(before);
        await expect(page.getByTestId('live-indicator').first()).not.toHaveAttribute('data-state', 'live');
        const moved = press === 'To top' || press === 'To bottom' ? before[press === 'To top' ? before.length - 1 : 0]! : x!;
        const ranksBefore = await api.get(`/api/v1/tasks?status=open&sort=rank&limit=1000&tag=${tag}&initiative=${g}`).then((r) => r.json());
        const answered = page.waitForResponse((r) => r.url().includes('/move') && r.request().method() === 'POST');
        await page.locator(`[data-testid=backlog-tile][data-ref="${moved}"]`).getByRole('button', { name: press }).click();
        const answer = await answered;
        expect(answer.status()).toBe(200);
        // The move did what the case says: a renumber moves the ranks of tasks that were not moved.
        const ranksAfter = await api.get(`/api/v1/tasks?status=open&sort=rank&limit=1000&tag=${tag}&initiative=${g}`).then((r) => r.json());
        const rankOf = (list: { items: { ref: string; backlog_rank: number }[] }, ref: string) => list.items.find((t) => t.ref === ref)?.backlog_rank;
        const others = before.filter((ref) => ref !== moved);
        expect(others.some((ref) => rankOf(ranksAfter, ref) !== rankOf(ranksBefore, ref))).toBe(renumbers);

        await filed(page, g, `R created 1 ${vp.name}`);
        if (extraGroup) await filed(page, h, `R created in h ${vp.name}`);
        await filed(page, g, `R created 2 ${vp.name}`);
        const shown = (await rendered(page)).flatMap((q) => q.refs);
        const expected = await authoritative(api, `tag=${tag}`);
        await expect.poll(() => rendered(page), FIVE_SECONDS).toEqual(expected);
        expect(expected.find((q) => q.initiative === g)?.refs).toHaveLength(before.length + 2);
        expect(shown.length).toBeGreaterThan(before.length);
      });
    }
  });
}
