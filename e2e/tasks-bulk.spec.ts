import { expect, type APIRequestContext, type Locator, type Page, type Route } from '@playwright/test';
import { test } from './fixtures';
import { actorApi, created } from './now';
import { layoutViewports, phone } from './viewports';

// The Tasks list acts on a selection (PRD R7, SPEC 11): a checkbox on the Needs attention cards and on the table's rows (cards
// below 768 px), one select-all above the section, the bulk bar with Close (n), Mark done (n), Reopen (n), Add tag (n) and
// Remove tag (n), and a confirm for each that lists the rows it changes and the rows it skips. Each test makes its own
// initiative and scopes the list to it with the initiative filter, so the board the other specs share is left alone.
const FIVE_SECONDS = { timeout: 5000 };

interface Task {
  ref: string;
  title: string;
}

async function initiative(api: APIRequestContext, slug: string): Promise<void> {
  await created(api, '/api/v1/initiatives', { slug, title: `Bulk ${slug}` });
}

async function open(api: APIRequestContext, slug: string, title: string): Promise<Task> {
  return { ref: (await created(api, '/api/v1/tasks', { initiative: slug, title })).ref, title };
}

async function post(api: APIRequestContext, path: string, data: object = {}): Promise<void> {
  const response = await api.post(path, { data });
  expect(response.status(), `${path} ${await response.text()}`).toBe(200);
}

async function done(api: APIRequestContext, slug: string, title: string): Promise<Task> {
  const task = await open(api, slug, title);
  await post(api, `/api/v1/tasks/${task.ref}/done`);
  return task;
}

async function closed(api: APIRequestContext, slug: string, title: string): Promise<Task> {
  const task = await open(api, slug, title);
  await post(api, `/api/v1/tasks/${task.ref}/close`, { resolution: 'completed' });
  return task;
}

async function lease(holder: APIRequestContext, task: Task, intent: string): Promise<string> {
  return ((await created(holder, '/api/v1/leases', { task: task.ref, intent })) as unknown as { lease: { ref: string } }).lease.ref;
}

async function detail(api: APIRequestContext, ref: string) {
  return (await (await api.get(`/api/v1/tasks/${ref}`)).json()) as { status: string; resolution?: string; live_leases: { ref: string }[] };
}

async function ownTags(api: APIRequestContext, ref: string): Promise<string[]> {
  const page = (await (await api.get(`/api/v1/tasks?status=all&ref=${ref}`)).json()) as { items: { tag_marks: { tag: string; source: string }[] }[] };
  return page.items[0].tag_marks.filter((m) => m.source === 'task').map((m) => m.tag);
}

const box = (page: Page, task: Task) => page.getByRole('checkbox', { name: `Select ${task.ref} ${task.title}`, exact: true });
const bar = (page: Page, label: string) => page.getByTestId('bulk-bar').getByRole('button', { name: label, exact: true });
const toast = (page: Page) => page.getByTestId('toast');

/** The list scoped to one initiative, `all` statuses when a closed row is wanted. */
async function openList(page: Page, slug: string, rows: number, status = 'not_closed') {
  await page.goto(`/#/tasks?initiative=${slug}&status=${status}`);
  await expect(page.getByTestId('select-all')).toBeVisible(FIVE_SECONDS);
  await expect(page.locator('[data-testid="task-row"], [data-testid="needs-row"]')).toHaveCount(rows, FIVE_SECONDS);
}

async function select(page: Page, ...tasks: Task[]) {
  for (const task of tasks) await box(page, task).check();
  await expect(page.getByTestId('bulk-count')).toHaveText(`${tasks.length} selected`);
}

