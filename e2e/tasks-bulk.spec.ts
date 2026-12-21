import { expect, type APIRequestContext, type Page } from '@playwright/test';
import { test } from './fixtures';
import { actorApi, created } from './now';
import { layoutViewports } from './viewports';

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
  });
}