for (const vp of layoutViewports) {
  test.describe(`${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size, hasTouch: vp.name === 'phone' });

    test('a bulk close as dropped of an open row with another actor\'s lease and a done row shows the lease line and ends the lease', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-tb-${vp.name}-close`;
      const api = await actorApi(playwright, baseURL, 'tb-closer');
      const holder = await actorApi(playwright, baseURL, 'tb-holder');
      await initiative(api, slug);
      const leased = await open(api, slug, 'Held by another');
      const finished = await done(api, slug, 'Finished already');
      const live = await lease(holder, leased, 'long refactor');
      await openList(page, slug, 2);
      await select(page, leased, finished);
      await bar(page, 'Close (2)').click();
      const dialog = page.getByRole('dialog', { name: 'Close 2 tasks' });
      await expect(dialog.getByTestId('bulk-confirm-row')).toHaveCount(2);
      await expect(dialog.getByTestId('bulk-lease-line')).toHaveText([`ends lease ${live} of tb-holder: long refactor`]);
      await expect(dialog.locator(`[data-ref="${leased.ref}"] [data-testid="bulk-lease-line"]`)).toHaveCount(1);
      await dialog.getByRole('combobox', { name: 'Resolution' }).selectOption('dropped');
      await dialog.getByRole('button', { name: 'Close 2', exact: true }).click();
      await expect(toast(page)).toHaveText('Closed 2', FIVE_SECONDS);
      for (const task of [leased, finished]) expect(await detail(api, task.ref)).toMatchObject({ status: 'closed', resolution: 'dropped' });
      expect((await (await api.get(`/api/v1/leases/${live}`)).json()) as { state: string }).toMatchObject({ state: 'ended' });
      await expect(page.getByTestId('bulk-bar')).toBeHidden(FIVE_SECONDS);
      await api.dispose();
      await holder.dispose();
    });

    test('Mark done over three open rows skips the one that holds a live lease and leaves it ticked with the holder', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-tb-${vp.name}-done`;
      const api = await actorApi(playwright, baseURL, 'tb-doner');
      const holder = await actorApi(playwright, baseURL, 'tb-holder');
      await initiative(api, slug);
      const free = [await open(api, slug, 'Free one'), await open(api, slug, 'Free two')];
      const leased = await open(api, slug, 'Leased one');
      const live = await lease(holder, leased, 'in progress');
      await openList(page, slug, 3);
      await page.getByTestId('select-all').check();
      await expect(page.getByTestId('bulk-count')).toHaveText('3 selected');
      await expect(bar(page, 'Mark done (2)')).toBeEnabled();
      await bar(page, 'Mark done (2)').click();
      const dialog = page.getByRole('dialog', { name: 'Mark 3 tasks done' });
      await expect(dialog.getByTestId('bulk-confirm-row')).toHaveCount(2);
      await expect(dialog.getByTestId('bulk-confirm-skip')).toHaveText([`${leased.ref} ${leased.title}: held by tb-holder (${live})`]);
      await dialog.getByRole('button', { name: 'Mark done 2', exact: true }).click();
      await expect(toast(page)).toHaveText('Marked done 2, 1 skipped', FIVE_SECONDS);
      for (const task of free) expect((await detail(api, task.ref)).status).toBe('done');
      expect((await detail(api, leased.ref)).status).toBe('open');
      await expect(box(page, leased)).toBeChecked();
      await expect(page.getByTestId('bulk-row-error')).toHaveText(`held by tb-holder (${live})`);
      await expect(page.getByTestId('bulk-count')).toHaveText('1 selected');
      await api.dispose();
      await holder.dispose();
    });

    test('Reopen of a done and a closed row opens both', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-tb-${vp.name}-reopen`;
      const api = await actorApi(playwright, baseURL, 'tb-reopener');
      await initiative(api, slug);
      const finished = await done(api, slug, 'Done one');
      const gone = await closed(api, slug, 'Closed one');
      await openList(page, slug, 2, 'all');
      await select(page, finished, gone);
      await expect(bar(page, 'Reopen (2)')).toBeEnabled();
      await bar(page, 'Reopen (2)').click();
      const dialog = page.getByRole('dialog', { name: 'Reopen 2 tasks?' });
      await expect(dialog.getByTestId('bulk-confirm-row')).toHaveCount(2);
      await dialog.getByRole('button', { name: 'Reopen 2', exact: true }).click();
      await expect(toast(page)).toHaveText('Reopened 2', FIVE_SECONDS);
      for (const task of [finished, gone]) expect((await detail(api, task.ref)).status).toBe('open');
      await api.dispose();
    });

    test('Add tag to three rows where one has it already sends two requests and skips that one', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-tb-${vp.name}-add`;
      const api = await actorApi(playwright, baseURL, 'tb-tagger');
      await initiative(api, slug);
      const tasks = [await open(api, slug, 'Tag one'), await open(api, slug, 'Tag two'), await open(api, slug, 'Tag three')];
      expect((await api.put(`/api/v1/tasks/${tasks[1].ref}/tags/urgent`)).status()).toBe(200);
      const sent: string[] = [];
      await page.route('**/api/v1/tasks/*/tags/*', async (route) => {
        sent.push(`${route.request().method()} ${new URL(route.request().url()).pathname.split('/').slice(-3).join('/')}`);
        await route.continue();
      });
      await openList(page, slug, 3);
      await page.getByTestId('select-all').check();
      await expect(bar(page, 'Add tag (3)')).toBeEnabled();
      await bar(page, 'Add tag (3)').click();
      const dialog = page.getByRole('dialog', { name: 'Add a tag to 3 tasks' });
      await dialog.getByRole('combobox', { name: 'Tag' }).fill(' Urgent ');
      await expect(dialog.getByTestId('bulk-confirm-row')).toHaveCount(2);
      await expect(dialog.getByTestId('bulk-confirm-skip')).toHaveText([`${tasks[1].ref} ${tasks[1].title}: already has tag urgent`]);
      await dialog.getByRole('button', { name: 'Add tag 2', exact: true }).click();
      await expect(toast(page)).toHaveText('Tagged 2, 1 skipped', FIVE_SECONDS);
      expect(sent).toEqual([`PUT ${tasks[0].ref}/tags/urgent`, `PUT ${tasks[2].ref}/tags/urgent`]);
      for (const task of tasks) expect(await ownTags(api, task.ref)).toEqual(['urgent']);
      await expect(box(page, tasks[1])).toBeChecked();
      await expect(page.getByTestId('bulk-row-error')).toHaveText('already has tag urgent');
      await api.dispose();
    });

    test('Remove tag offers the own tags of the ticked rows and removes the chosen one from the rows that carry it', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-tb-${vp.name}-remove`;
      const api = await actorApi(playwright, baseURL, 'tb-untagger');
      await initiative(api, slug);
      const tasks = [await open(api, slug, 'Old one'), await open(api, slug, 'Old two'), await open(api, slug, 'Keep one')];
      for (const task of tasks.slice(0, 2)) expect((await api.put(`/api/v1/tasks/${task.ref}/tags/old`)).status()).toBe(200);
      expect((await api.put(`/api/v1/tasks/${tasks[2].ref}/tags/keep`)).status()).toBe(200);
      await openList(page, slug, 3);
      await page.getByTestId('select-all').check();
      await expect(bar(page, 'Remove tag (3)')).toBeEnabled();
      await bar(page, 'Remove tag (3)').click();
      const dialog = page.getByRole('dialog', { name: 'Remove a tag from 3 tasks' });
      await expect(dialog.locator('datalist option')).toHaveCount(2);
      await expect(dialog.locator('datalist option[value="old"]')).toHaveCount(1);
      await expect(dialog.locator('datalist option[value="keep"]')).toHaveCount(1);
      await dialog.getByRole('combobox', { name: 'Tag' }).fill('old');
      await expect(dialog.getByTestId('bulk-confirm-row')).toHaveCount(2);
      await expect(dialog.getByTestId('bulk-confirm-skip')).toHaveText([`${tasks[2].ref} ${tasks[2].title}: no own tag old`]);
      await dialog.getByRole('button', { name: 'Remove tag 2', exact: true }).click();
      await expect(toast(page)).toHaveText('Untagged 2, 1 skipped', FIVE_SECONDS);
      expect(await ownTags(api, tasks[0].ref)).toEqual([]);
      expect(await ownTags(api, tasks[1].ref)).toEqual([]);
      expect(await ownTags(api, tasks[2].ref)).toEqual(['keep']);
      await api.dispose();
    });

    test('a three-row close sends exactly 3 requests in visible order, each after the previous answered, and never sends the refused one again', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-tb-${vp.name}-order`;
      const api = await actorApi(playwright, baseURL, 'tb-orderer');
      await initiative(api, slug);
      const tasks = [await open(api, slug, 'First row'), await open(api, slug, 'Second row'), await open(api, slug, 'Third row')];
      const seen: string[] = [];
      let inFlight = 0;
      let overlapped = false;
      await page.route('**/api/v1/tasks/*/close', async (route) => {
        const ref = new URL(route.request().url()).pathname.split('/').slice(-2)[0];
        seen.push(ref);
        overlapped ||= inFlight > 0;
        inFlight++;
        try {
          if (ref === tasks[1].ref) {
            await route.fulfill({
              status: 409,
              contentType: 'application/problem+json',
              body: JSON.stringify({ type: 'about:blank', title: 'Conflict', status: 409, detail: 'closed elsewhere', next: 'Read what exists, or choose another name.' }),
            });
          } else {
            await route.fulfill({ response: await route.fetch() });
          }
        } finally {
          inFlight--;
        }
      });
      await openList(page, slug, 3);
      const shown = await page.getByTestId('task-row').evaluateAll((rows) => rows.map((row) => row.getAttribute('data-ref')));
      expect(shown).toEqual(tasks.map((t) => t.ref));
      await page.getByTestId('select-all').check();
      await bar(page, 'Close (3)').click();
      await page.getByRole('dialog', { name: 'Close 3 tasks' }).getByRole('button', { name: 'Close 3', exact: true }).click();
      await expect(toast(page)).toHaveText(`Closed 2, 1 failed: ${tasks[1].ref} closed elsewhere`, FIVE_SECONDS);
      expect(seen).toEqual(tasks.map((t) => t.ref));
      expect(overlapped, 'a request was sent before the previous one was answered').toBe(false);
      await expect(box(page, tasks[1])).toBeChecked();
      await expect(page.getByTestId('bulk-row-error')).toHaveText('closed elsewhere');
      await expect(page.getByTestId('bulk-count')).toHaveText('1 selected');
      expect(await detail(api, tasks[0].ref)).toMatchObject({ status: 'closed' });
      expect((await detail(api, tasks[1].ref)).status).toBe('open');
      expect(await detail(api, tasks[2].ref)).toMatchObject({ status: 'closed' });
      await api.dispose();
    });

    test('a tag the grammar refuses sends nothing: the confirm shows the message, stays open and the rows stay ticked', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-tb-${vp.name}-badtag`;
      const api = await actorApi(playwright, baseURL, 'tb-badtagger');
      await initiative(api, slug);
      const tasks = [await open(api, slug, 'Plain one'), await open(api, slug, 'Plain two')];
      const sent: string[] = [];
      await page.route('**/api/v1/tasks/*/tags/*', async (route) => {
        sent.push(`${route.request().method()} ${new URL(route.request().url()).pathname}`);
        await route.continue();
      });
      await openList(page, slug, 2);
      await page.getByTestId('select-all').check();
      await bar(page, 'Add tag (2)').click();
      const dialog = page.getByRole('dialog', { name: 'Add a tag to 2 tasks' });
      const message = 'A tag is lowercase letters, digits and . _ : -, starts with a letter or digit and has at most 40 characters.';
      await dialog.getByRole('combobox', { name: 'Tag' }).fill('not a tag!');
      await expect(dialog.getByTestId('bulk-tag-error')).toHaveText(message);
      await expect(dialog.getByTestId('bulk-confirm-row')).toHaveCount(0);
      await dialog.getByRole('button', { name: /^Add tag/ }).click();
      await expect(dialog.getByTestId('bulk-tag-error')).toHaveText(message);
      await expect(dialog).toBeVisible();
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(dialog).toBeHidden();
      expect(sent, 'a refused tag must send no request').toEqual([]);
      for (const task of tasks) {
        await expect(box(page, task)).toBeChecked();
        expect(await ownTags(api, task.ref)).toEqual([]);
      }
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
      await api.dispose();
    });

    test('Reopen of a closed task in a closed initiative fails with the server\'s message and stays ticked, while the closed task beside it opens', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-tb-${vp.name}-shut`;
      const other = `e2e-tb-${vp.name}-shut-open`;
      const api = await actorApi(playwright, baseURL, 'tb-shutter');
      await initiative(api, slug);
      await initiative(api, other);
      const shut = await closed(api, slug, 'Closed under a closed initiative');
      const fine = await closed(api, other, 'Closed under an open initiative');
      await post(api, `/api/v1/initiatives/${slug}/close`);
      await page.goto(`/#/tasks?initiative=${slug}&initiative=${other}&status=all`);
      await expect(page.getByTestId('select-all')).toBeVisible(FIVE_SECONDS);
      await expect(page.locator('[data-testid="task-row"], [data-testid="needs-row"]')).toHaveCount(2, FIVE_SECONDS);
      await select(page, shut, fine);
      await bar(page, 'Reopen (2)').click();
      const dialog = page.getByRole('dialog', { name: 'Reopen 2 tasks?' });
      await dialog.getByRole('button', { name: 'Reopen 2', exact: true }).click();
      await expect(toast(page)).toHaveText(`Reopened 1, 1 failed: ${shut.ref} the initiative ${slug} is closed`, FIVE_SECONDS);
      expect((await detail(api, fine.ref)).status).toBe('open');
      expect((await detail(api, shut.ref)).status).toBe('closed');
      await expect(box(page, shut)).toBeChecked();
      await expect(page.getByTestId('bulk-row-error')).toHaveText(`the initiative ${slug} is closed`);
      await expect(page.getByTestId('bulk-count')).toHaveText('1 selected');
      await api.dispose();
    });

    test('Mark done of a row whose lease another actor started after the confirm opened fails, stays ticked and leaves the task open', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-tb-${vp.name}-late`;
      const api = await actorApi(playwright, baseURL, 'tb-late-doner');
      const holder = await actorApi(playwright, baseURL, 'tb-late-holder');
      await initiative(api, slug);
      const free = await open(api, slug, 'Stays free');
      const late = await open(api, slug, 'Leased late');
      await openList(page, slug, 2);
      await page.getByTestId('select-all').check();
      await bar(page, 'Mark done (2)').click();
      const dialog = page.getByRole('dialog', { name: 'Mark 2 tasks done' });
      await expect(dialog.getByTestId('bulk-confirm-row')).toHaveCount(2);
      await expect(dialog.getByTestId('bulk-confirm-skip')).toHaveCount(0);
      const live = await lease(holder, late, 'started after the confirm');
      await dialog.getByRole('button', { name: 'Mark done 2', exact: true }).click();
      await expect(toast(page)).toContainText('Marked done 1, 1 failed', FIVE_SECONDS);
      await expect(toast(page)).toContainText(late.ref);
      expect((await detail(api, free.ref)).status).toBe('done');
      const after = await detail(api, late.ref);
      expect(after.status, 'Mark done never forces').toBe('open');
      expect(after.live_leases.map((l) => l.ref)).toEqual([live]);
      await expect(box(page, late)).toBeChecked();
      await expect(page.getByTestId('bulk-row-error')).toContainText('tb-late-holder');
      await expect(page.getByTestId('bulk-count')).toHaveText('1 selected');
      await api.dispose();
      await holder.dispose();
    });

    test('a shift range runs from a Needs attention card into the table and, once the table is sorted, follows the sorted order', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-tb-${vp.name}-range`;
      const api = await actorApi(playwright, baseURL, 'tb-ranger');
      await initiative(api, slug);
      const made = [await done(api, slug, 'Card one'), await done(api, slug, 'Card two')];
      const zulu = await open(api, slug, 'Zulu row');
      const alpha = await open(api, slug, 'Alpha row');
      const mike = await open(api, slug, 'Mike row');
      const bravo = await open(api, slug, 'Bravo row');
      await openList(page, slug, 6);
      await expect(page.getByTestId('needs-row')).toHaveCount(2);
      // The section's own order decides which card is first, not the order the tasks were made in.
      const shown = await page.getByTestId('needs-row').evaluateAll((rows) => rows.map((row) => row.getAttribute('data-ref')));
      const cards = shown.map((ref) => made.find((task) => task.ref === ref)!);
      const refs = () => page.locator('[data-testid="needs-row"], [data-testid="task-row"]').evaluateAll((rows) => rows.map((row) => row.getAttribute('data-ref')));
      const ticked = async () =>
        (await page.getByTestId('select-row').evaluateAll((boxes) => boxes.map((b) => [b.getAttribute('aria-label'), (b as HTMLInputElement).checked] as const)))
          .filter(([, on]) => on)
          .map(([name]) => String(name).split(' ')[1]);
      // Unsorted: the cards, then the table in the list's order. Card one .. the second table row takes both cards and two rows.
      await box(page, cards[0]).check();
      await box(page, alpha).click({ modifiers: ['Shift'] });
      await expect(page.getByTestId('bulk-count')).toHaveText('4 selected');
      expect((await ticked()).sort()).toEqual([cards[0].ref, cards[1].ref, zulu.ref, alpha.ref].sort());
      await page.getByRole('button', { name: 'Clear selection', exact: true }).click();
      await expect(page.getByTestId('bulk-bar')).toBeHidden();

      if (vp.name === 'desktop') {
        await expect(page.getByTestId('select-all-table')).toBeVisible();
        await expect(page.locator('thead th')).toHaveCount(8);
        await expect(page.getByTestId('sort-select')).toBeHidden();
        const title = page.getByTestId('sort-title');
        const header = page.locator('thead th', { has: title });
        await title.click();
        await expect(header).toHaveAttribute('aria-sort', 'ascending');
        await title.click();
        await expect(header).toHaveAttribute('aria-sort', 'descending');
        await title.click();
        await expect(header).toHaveAttribute('aria-sort', 'none');
        await title.click();
        await expect(header).toHaveAttribute('aria-sort', 'ascending');
      } else {
        await expect(page.getByTestId('sort-title')).toBeHidden();
        await page.getByTestId('sort-select').selectOption('title:asc');
      }
      await expect(page.getByTestId('task-row')).toHaveText([/Alpha row/, /Bravo row/, /Mike row/, /Zulu row/], FIVE_SECONDS);
      expect((await refs()).slice(2)).toEqual([alpha, bravo, mike, zulu].map((t) => t.ref));

      // Sorted: Alpha and Bravo are adjacent, Mike (between them in the list's order) is not in the range.
      await box(page, alpha).check();
      await box(page, bravo).click({ modifiers: ['Shift'] });
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
      expect((await ticked()).sort()).toEqual([alpha.ref, bravo.ref].sort());
      await expect(box(page, mike)).not.toBeChecked();
      await page.getByRole('button', { name: 'Clear selection', exact: true }).click();
      await expect(page.getByTestId('bulk-bar')).toBeHidden();

      // From the second card down into the sorted table.
      await box(page, cards[1]).check();
      await box(page, bravo).click({ modifiers: ['Shift'] });
      await expect(page.getByTestId('bulk-count')).toHaveText('3 selected');
      expect((await ticked()).sort()).toEqual([cards[1].ref, alpha.ref, bravo.ref].sort());
      await expect(box(page, cards[0])).not.toBeChecked();
      await expect(box(page, zulu)).not.toBeChecked();
      await api.dispose();
    });

    // The filter narrows to the first initiative while its read is held or refused: the rows drawn are still the ones the previous
    // filter read, so the five bulk buttons and the select-all checkboxes are off and the ticks stay as they are (SPEC 11).
    const BUTTONS = [/^Close \(\d+\)$/, /^Mark done \(\d+\)$/, /^Reopen \(\d+\)$/, /^Add tag \(\d+\)$/, /^Remove tag \(\d+\)$/];
    const barButtons = (page: Page) => BUTTONS.map((name) => page.getByTestId('bulk-bar').getByRole('button', { name }));
    const headers = (page: Page) => [page.getByTestId('select-all'), ...(vp.name === 'desktop' ? [page.getByTestId('select-all-table')] : [])];
    const onlyFirst = (slug: string) => (url: URL) => url.pathname === '/api/v1/tasks' && url.searchParams.getAll('initiative').join(',') === slug;

    // An open row with an own tag (Mark done, Remove tag) and a done row (Reopen), in one initiative, and one open row in another.
    async function seedStale(playwright: Parameters<typeof actorApi>[0], baseURL: string | undefined, kind: string) {
      const first = `e2e-tb-${vp.name}-${kind}-a`;
      const second = `e2e-tb-${vp.name}-${kind}-b`;
      const api = await actorApi(playwright, baseURL, `tb-${kind}`);
      await initiative(api, first);
      await initiative(api, second);
      const open1 = await open(api, first, 'Open and tagged');
      expect((await api.put(`/api/v1/tasks/${open1.ref}/tags/old`)).status()).toBe(200);
      const done1 = await done(api, first, 'Done already');
      const other = await open(api, second, 'Elsewhere');
      return { api, first, second, ticked: [open1, done1], other };
    }

    async function openStale(page: Page, s: Awaited<ReturnType<typeof seedStale>>) {
      await page.goto(`/#/tasks?initiative=${s.first}&initiative=${s.second}&status=all`);
      await expect(page.getByTestId('select-all')).toBeVisible(FIVE_SECONDS);
      await expect(page.locator('[data-testid="task-row"], [data-testid="needs-row"]')).toHaveCount(3, FIVE_SECONDS);
      await select(page, ...s.ticked);
      for (const button of barButtons(page)) await expect(button).toBeEnabled();
      for (const header of headers(page)) await expect(header).toBeEnabled();
    }

    test('a filter change whose read is held turns the five bulk buttons and the header checkbox off, keeps the ticks, and turns them on when the read lands', async ({ page, playwright, baseURL }) => {
      const s = await seedStale(playwright, baseURL, 'held');
      await openStale(page, s);
      let release: () => void = () => undefined;
      const gate = new Promise<void>((resolve) => (release = resolve));
      let reached: () => void = () => undefined;
      const arrived = new Promise<void>((resolve) => (reached = resolve));
      await page.route('**/api/v1/tasks?**', async (route) => {
        if (!onlyFirst(s.first)(new URL(route.request().url()))) return route.continue();
        reached();
        await gate;
        await route.continue();
      });
      await page.goto(`/#/tasks?initiative=${s.first}&status=all`);
      await arrived;
      for (const button of barButtons(page)) await expect(button).toBeDisabled(FIVE_SECONDS);
      // The previous filter's rows stay drawn (no skeleton) while the read is out: the header checkboxes are off and both ticked
      // rows are still ticked.
      for (const header of headers(page)) await expect(header).toBeDisabled();
      await expect(page.getByTestId('tasks-skeleton')).toHaveCount(0);
      await expect(page.getByTestId('tasks-rows')).toHaveAttribute('aria-busy', 'true');
      await expect(page.locator('[data-testid="task-row"], [data-testid="needs-row"]')).toHaveCount(3);
      for (const task of s.ticked) await expect(box(page, task)).toBeChecked();
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
      release();
      await expect(page.locator('[data-testid="task-row"], [data-testid="needs-row"]')).toHaveCount(2, FIVE_SECONDS);
      for (const button of barButtons(page)) await expect(button).toBeEnabled(FIVE_SECONDS);
      for (const header of headers(page)) await expect(header).toBeEnabled(FIVE_SECONDS);
      for (const task of s.ticked) await expect(box(page, task)).toBeChecked();
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
      await expect(page.getByTestId('tasks-rows')).toHaveAttribute('aria-busy', 'false');
      await s.api.dispose();
    });

    test('a filter change whose read is refused with a 500 keeps the previous rows, the five bulk buttons and the header checkbox off, and the ticks', async ({ page, playwright, baseURL }) => {
      const s = await seedStale(playwright, baseURL, 'failed');
      await openStale(page, s);
      await page.route('**/api/v1/tasks?**', (route) =>
        onlyFirst(s.first)(new URL(route.request().url()))
          ? route.fulfill({
              status: 500,
              contentType: 'application/problem+json',
              body: JSON.stringify({ type: 'about:blank', title: 'Internal Server Error', status: 500, detail: 'read refused', next: 'Try again.' }),
            })
          : route.continue(),
      );
      await page.goto(`/#/tasks?initiative=${s.first}&status=all`);
      await expect(page.getByRole('alert').filter({ hasText: /\S/ }).first()).toBeVisible(FIVE_SECONDS);
      await expect(page.locator('[data-testid="task-row"], [data-testid="needs-row"]')).toHaveCount(3);
      for (const button of barButtons(page)) await expect(button).toBeDisabled();
      for (const header of headers(page)) await expect(header).toBeDisabled();
      for (const task of s.ticked) await expect(box(page, task)).toBeChecked();
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
      await s.api.dispose();
    });

    // A filter change reads two lists: the table and the Needs attention section (`attention=true`). The rows are replaced once both
    // have landed; until then the last complete rows, the ticks and the off controls stay, whichever side is out or failed.
    const isSection = (url: URL) => url.searchParams.get('attention') === 'true';
    const readsFirst = (slug: string, side: 'table' | 'section') => (url: URL) => onlyFirst(slug)(url) && isSection(url) === (side === 'section');
    const refuse = (route: Route) =>
      route.fulfill({
        status: 500,
        contentType: 'application/problem+json',
        body: JSON.stringify({ type: 'about:blank', title: 'Internal Server Error', status: 500, detail: 'read refused', next: 'Try again.' }),
      });
    async function expectHeld(page: Page, s: Awaited<ReturnType<typeof seedStale>>) {
      await expect(page.locator('[data-testid="task-row"], [data-testid="needs-row"]')).toHaveCount(3);
      for (const button of barButtons(page)) await expect(button).toBeDisabled();
      for (const header of headers(page)) await expect(header).toBeDisabled();
      for (const task of s.ticked) await expect(box(page, task)).toBeChecked();
      await expect(box(page, s.other)).toBeVisible();
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
    }

    for (const side of ['table', 'section'] as const) {
      const other = side === 'table' ? 'section' : 'table';

      test(`a filter change whose ${side} read is held while the ${other} read lands empty keeps the last rows, the ticks and the controls off until it lands`, async ({ page, playwright, baseURL }) => {
        const s = await seedStale(playwright, baseURL, `hold-${side}`);
        await openStale(page, s);
        let release: () => void = () => undefined;
        const gate = new Promise<void>((resolve) => (release = resolve));
        let reached: () => void = () => undefined;
        const arrived = new Promise<void>((resolve) => (reached = resolve));
        let answered = false;
        await page.route('**/api/v1/tasks?**', async (route) => {
          const url = new URL(route.request().url());
          if (readsFirst(s.first, side)(url)) {
            reached();
            await gate;
            return route.continue();
          }
          if (readsFirst(s.first, other)(url)) {
            answered = true;
            return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ items: [] }) });
          }
          return route.continue();
        });
        await page.goto(`/#/tasks?initiative=${s.first}&status=all`);
        await arrived;
        await expect.poll(() => answered, FIVE_SECONDS).toBe(true);
        await expectHeld(page, s);
        await expect(page.getByTestId('tasks-skeleton')).toHaveCount(0);
        release();
        await expect(page.locator('[data-testid="task-row"], [data-testid="needs-row"]')).toHaveCount(side === 'table' ? 2 : 1, FIVE_SECONDS);
        await s.api.dispose();
      });

      test(`a filter change whose ${side} read is refused with a 500 while the ${other} read lands keeps the last rows, the ticks and the controls off`, async ({ page, playwright, baseURL }) => {
        const s = await seedStale(playwright, baseURL, `fail-${side}`);
        await openStale(page, s);
        let otherLanded = false;
        await page.route('**/api/v1/tasks?**', async (route) => {
          const url = new URL(route.request().url());
          if (readsFirst(s.first, side)(url)) return refuse(route);
          if (readsFirst(s.first, other)(url)) {
            otherLanded = true;
            return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ items: [] }) });
          }
          return route.continue();
        });
        await page.goto(`/#/tasks?initiative=${s.first}&status=all`);
        await expect(page.getByRole('alert').filter({ hasText: 'read refused' })).toBeVisible(FIVE_SECONDS);
        await expect.poll(() => otherLanded, FIVE_SECONDS).toBe(true);
        await expectHeld(page, s);
        await s.api.dispose();
      });
    }

    // The first read of the view is published the same way: until both sides have landed it, no side's rows are drawn on their own,
    // so neither a row, a checkbox nor "No tasks" shows while the other side is out or after it failed.
    const readsBoth = (s: Awaited<ReturnType<typeof seedStale>>, side: 'table' | 'section') => (url: URL) =>
      url.pathname === '/api/v1/tasks' && url.searchParams.getAll('initiative').join(',') === `${s.first},${s.second}` && isSection(url) === (side === 'section');
    async function expectNothingDrawn(page: Page) {
      await expect(page.locator('[data-testid="task-row"], [data-testid="needs-row"]')).toHaveCount(0);
      await expect(page.getByTestId('tasks-rows').getByRole('checkbox')).toHaveCount(0);
      await expect(page.getByTestId('select-all')).toHaveCount(0);
      await expect(page.getByTestId('no-tasks')).toHaveCount(0);
    }

    for (const side of ['table', 'section'] as const) {
      const other = side === 'table' ? 'section' : 'table';

      test(`before the first complete read, a held ${side} read while the ${other} read lands draws no row and no checkbox until it lands`, async ({ page, playwright, baseURL }) => {
        const s = await seedStale(playwright, baseURL, `first-hold-${side}`);
        let release: () => void = () => undefined;
        const gate = new Promise<void>((resolve) => (release = resolve));
        let reached: () => void = () => undefined;
        const arrived = new Promise<void>((resolve) => (reached = resolve));
        const landed = page.waitForResponse((response) => readsBoth(s, other)(new URL(response.url())));
        await page.route('**/api/v1/tasks?**', async (route) => {
          if (readsBoth(s, side)(new URL(route.request().url()))) {
            reached();
            await gate;
          }
          return route.continue();
        });
        await page.goto(`/#/tasks?initiative=${s.first}&initiative=${s.second}&status=all`);
        await arrived;
        expect((await landed).status()).toBe(200);
        await expect(page.getByTestId('tasks-skeleton')).toBeVisible();
        await expectNothingDrawn(page);
        release();
        await expect(page.locator('[data-testid="task-row"], [data-testid="needs-row"]')).toHaveCount(3, FIVE_SECONDS);
        await expect(page.getByTestId('tasks-skeleton')).toHaveCount(0);
        for (const header of headers(page)) await expect(header).toBeEnabled();
        await select(page, ...s.ticked);
        for (const button of barButtons(page)) await expect(button).toBeEnabled();
        await s.api.dispose();
      });

      test(`before the first complete read, a ${side} read refused with a 500 while the ${other} read lands draws no row, no checkbox and no "No tasks", and a live refresh that lands draws them`, async ({ page, playwright, baseURL }) => {
        const s = await seedStale(playwright, baseURL, `first-fail-${side}`);
        const landed = page.waitForResponse((response) => readsBoth(s, other)(new URL(response.url())));
        let refused = 0;
        await page.route('**/api/v1/tasks?**', async (route) => {
          if (refused === 0 && readsBoth(s, side)(new URL(route.request().url()))) {
            refused++;
            return refuse(route);
          }
          return route.continue();
        });
        await page.goto(`/#/tasks?initiative=${s.first}&initiative=${s.second}&status=all`);
        await expect(page.getByRole('alert').filter({ hasText: 'read refused' })).toBeVisible(FIVE_SECONDS);
        expect((await landed).status()).toBe(200);
        await expect(page.getByTestId('tasks-skeleton')).toHaveCount(0);
        await expectNothingDrawn(page);
        // A change elsewhere reads both sides again under the same filters; once both have answered, the rows are drawn.
        await open(s.api, s.second, `Added after the refusal ${side}`);
        await expect(page.locator('[data-testid="task-row"], [data-testid="needs-row"]')).toHaveCount(4, FIVE_SECONDS);
        for (const header of headers(page)) await expect(header).toBeEnabled();
        await s.api.dispose();
      });
    }

    // A live refresh sent under the previous filters can land after a filter change began: it answers the filters it was sent
    // with, not the new ones, so it neither redraws a side nor counts as that side having landed the new filter. The new rows are
    // drawn only once both sides landed them; a refused new read keeps the last rows, the ticks and the controls off.
    for (const side of ['table', 'section'] as const) {
      const other = side === 'table' ? 'section' : 'table';
      for (const outcome of ['refused', 'landed'] as const) {
        test(`a live refresh of the ${side} sent under the previous filters that lands after a filter change, whose new ${side} read is then ${outcome}, never draws the new ${other} rows beside it alone`, async ({ page, playwright, baseURL }) => {
          const s = await seedStale(playwright, baseURL, `late-${side}-${outcome}`);
          await openStale(page, s);
          let releaseOld: () => void = () => undefined;
          const oldGate = new Promise<void>((resolve) => (releaseOld = resolve));
          let oldReached: () => void = () => undefined;
          const oldArrived = new Promise<void>((resolve) => (oldReached = resolve));
          let releaseNew: () => void = () => undefined;
          const newGate = new Promise<void>((resolve) => (releaseNew = resolve));
          let newReached: () => void = () => undefined;
          const newArrived = new Promise<void>((resolve) => (newReached = resolve));
          await page.route('**/api/v1/tasks?**', async (route) => {
            const url = new URL(route.request().url());
            if (readsBoth(s, side)(url)) {
              oldReached();
              await oldGate;
              return route.continue();
            }
            if (readsFirst(s.first, side)(url)) {
              newReached();
              await newGate;
              return outcome === 'refused' ? refuse(route) : route.continue();
            }
            return route.continue();
          });
          // A change elsewhere that moves no row in or out of either filter: the view reads both sides again, quietly.
          expect((await s.api.put(`/api/v1/tasks/${s.other.ref}/tags/live`)).status()).toBe(200);
          await oldArrived;
          const otherLanded = page.waitForResponse((response) => readsFirst(s.first, other)(new URL(response.url())));
          await page.goto(`/#/tasks?initiative=${s.first}&status=all`);
          expect((await otherLanded).status()).toBe(200);
          await newArrived;
          const staleLanded = page.waitForResponse((response) => readsBoth(s, side)(new URL(response.url())));
          releaseOld();
          expect((await staleLanded).status()).toBe(200);
          await expectHeld(page, s);
          releaseNew();
          if (outcome === 'refused') {
            await expect(page.getByRole('alert').filter({ hasText: 'read refused' })).toBeVisible(FIVE_SECONDS);
            await expectHeld(page, s);
          } else {
            await expect(page.locator('[data-testid="task-row"], [data-testid="needs-row"]')).toHaveCount(2, FIVE_SECONDS);
            await expect(box(page, s.other)).toHaveCount(0);
            for (const button of barButtons(page)) await expect(button).toBeEnabled(FIVE_SECONDS);
            for (const header of headers(page)) await expect(header).toBeEnabled(FIVE_SECONDS);
            for (const task of s.ticked) await expect(box(page, task)).toBeChecked();
            await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
          }
          await s.api.dispose();
        });
      }
    }

    // A failed live refresh under the new filters, landing while the filter change's own read of that side is still out, is not
    // that side's answer and does not supersede it: when the held read then lands successfully, both sides publish together, the
    // controls come back on without another refresh, and the error of the failed refresh stays on screen.
    for (const side of ['table', 'section'] as const) {
      test(`a live refresh whose ${side} read is refused while the filter change's ${side} read is held does not discard that read once it lands`, async ({ page, playwright, baseURL }) => {
        const s = await seedStale(playwright, baseURL, `overlap-${side}`);
        await openStale(page, s);
        let release: () => void = () => undefined;
        const gate = new Promise<void>((resolve) => (release = resolve));
        let reached: () => void = () => undefined;
        const arrived = new Promise<void>((resolve) => (reached = resolve));
        let seen = 0;
        await page.route('**/api/v1/tasks?**', async (route) => {
          if (!readsFirst(s.first, side)(new URL(route.request().url()))) return route.continue();
          seen++;
          if (seen === 1) {
            reached();
            await gate;
            return route.continue();
          }
          return refuse(route);
        });
        await page.goto(`/#/tasks?initiative=${s.first}&status=all`);
        await arrived;
        // A change elsewhere that moves no row in or out of the filter: the view reads both sides again, quietly, under the new filters.
        expect((await s.api.put(`/api/v1/tasks/${s.other.ref}/tags/overlap`)).status()).toBe(200);
        await expect(page.getByRole('alert').filter({ hasText: 'read refused' })).toBeVisible(FIVE_SECONDS);
        await expectHeld(page, s);
        release();
        await expect(page.locator('[data-testid="task-row"], [data-testid="needs-row"]')).toHaveCount(2, FIVE_SECONDS);
        await expect(box(page, s.other)).toHaveCount(0);
        for (const button of barButtons(page)) await expect(button).toBeEnabled(FIVE_SECONDS);
        for (const header of headers(page)) await expect(header).toBeEnabled(FIVE_SECONDS);
        for (const task of s.ticked) await expect(box(page, task)).toBeChecked();
        await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
        await expect(page.getByRole('alert').filter({ hasText: 'read refused' })).toBeVisible();
        await s.api.dispose();
      });
    }

    // A read older than an answer a side already holds can change nothing, so it holds nothing back (`Fetches.awaiting`): once each
    // side has an answer for the filters now set, the rows publish, the ticks no longer drawn are pruned and the controls come back
    // on at once, while the obsolete reads are still out; and when those land they overwrite nothing.
    const rowsDrawn = (page: Page) => page.locator('[data-testid="task-row"], [data-testid="needs-row"]');
    async function tickAll(page: Page, s: Awaited<ReturnType<typeof seedStale>>) {
      await box(page, s.other).check();
      await expect(page.getByTestId('bulk-count')).toHaveText('3 selected');
    }
    async function expectAnswered(page: Page, s: Awaited<ReturnType<typeof seedStale>>) {
      await expect(rowsDrawn(page)).toHaveCount(2, FIVE_SECONDS);
      await expect(box(page, s.other)).toHaveCount(0);
      await expect(page.getByTestId('bulk-count')).toHaveText('2 selected', FIVE_SECONDS);
      for (const button of barButtons(page)) await expect(button).toBeEnabled(FIVE_SECONDS);
      for (const header of headers(page)) await expect(header).toBeEnabled(FIVE_SECONDS);
      for (const task of s.ticked) await expect(box(page, task)).toBeChecked();
    }
    /** Holds the first read of each side under `slug` until `release(side)`; later reads of a side go to `later(side)`. */
    async function holdFirstReads(page: Page, slug: string, later: (side: 'table' | 'section', route: Route) => Promise<void>) {
      const gates = { table: Promise.withResolvers<void>(), section: Promise.withResolvers<void>() };
      const arrived = { table: Promise.withResolvers<void>(), section: Promise.withResolvers<void>() };
      const seen = { table: 0, section: 0 };
      await page.route('**/api/v1/tasks?**', async (route) => {
        const url = new URL(route.request().url());
        if (!onlyFirst(slug)(url)) return route.continue();
        const side = isSection(url) ? 'section' : 'table';
        seen[side]++;
        if (seen[side] > 1) return later(side, route);
        arrived[side].resolve();
        await gates[side].promise;
        return route.continue().catch(() => undefined);
      });
      return {
        arrived: () => Promise.all([arrived.table.promise, arrived.section.promise]),
        release: (side: 'table' | 'section') => gates[side].resolve(),
      };
    }
    const quietOk = (page: Page, slug: string, side: 'table' | 'section') =>
      page.waitForResponse((r) => onlyFirst(slug)(new URL(r.url())) && isSection(new URL(r.url())) === (side === 'section') && r.status() === 200);

    for (const failed of ['table', 'section'] as const) {
      const answered = failed === 'table' ? 'section' : 'table';
      test(`with both filter-change reads held, a live refresh that answers the ${answered} and is refused on the ${failed}: releasing the ${failed} read alone publishes, prunes and turns the controls on`, async ({ page, playwright, baseURL }) => {
        const s = await seedStale(playwright, baseURL, `split-${failed}`);
        await openStale(page, s);
        await tickAll(page, s);
        const held = await holdFirstReads(page, s.first, (side, route) => (side === failed ? refuse(route) : route.continue()));
        await page.goto(`/#/tasks?initiative=${s.first}&status=all`);
        await held.arrived();
        const quiet = quietOk(page, s.first, answered);
        expect((await s.api.put(`/api/v1/tasks/${s.other.ref}/tags/split`)).status()).toBe(200);
        await quiet;
        await expect(page.getByRole('alert').filter({ hasText: 'read refused' })).toBeVisible(FIVE_SECONDS);
        // The refused side has no answer for the new filters yet: the last complete rows, all three ticks and the off controls stay.
        await expect(rowsDrawn(page)).toHaveCount(3);
        for (const button of barButtons(page)) await expect(button).toBeDisabled();
        for (const header of headers(page)) await expect(header).toBeDisabled();
        await expect(page.getByTestId('bulk-count')).toHaveText('3 selected');
        held.release(failed);
        // The other side's own filter-change read is still held: it is older than the answer that side holds, so nothing waits on it.
        await expectAnswered(page, s);
        const late = page.waitForResponse((r) => onlyFirst(s.first)(new URL(r.url())) && isSection(new URL(r.url())) === (answered === 'section'));
        held.release(answered);
        await late;
        await expect(page.getByTestId('tasks-rows')).toHaveAttribute('aria-busy', 'false');
        await expectAnswered(page, s);
        await s.api.dispose();
      });
    }

    test('with both filter-change reads held, a live refresh that answers both sides publishes, prunes and turns the controls on while both are still out', async ({ page, playwright, baseURL }) => {
      const s = await seedStale(playwright, baseURL, 'both-quiet');
      await openStale(page, s);
      await tickAll(page, s);
      const held = await holdFirstReads(page, s.first, (_side, route) => route.continue());
      await page.goto(`/#/tasks?initiative=${s.first}&status=all`);
      await held.arrived();
      await expect(rowsDrawn(page)).toHaveCount(3);
      for (const button of barButtons(page)) await expect(button).toBeDisabled(FIVE_SECONDS);
      for (const header of headers(page)) await expect(header).toBeDisabled();
      await expect(page.getByTestId('bulk-count')).toHaveText('3 selected');
      expect((await s.api.put(`/api/v1/tasks/${s.other.ref}/tags/both`)).status()).toBe(200);
      await expectAnswered(page, s);
      await expect(page.getByTestId('tasks-rows')).toHaveAttribute('aria-busy', 'false');
      held.release('table');
      held.release('section');
      await expectAnswered(page, s);
      await s.api.dispose();
    });

    test('the reads of a filter since replaced, still held, keep nothing off once the newer filter is answered, and overwrite nothing when they land', async ({ page, playwright, baseURL }) => {
      const s = await seedStale(playwright, baseURL, 'replaced');
      await openStale(page, s);
      await tickAll(page, s);
      const held = await holdFirstReads(page, s.second, (_side, route) => route.continue());
      await page.goto(`/#/tasks?initiative=${s.second}&status=all`);
      await held.arrived();
      await expect(page.getByTestId('bulk-count')).toHaveText('3 selected');
      for (const button of barButtons(page)) await expect(button).toBeDisabled(FIVE_SECONDS);
      await page.goto(`/#/tasks?initiative=${s.first}&status=all`);
      await expectAnswered(page, s);
      await expect(page.getByTestId('tasks-rows')).toHaveAttribute('aria-busy', 'false');
      const late = Promise.all(
        (['table', 'section'] as const).map((side) =>
          page.waitForResponse((r) => onlyFirst(s.second)(new URL(r.url())) && isSection(new URL(r.url())) === (side === 'section')),
        ),
      );
      held.release('table');
      held.release('section');
      await late;
      await expect(rowsDrawn(page)).toHaveCount(2);
      await expectAnswered(page, s);
      await s.api.dispose();
    });

    // A live refresh under the filter shown that fails says why, but the rows still answer the filters: the controls stay on.
    for (const side of ['table', 'section'] as const) {
      test(`a live refresh whose ${side} read is refused leaves the rows, the ticks and the controls on`, async ({ page, playwright, baseURL }) => {
        const s = await seedStale(playwright, baseURL, `quiet-${side}`);
        await openStale(page, s);
        await page.route('**/api/v1/tasks?**', (route) => (isSection(new URL(route.request().url())) === (side === 'section') ? refuse(route) : route.continue()));
        await open(s.api, s.first, `Added while open ${side}`);
        await expect(page.getByRole('alert').filter({ hasText: 'read refused' })).toBeVisible(FIVE_SECONDS);
        for (const button of barButtons(page)) await expect(button).toBeEnabled();
        for (const header of headers(page)) await expect(header).toBeEnabled();
        for (const task of s.ticked) await expect(box(page, task)).toBeChecked();
        await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
        await s.api.dispose();
      });
    }
  });
}

// Phone only: the sticky bar replaces the New task button and nothing it or the navigation draws covers the last card.
test.describe('phone bar reachability', () => {
  test.use({ viewport: phone.size, hasTouch: true });

  test('New task is hidden while rows are ticked, and the bar buttons and the last card checkbox are the elements at their points', async ({ page, playwright, baseURL }) => {
    const slug = 'e2e-tb-phone-reach';
    const api = await actorApi(playwright, baseURL, 'tb-reach');
    await initiative(api, slug);
    const tasks: Task[] = [];
    for (const title of ['Reach one', 'Reach two', 'Reach three', 'Reach four', 'Reach five', 'Reach six']) tasks.push(await open(api, slug, title));
    await openList(page, slug, tasks.length);
    await expect(page.getByTestId('new-task-fab')).toBeVisible();
    await box(page, tasks[0]).tap();
    await expect(page.getByTestId('bulk-bar')).toBeVisible();
    await expect(page.getByTestId('new-task-fab')).toBeHidden();
    const hitsOwn = (target: Locator) =>
      target.evaluate((el) => {
        const r = el.getBoundingClientRect();
        const hit = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
        return hit !== null && el.contains(hit);
      });
    // The bar sticks at the bottom of its list, above the tab bar, so it is reached by scrolling down the list: at the end of the page
    // the last card is above it, and each button of the bar is the element at its point.
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    const buttons = page.getByTestId('bulk-bar').getByRole('button');
    for (const name of ['Close (1)', 'Mark done (1)', 'Reopen (0)', 'Add tag (1)', 'Remove tag (0)', 'Clear selection']) {
      const button = page.getByTestId('bulk-bar').getByRole('button', { name, exact: true });
      await expect(button).toBeVisible();
      expect(await hitsOwn(button), `${name} is covered`).toBe(true);
    }
    expect(await buttons.count()).toBeGreaterThanOrEqual(6);
    const last = page.getByTestId('task-row').last();
    const lastBox = last.getByTestId('select-row');
    const barBox = (await page.getByTestId('bulk-bar').boundingBox())!;
    const at = (await lastBox.boundingBox())!;
    expect(at.y + at.height).toBeLessThanOrEqual(barBox.y + 1);
    expect(await hitsOwn(lastBox), 'the last card checkbox is covered').toBe(true);
    await lastBox.tap();
    await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
    await page.getByRole('button', { name: 'Clear selection', exact: true }).tap();
    await expect(page.getByTestId('bulk-bar')).toBeHidden();
    await expect(page.getByTestId('new-task-fab')).toBeVisible();
    await api.dispose();
  });
});
