import { expect, type APIRequestContext, type Locator, type Page, type PlaywrightTestArgs } from '@playwright/test';
import { test } from './fixtures';
import { layoutViewports } from './viewports';

// The shared task editor (PRD R9, SPEC 11, "The task dialog edits in place"): TaskEditForm sits beside the body in the task
// dialog (opened here from the Backlog, by tile and by deep link) and in the task page's Edit dialog. The task's own tags are
// chips the person adds by typing and removes with a button; the initiative and the kind are shown, not edited. A closed
// task, or a task of a closed initiative, shows the editor read-only with the reason. Each test seeds an initiative of its own
// (`e2e-tde-<name>`) on the shared board.
const FIVE_SECONDS = { timeout: 5000 };

async function call<T = { ref: string }>(api: APIRequestContext, method: 'post' | 'get', path: string, data: object | undefined, status: number): Promise<T> {
  const response = method === 'get' ? await api.get(path) : await api.post(path, { data });
  expect(response.status(), `${path} ${await response.text()}`).toBe(status);
  return (await response.json()) as T;
}

const apiAs = (playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, name: string) =>
  playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': `tde-${name}` } });

interface Seed {
  api: APIRequestContext;
  slug: string;
  ref: string;
}

async function seed(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, name: string, extra: object = {}): Promise<Seed> {
  const api = await apiAs(playwright, baseURL, name);
  const slug = `e2e-tde-${name}`;
  await call(api, 'post', '/api/v1/initiatives', { slug, title: `Dialog edit ${name}` }, 201);
  const { ref } = await call(api, 'post', '/api/v1/tasks', { initiative: slug, title: 'Edit me', description: 'Body text', ...extra }, 201);
  return { api, slug, ref };
}

const dialogOf = (page: Page, ref: string) => page.getByRole('dialog', { name: `Task ${ref}` });
const tagsOf = async (api: APIRequestContext, ref: string) => (await call<{ tags: string[] }>(api, 'get', `/api/v1/tasks/${ref}`, undefined, 200)).tags;

// The Backlog's first read can take longer than five seconds on a loaded CI node (nightly builds #7 and #11 failed here with the
// tile "not found"): wait until the read is done (the skeleton is gone, no error shown) before looking for the seeded tile.
async function openFromBacklog(page: Page, ref: string) {
  await page.goto('/#/backlog');
  await expect(page.getByTestId('backlog-view')).toBeVisible(FIVE_SECONDS);
  await expect(page.getByTestId('backlog-skeleton')).toHaveCount(0, { timeout: 15000 });
  await expect(page.getByTestId('backlog-error')).toHaveCount(0);
  const tile = page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`);
  await expect(tile).toBeVisible(FIVE_SECONDS);
  await tile.getByTestId('backlog-tile-title').click();
  const dialog = dialogOf(page, ref);
  await expect(dialog.getByTestId('task-title')).toBeVisible(FIVE_SECONDS);
  await expect(dialog.getByTestId('edit-task-form')).toBeVisible(FIVE_SECONDS);
  return dialog;
}

// The dialog is opened from the Backlog's tile or from the Timeline's row label: both open the same task dialog on a pushed history entry.
type Source = 'backlog' | 'timeline';
async function openFrom(page: Page, source: Source, s: Seed) {
  if (source === 'backlog') return openFromBacklog(page, s.ref);
  await page.goto('/#/tasks');
  await page.goto(`/#/timeline?initiative=${s.slug}`);
  const row = page.locator('.vis-label.tl-task', { hasText: s.ref });
  await expect(row).toBeVisible(FIVE_SECONDS);
  await row.click();
  const dialog = dialogOf(page, s.ref);
  await expect(dialog.getByTestId('edit-task-form')).toBeVisible(FIVE_SECONDS);
  return dialog;
}
const titleOf = async (api: APIRequestContext, ref: string) => (await call<{ title: string }>(api, 'get', `/api/v1/tasks/${ref}`, undefined, 200)).title;
const behind = (page: Page, source: Source, ref: string) =>
  source === 'backlog' ? page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`).getByTestId('backlog-tile-title') : page.locator('.vis-label.tl-task', { hasText: ref });

// A save whose PATCH succeeds and whose tag PUT is held, then refused with a 422: while the PUT is held the fields are locked
// (nothing can be typed into a form the answer then replaces), and the refusal shows its message and keeps every unsaved field.
async function tagStepFailsAfterPatch(page: Page, form: Locator, ref: string, titleBehind: () => Locator) {
  let release!: () => void;
  const held = new Promise<void>((resolve) => (release = resolve));
  let putSeen!: () => void;
  const put = new Promise<void>((resolve) => (putSeen = resolve));
  await page.route(`**/api/v1/tasks/${ref}/tags/**`, async (route) => {
    if (route.request().method() !== 'PUT') return route.continue();
    putSeen();
    await held;
    return route.fulfill({ status: 422, contentType: 'application/problem+json', body: JSON.stringify({ type: 'about:blank', title: 'Unprocessable', status: 422, detail: 'The tag was refused for the test' }) });
  });
  await form.getByLabel('Title').fill('Saved before the tag');
  await form.getByTestId('edit-tag-input').fill('held-tag');
  await form.getByTestId('edit-tag-add').click();
  await form.getByRole('button', { name: 'Apply', exact: true }).click();
  await put;
  // The PATCH has answered and the tag PUT is in flight: the page behind shows the title, and every field is locked.
  await expect(titleBehind()).toContainText('Saved before the tag', FIVE_SECONDS);
  for (const label of ['Title', 'Description']) await expect(form.getByLabel(label)).toBeDisabled();
  await expect(form.getByTestId('edit-tag-input')).toBeDisabled();
  await expect(form.getByRole('button', { name: 'Apply', exact: true })).toBeDisabled();
  await expect(form.getByRole('button', { name: 'Save and close' })).toBeDisabled();
  release();
  await expect(form.getByTestId('dialog-error')).toContainText('The tag was refused for the test', FIVE_SECONDS);
  await expect(form.getByLabel('Description')).toBeEnabled();
  await expect(form.getByLabel('Title')).toHaveValue('Saved before the tag');
  await expect(form.getByLabel('Description')).toHaveValue('Body text');
  await expect(form.locator('[data-testid=edit-tag][data-tag="held-tag"]')).toBeVisible();
  await expect(form.getByRole('button', { name: 'Apply', exact: true })).toBeEnabled();
  // What is typed after the refusal stays in the form, and the next Apply sends it with the tag still wanted.
  await page.unroute(`**/api/v1/tasks/${ref}/tags/**`);
  await form.getByLabel('Description').fill('Typed after the refusal');
  await expect(form.getByLabel('Description')).toHaveValue('Typed after the refusal');
}

for (const vp of layoutViewports) {
  test.describe(`${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size });

    test('the dialog holds the editor beside the body, with the initiative and kind read-only and the task\'s own tags as chips', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `shape-${vp.name}`, { tags: ['tde-own'] });
      const dialog = await openFromBacklog(page, s.ref);
      const form = dialog.getByTestId('edit-task-form');
      await expect(form.getByLabel('Title')).toHaveValue('Edit me');
      await expect(form.getByLabel('Description')).toHaveValue('Body text');
      await expect(form.getByTestId('edit-initiative')).toHaveText(s.slug);
      await expect(form.getByTestId('edit-kind')).toHaveText('work');
      await expect(form.locator('[name=initiative], [name=kind]')).toHaveCount(0);
      await expect(form.getByTestId('edit-tag')).toHaveText([/^tde-own/]);
      await expect(form.getByTestId('edit-readonly')).toHaveCount(0);
      // Desktop: the editor stands to the right of the body; phone: under it.
      const body = (await dialog.getByTestId('task-title').boundingBox())!;
      const editor = (await form.boundingBox())!;
      if (vp.size.width >= 1024) expect(editor.x).toBeGreaterThan(body.x + body.width - 1);
      else expect(editor.y).toBeGreaterThan(body.y);
      await s.api.dispose();
    });

    test('a tag typed in the dialog is sent on Apply as one PUT, and the body shows the chip', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `add-${vp.name}`);
      const dialog = await openFromBacklog(page, s.ref);
      const puts: string[] = [];
      page.on('request', (request) => {
        if (request.method() === 'PUT' && request.url().includes(`/tasks/${s.ref}/tags/`)) puts.push(new URL(request.url()).pathname);
      });
      const form = dialog.getByTestId('edit-task-form');
      await form.getByTestId('edit-tag-input').fill('  TDE-New ');
      await form.getByTestId('edit-tag-add').click();
      await expect(form.getByTestId('edit-tag')).toHaveText([/^tde-new/]);
      expect(await tagsOf(s.api, s.ref), 'nothing is sent before Apply').toEqual([]);
      await form.getByRole('button', { name: 'Apply', exact: true }).click();
      await expect(dialog.getByTestId('task-tags-block').getByTestId('task-tag')).toHaveText([/^tde-new/], FIVE_SECONDS);
      expect(puts).toEqual([`/api/v1/tasks/${s.ref}/tags/tde-new`]);
      expect(await tagsOf(s.api, s.ref)).toEqual(['tde-new']);
      await s.api.dispose();
    });

    test('a tag that breaks the grammar is refused in the form and nothing is sent', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `bad-${vp.name}`);
      const dialog = await openFromBacklog(page, s.ref);
      const writes: string[] = [];
      page.on('request', (request) => {
        if (request.method() !== 'GET') writes.push(request.method());
      });
      const form = dialog.getByTestId('edit-task-form');
      await form.getByTestId('edit-tag-input').fill('no spaces');
      await form.getByTestId('edit-tag-add').click();
      await expect(form.getByTestId('edit-tag-error')).toContainText('lowercase letters');
      await expect(form.getByTestId('edit-tag')).toHaveCount(0);
      expect(writes).toEqual([]);
      await s.api.dispose();
    });

    test('a tag removed in the dialog is sent on Apply as one DELETE, and the chip leaves the body', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `remove-${vp.name}`, { tags: ['tde-keep', 'tde-drop'] });
      const dialog = await openFromBacklog(page, s.ref);
      const deletes: string[] = [];
      page.on('request', (request) => {
        if (request.method() === 'DELETE') deletes.push(new URL(request.url()).pathname);
      });
      const form = dialog.getByTestId('edit-task-form');
      await form.locator('[data-testid=edit-tag][data-tag=tde-drop]').getByTestId('edit-tag-remove').click();
      await expect(form.getByTestId('edit-tag')).toHaveText([/^tde-keep/]);
      await form.getByRole('button', { name: 'Apply', exact: true }).click();
      await expect(dialog.getByTestId('task-tags-block').getByTestId('task-tag')).toHaveText([/^tde-keep/], FIVE_SECONDS);
      expect(deletes).toEqual([`/api/v1/tasks/${s.ref}/tags/tde-drop`]);
      expect(await tagsOf(s.api, s.ref)).toEqual(['tde-keep']);
      await s.api.dispose();
    });

    test('a closed task is read-only in the dialog with the reason shown', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `closed-${vp.name}`, { tags: ['tde-fixed'] });
      await call(s.api, 'post', `/api/v1/tasks/${s.ref}/close`, { resolution: 'dropped' }, 200);
      await page.goto(`/#/backlog?task=${s.ref}`);
      const form = dialogOf(page, s.ref).getByTestId('edit-task-form');
      await expect(form).toBeVisible(FIVE_SECONDS);
      await expect(form.getByTestId('edit-readonly')).toContainText('This task is closed');
      for (const field of ['Title', 'Description', 'Planned start', 'Planned end']) await expect(form.getByLabel(field)).toBeDisabled();
      await expect(form.getByTestId('edit-tag-input')).toBeDisabled();
      await expect(form.getByTestId('edit-tag-add')).toBeDisabled();
      await expect(form.getByTestId('edit-tag-remove')).toBeDisabled();
      await expect(form.getByRole('button', { name: /^(Apply|Save and close)$/ })).toHaveCount(0);
      await expect(form.getByRole('button', { name: 'Cancel' })).toBeEnabled();
      await s.api.dispose();
    });

    test('a task of a closed initiative is read-only in the dialog and the reason names the initiative', async ({ page, playwright, baseURL }) => {
      // The server closes every task with its initiative, so a live task of a closed initiative can only be shown by the
      // initiative's own read: that read says closed, the task's does not.
      const s = await seed(playwright, baseURL, `ini-${vp.name}`);
      await page.route(`**/api/v1/initiatives/${s.slug}`, async (route) => {
        const response = await route.fetch();
        await route.fulfill({ response, json: { ...(await response.json()), status: 'closed' } });
      });
      await page.goto(`/#/backlog?task=${s.ref}`);
      const form = dialogOf(page, s.ref).getByTestId('edit-task-form');
      await expect(form.getByTestId('edit-readonly')).toContainText('initiative is closed', FIVE_SECONDS);
      await expect(form.getByLabel('Title')).toBeDisabled();
      await expect(form.getByRole('button', { name: /^(Apply|Save and close)$/ })).toHaveCount(0);
      await expect(form.getByRole('button', { name: 'Cancel' })).toBeEnabled();
      await s.api.dispose();
    });

    test('the task page\'s Edit dialog is the same editor and still saves: fields, a tag and a watch task\'s cadence', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `page-${vp.name}`, { tags: ['tde-old'] });
      const watch = (await call(s.api, 'post', '/api/v1/tasks', { initiative: s.slug, title: 'Watch me', kind: 'watch', cadence_seconds: 900 }, 201)).ref;
      await page.goto(`/#/t/${s.ref}`);
      await page.getByRole('group', { name: 'Task actions' }).getByRole('button', { name: 'Edit' }).click();
      const edit = page.getByRole('dialog', { name: 'Edit task' });
      await expect(edit.getByTestId('edit-initiative')).toHaveText(s.slug);
      await expect(edit.getByLabel('Cadence')).toHaveCount(0);
      await edit.getByLabel('Title').fill('Edited on the page');
      await edit.getByTestId('edit-tag-input').fill('tde-added');
      await edit.getByTestId('edit-tag-add').click();
      await edit.locator('[data-testid=edit-tag][data-tag=tde-old]').getByTestId('edit-tag-remove').click();
      await edit.getByRole('button', { name: 'Save and close' }).click();
      await expect(edit).toHaveCount(0);
      await expect(page.getByTestId('task-title')).toHaveText('Edited on the page', FIVE_SECONDS);
      await expect(page.getByTestId('task-tags-block').getByTestId('task-tag')).toHaveText([/^tde-added/], FIVE_SECONDS);
      expect(await tagsOf(s.api, s.ref)).toEqual(['tde-added']);

      await page.goto(`/#/t/${watch}`);
      await page.getByRole('group', { name: 'Task actions' }).getByRole('button', { name: 'Edit' }).click();
      const watchEdit = page.getByRole('dialog', { name: 'Edit task' });
      await expect(watchEdit.getByLabel('Cadence')).toHaveValue('15m');
      await expect(watchEdit.getByTestId('edit-kind')).toHaveText('watch');
      await watchEdit.getByLabel('Cadence').fill('2h');
      await watchEdit.getByRole('button', { name: 'Save and close' }).click();
      await expect(watchEdit).toHaveCount(0);
      expect((await call<{ cadence_seconds: number }>(s.api, 'get', `/api/v1/tasks/${watch}`, undefined, 200)).cadence_seconds).toBe(7200);
      await s.api.dispose();
    });

    for (const source of ['backlog', 'timeline'] as const) {
      const where = `${source} ${vp.name}`;

      test(`${where}: Apply saves and stays open on the re-based form, the tile and the page behind update live, and Apply and Save and close are disabled while clean`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `apply-${where.replace(' ', '-')}`);
        const dialog = await openFrom(page, source, s);
        const form = dialog.getByTestId('edit-task-form');
        const apply = form.getByRole('button', { name: 'Apply', exact: true });
        const saveClose = form.getByRole('button', { name: 'Save and close' });
        await expect(form.getByRole('button', { name: 'Cancel' })).toBeEnabled();
        await expect(apply).toBeDisabled();
        await expect(saveClose).toBeDisabled();
        const patches: string[] = [];
        page.on('request', (request) => {
          if (request.method() === 'PATCH') patches.push(request.url());
        });
        await form.getByLabel('Title').fill('Applied title');
        await expect(apply).toBeEnabled();
        await expect(saveClose).toBeEnabled();
        await apply.click();
        await expect(dialog.getByTestId('task-title')).toHaveText('Applied title', FIVE_SECONDS);
        await expect(behind(page, source, s.ref)).toContainText('Applied title', FIVE_SECONDS);
        await expect(dialog).toBeVisible();
        await expect(form.getByLabel('Title')).toHaveValue('Applied title');
        await expect(apply).toBeDisabled();
        await expect(saveClose).toBeDisabled();
        expect(patches).toHaveLength(1);
        expect(await titleOf(s.api, s.ref)).toBe('Applied title');
        // The form is re-based: a second edit is sent on top of the first, and Cancel on the re-based clean form closes at once.
        await form.getByLabel('Title').fill('Applied twice');
        await apply.click();
        await expect(dialog.getByTestId('task-title')).toHaveText('Applied twice', FIVE_SECONDS);
        expect(patches).toHaveLength(2);
        await form.getByRole('button', { name: 'Cancel' }).click();
        await expect(dialog).toHaveCount(0);
        await s.api.dispose();
      });

      test(`${where}: Save and close closes after the save, and the title is saved`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `saveclose-${where.replace(' ', '-')}`);
        const dialog = await openFrom(page, source, s);
        const form = dialog.getByTestId('edit-task-form');
        await form.getByLabel('Title').fill('Saved and closed');
        await form.getByRole('button', { name: 'Save and close' }).click();
        await expect(dialog).toHaveCount(0, FIVE_SECONDS);
        expect(await titleOf(s.api, s.ref)).toBe('Saved and closed');
        await expect(behind(page, source, s.ref)).toContainText('Saved and closed', FIVE_SECONDS);
        await s.api.dispose();
      });

      test(`${where}: Cancel on a clean form closes at once without asking`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `cancelclean-${where.replace(' ', '-')}`);
        const dialog = await openFrom(page, source, s);
        await dialog.getByTestId('edit-task-form').getByRole('button', { name: 'Cancel' }).click();
        await expect(dialog).toHaveCount(0);
        await s.api.dispose();
      });

      test(`${where}: Cancel on a dirty form asks Discard changes inside the dialog, Keep editing returns to the form, Discard closes and saves nothing`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `canceldirty-${where.replace(' ', '-')}`);
        const dialog = await openFrom(page, source, s);
        const form = dialog.getByTestId('edit-task-form');
        await form.getByLabel('Title').fill('Typed, not saved');
        await form.getByRole('button', { name: 'Cancel' }).click();
        const ask = dialog.getByRole('group', { name: 'Discard changes' });
        await expect(ask).toBeVisible();
        await expect(ask.getByRole('button', { name: 'Keep editing' })).toBeFocused();
        await expect(ask.getByRole('button', { name: 'Discard' })).toBeVisible();
        await ask.getByRole('button', { name: 'Keep editing' }).click();
        await expect(ask).toHaveCount(0);
        await expect(dialog).toBeVisible();
        await expect(form.getByLabel('Title')).toHaveValue('Typed, not saved');
        await form.getByRole('button', { name: 'Cancel' }).click();
        await dialog.getByRole('button', { name: 'Discard', exact: true }).click();
        await expect(dialog).toHaveCount(0);
        expect(await titleOf(s.api, s.ref)).toBe('Edit me');
        await s.api.dispose();
      });

      test(`${where}: Escape, the backdrop and the close button on a dirty form ask, and on a clean form close at once`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `ways-${where.replace(' ', '-')}`);
        let dialog = await openFrom(page, source, s);
        const ask = () => dialog.getByRole('group', { name: 'Discard changes' });
        const dirty = () => dialog.getByLabel('Title').fill('Dirty');
        await dirty();
        await page.keyboard.press('Escape');
        await expect(ask()).toBeVisible();
        await ask().getByRole('button', { name: 'Keep editing' }).click();
        await page.getByTestId('dialog-backdrop').click({ position: { x: 5, y: 5 } });
        await expect(ask()).toBeVisible();
        await expect(dialog).toBeVisible();
        await ask().getByRole('button', { name: 'Keep editing' }).click();
        await dialog.getByTestId('preview-close').click();
        await expect(ask()).toBeVisible();
        await expect(dialog).toBeVisible();
        await expect(dialog.getByLabel('Title')).toHaveValue('Dirty');
        await ask().getByRole('button', { name: 'Discard', exact: true }).click();
        await expect(dialog).toHaveCount(0);
        // Clean: each way closes at once.
        for (const how of ['Escape', 'backdrop', 'close'] as const) {
          dialog = await openFrom(page, source, s);
          if (how === 'Escape') await page.keyboard.press('Escape');
          else if (how === 'backdrop') await page.getByTestId('dialog-backdrop').click({ position: { x: 5, y: 5 } });
          else await dialog.getByTestId('preview-close').click();
          await expect(dialog).toHaveCount(0);
        }
        expect(await titleOf(s.api, s.ref)).toBe('Edit me');
        await s.api.dispose();
      });

      test(`${where}: Back on a dirty form asks and the dialog stays open on its entry, and on a clean form Back closes it`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `back-${where.replace(' ', '-')}`);
        const dialog = await openFrom(page, source, s);
        const form = dialog.getByTestId('edit-task-form');
        await form.getByLabel('Title').fill('Dirty before Back');
        await page.goBack();
        const ask = dialog.getByRole('group', { name: 'Discard changes' });
        await expect(ask).toBeVisible(FIVE_SECONDS);
        await expect(dialog).toBeVisible();
        expect(page.url()).toContain(`task=${s.ref}`);
        await ask.getByRole('button', { name: 'Keep editing' }).click();
        await expect(form.getByLabel('Title')).toHaveValue('Dirty before Back');
        expect(await page.evaluate(() => (history.state as { preview?: boolean } | null)?.preview === true)).toBe(true);
        // Discard goes Back for real.
        await form.getByRole('button', { name: 'Cancel' }).click();
        await dialog.getByRole('button', { name: 'Discard', exact: true }).click();
        await expect(dialog).toHaveCount(0);
        expect(page.url()).not.toContain('task=');
        // Clean: Back closes at once.
        const again = await openFrom(page, source, s);
        await page.goBack();
        await expect(again).toHaveCount(0);
        expect(await titleOf(s.api, s.ref)).toBe('Edit me');
        await s.api.dispose();
      });

      test(`${where}: a failing save shows its message and keeps the unsaved fields, and the dialog stays open`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `fail-${where.replace(' ', '-')}`);
        const dialog = await openFrom(page, source, s);
        const form = dialog.getByTestId('edit-task-form');
        await page.route(`**/api/v1/tasks/${s.ref}`, async (route) => {
          if (route.request().method() !== 'PATCH') return route.continue();
          return route.fulfill({ status: 422, contentType: 'application/problem+json', body: JSON.stringify({ type: 'about:blank', title: 'Unprocessable', status: 422, detail: 'The title was refused for the test' }) });
        });
        await form.getByLabel('Title').fill('Refused title');
        await form.getByLabel('Description').fill('Refused body');
        await form.getByRole('button', { name: 'Save and close' }).click();
        await expect(form.getByTestId('dialog-error')).toContainText('The title was refused for the test', FIVE_SECONDS);
        await expect(dialog).toBeVisible();
        await expect(form.getByLabel('Title')).toHaveValue('Refused title');
        await expect(form.getByLabel('Description')).toHaveValue('Refused body');
        await expect(form.getByRole('button', { name: 'Apply', exact: true })).toBeEnabled();
        expect(await titleOf(s.api, s.ref)).toBe('Edit me');
        await s.api.dispose();
      });

      test(`${where}: a tag refusal cleared from the tag field no longer stops Apply, which then sends the PATCH`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `tagclear-${where.replace(' ', '-')}`);
        const dialog = await openFrom(page, source, s);
        const form = dialog.getByTestId('edit-task-form');
        const apply = form.getByRole('button', { name: 'Apply', exact: true });
        const patches: string[] = [];
        page.on('request', (request) => {
          if (request.method() === 'PATCH') patches.push(request.url());
        });
        await form.getByLabel('Title').fill('Sent after the refusal');
        await form.getByTestId('edit-tag-input').fill('Bad Tag!');
        await apply.click();
        await expect(form.getByTestId('edit-tag-error')).toContainText('lowercase letters');
        expect(patches).toHaveLength(0);
        await form.getByTestId('edit-tag-input').fill('');
        await expect(form.getByTestId('edit-tag-error')).toHaveCount(0);
        await expect(apply).toBeEnabled();
        await apply.click();
        await expect(dialog.getByTestId('task-title')).toHaveText('Sent after the refusal', FIVE_SECONDS);
        expect(patches).toHaveLength(1);
        expect(await titleOf(s.api, s.ref)).toBe('Sent after the refusal');
        expect(await tagsOf(s.api, s.ref)).toEqual([]);
        await s.api.dispose();
      });

      test(`${where}: a tag step failing after the PATCH succeeded keeps the unsaved tag, and the fields are locked while it is in flight`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `tagfail-${where.replace(' ', '-')}`);
        const dialog = await openFrom(page, source, s);
        const form = dialog.getByTestId('edit-task-form');
        await tagStepFailsAfterPatch(page, form, s.ref, () => behind(page, source, s.ref));
        await expect(dialog).toBeVisible();
        // The form still holds the unsaved tag, yet the body shows the person's own saved title.
        await expect(dialog.getByTestId('task-preview').getByTestId('task-title')).toHaveText('Saved before the tag', FIVE_SECONDS);
        await form.getByRole('button', { name: 'Save and close' }).click();
        await expect(dialog).toHaveCount(0, FIVE_SECONDS);
        expect(await tagsOf(s.api, s.ref)).toEqual(['held-tag']);
        expect((await call<{ description: string }>(s.api, 'get', `/api/v1/tasks/${s.ref}`, undefined, 200)).description).toBe('Typed after the refusal');
        await s.api.dispose();
      });

      test(`${where}: the task changed through the API behind a dirty dialog shows the banner, changes nothing else in the dialog, and Reload replaces the form and the body`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `dirtylive-${where.replace(' ', '-')}`);
        const dialog = await openFrom(page, source, s);
        const form = dialog.getByTestId('edit-task-form');
        const body = dialog.getByTestId('task-preview');
        await expect(body.getByTestId('task-title')).toHaveText('Edit me', FIVE_SECONDS);
        const events = await body.getByTestId('event').count();
        expect(events).toBeGreaterThan(0);
        await form.getByLabel('Description').fill('My unsaved description');
        expect((await s.api.patch(`/api/v1/tasks/${s.ref}`, { data: { title: 'Changed elsewhere', description: 'Remote body' } })).status()).toBe(200);
        const banner = form.getByTestId('edit-conflict');
        await expect(banner).toContainText('This task changed since you opened it', FIVE_SECONDS);
        await expect(banner).toContainText('your edits are lost');
        // The banner is drawn from the live read; nothing else in the dialog changed: not the body, not the title field, not the typed description.
        await expect(body.getByTestId('task-title')).toHaveText('Edit me');
        await expect(body.getByTestId('task-description')).toHaveText('Body text');
        await expect(body.getByTestId('event')).toHaveCount(events);
        await expect(form.getByLabel('Title')).toHaveValue('Edit me');
        await expect(form.getByLabel('Description')).toHaveValue('My unsaved description');
        await expect(form.getByTestId('dialog-error')).toHaveCount(0);
        await banner.getByRole('button', { name: 'Reload' }).click();
        await expect(form.getByTestId('edit-conflict')).toHaveCount(0, FIVE_SECONDS);
        await expect(form.getByLabel('Title')).toHaveValue('Changed elsewhere');
        await expect(form.getByLabel('Description')).toHaveValue('Remote body');
        await expect(body.getByTestId('task-title')).toHaveText('Changed elsewhere', FIVE_SECONDS);
        await expect(body.getByTestId('task-description')).toHaveText('Remote body');
        await expect(form.getByRole('button', { name: 'Apply', exact: true })).toBeDisabled();
        expect(await titleOf(s.api, s.ref)).toBe('Changed elsewhere');
        await s.api.dispose();
      });

      test(`${where}: the task changed through the API behind a clean dialog updates the form and the body with no banner`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `cleanlive-${where.replace(' ', '-')}`);
        const dialog = await openFrom(page, source, s);
        const form = dialog.getByTestId('edit-task-form');
        const body = dialog.getByTestId('task-preview');
        await expect(body.getByTestId('task-title')).toHaveText('Edit me', FIVE_SECONDS);
        expect((await s.api.patch(`/api/v1/tasks/${s.ref}`, { data: { title: 'Changed elsewhere', description: 'New body' } })).status()).toBe(200);
        await expect(form.getByLabel('Title')).toHaveValue('Changed elsewhere', FIVE_SECONDS);
        await expect(form.getByLabel('Description')).toHaveValue('New body');
        await expect(body.getByTestId('task-title')).toHaveText('Changed elsewhere', FIVE_SECONDS);
        await expect(body.getByTestId('task-description')).toHaveText('New body');
        await expect(form.getByTestId('edit-conflict')).toHaveCount(0);
        await expect(form.getByTestId('dialog-error')).toHaveCount(0);
        await expect(form.getByRole('button', { name: 'Apply', exact: true })).toBeDisabled();
        await s.api.dispose();
      });

      test(`${where}: a tag typed and not yet added holds the dialog: the task changed through the API shows the banner and replaces nothing`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `typedlive-${where.replace(' ', '-')}`);
        const dialog = await openFrom(page, source, s);
        const form = dialog.getByTestId('edit-task-form');
        const body = dialog.getByTestId('task-preview');
        await expect(body.getByTestId('task-title')).toHaveText('Edit me', FIVE_SECONDS);
        await form.getByTestId('edit-tag-input').fill('typed-tag');
        await expect(form.getByRole('button', { name: 'Apply', exact: true })).toBeEnabled();
        expect((await s.api.patch(`/api/v1/tasks/${s.ref}`, { data: { title: 'Changed elsewhere' } })).status()).toBe(200);
        await expect(form.getByTestId('edit-conflict')).toContainText('This task changed since you opened it', FIVE_SECONDS);
        await expect(form.getByLabel('Title')).toHaveValue('Edit me');
        await expect(form.getByTestId('edit-tag-input')).toHaveValue('typed-tag');
        await expect(body.getByTestId('task-title')).toHaveText('Edit me');
        await form.getByRole('button', { name: 'Reload' }).click();
        await expect(form.getByTestId('edit-conflict')).toHaveCount(0, FIVE_SECONDS);
        await expect(form.getByLabel('Title')).toHaveValue('Changed elsewhere');
        await expect(form.getByTestId('edit-tag-input')).toHaveValue('');
        await expect(body.getByTestId('task-title')).toHaveText('Changed elsewhere', FIVE_SECONDS);
        expect(await tagsOf(s.api, s.ref)).toEqual([]);
        await s.api.dispose();
      });

      test(`${where}: a save refused with 409 by If-Match shows the banner, and Reload replaces the form with the task as it is`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `ifmatch-${where.replace(' ', '-')}`);
        const dialog = await openFrom(page, source, s);
        const form = dialog.getByTestId('edit-task-form');
        // The form's If-Match is made stale on the wire, as if the task had changed between the read and the save.
        await page.route(`**/api/v1/tasks/${s.ref}`, async (route) => {
          const request = route.request();
          if (request.method() !== 'PATCH') return route.continue();
          return route.continue({ headers: { ...request.headers(), 'if-match': '2001-01-01T00:00:00.000Z' } });
        });
        await form.getByLabel('Title').fill('Refused by If-Match');
        await form.getByRole('button', { name: 'Apply', exact: true }).click();
        const banner = form.getByTestId('edit-conflict');
        await expect(banner).toContainText('This task changed since you opened it', FIVE_SECONDS);
        await expect(banner).toContainText('your edits are lost');
        await expect(form.getByLabel('Title')).toHaveValue('Refused by If-Match');
        await expect(form.getByTestId('dialog-error')).toHaveCount(0);
        expect(await titleOf(s.api, s.ref)).toBe('Edit me');
        await page.unroute(`**/api/v1/tasks/${s.ref}`);
        await banner.getByRole('button', { name: 'Reload' }).click();
        await expect(form.getByTestId('edit-conflict')).toHaveCount(0, FIVE_SECONDS);
        await expect(form.getByLabel('Title')).toHaveValue('Edit me');
        await expect(form.getByRole('button', { name: 'Apply', exact: true })).toBeDisabled();
        await s.api.dispose();
      });

      test(`${where}: a tag-only save is an empty PATCH with If-Match first; when that is stale no tag request is sent, the tag edits stay and the banner shows`, async ({ page, playwright, baseURL }) => {
        const s = await seed(playwright, baseURL, `tagstale-${where.replace(' ', '-')}`, { tags: ['tde-keep', 'tde-drop'] });
        const dialog = await openFrom(page, source, s);
        const form = dialog.getByTestId('edit-task-form');
        const sent: string[] = [];
        await page.route(`**/api/v1/tasks/${s.ref}**`, async (route) => {
          const request = route.request();
          if (request.method() === 'PATCH') {
            sent.push(`PATCH ${request.postData() ?? ''} if-match=${request.headers()['if-match'] ?? ''}`);
            // The task changed between the read and the save: the version the form holds is stale on the wire.
            return route.continue({ headers: { ...request.headers(), 'if-match': '2001-01-01T00:00:00.000Z' } });
          }
          if (request.method() === 'PUT' || request.method() === 'DELETE') sent.push(`${request.method()} ${new URL(request.url()).pathname}`);
          return route.continue();
        });
        await form.getByTestId('edit-tag-input').fill('tde-new');
        await form.getByTestId('edit-tag-add').click();
        await form.locator('[data-testid=edit-tag][data-tag=tde-drop]').getByTestId('edit-tag-remove').click();
        await form.getByRole('button', { name: 'Apply', exact: true }).click();
        const banner = form.getByTestId('edit-conflict');
        await expect(banner).toContainText('This task changed since you opened it', FIVE_SECONDS);
        expect(sent).toHaveLength(1);
        expect(sent[0]).toMatch(/^PATCH \{\} if-match=\S+$/);
        await expect(form.getByTestId('edit-tag')).toHaveText([/^tde-keep/, /^tde-new/]);
        await expect(form.getByTestId('dialog-error')).toHaveCount(0);
        expect(await tagsOf(s.api, s.ref), 'no tag was written').toEqual(['tde-drop', 'tde-keep']);
        // With the version matching again the same edits go through: the empty PATCH first, then the remove, then the add.
        await page.unroute(`**/api/v1/tasks/${s.ref}**`);
        await page.route(`**/api/v1/tasks/${s.ref}**`, async (route) => {
          const request = route.request();
          if (request.method() === 'PATCH' || request.method() === 'PUT' || request.method() === 'DELETE') sent.push(`${request.method()} ${new URL(request.url()).pathname}`);
          return route.continue();
        });
        sent.length = 0;
        await banner.getByRole('button', { name: 'Reload' }).click();
        await expect(form.getByTestId('edit-tag')).toHaveCount(2, FIVE_SECONDS);
        await form.getByTestId('edit-tag-input').fill('tde-new');
        await form.getByTestId('edit-tag-add').click();
        await form.locator('[data-testid=edit-tag][data-tag=tde-drop]').getByTestId('edit-tag-remove').click();
        await form.getByRole('button', { name: 'Apply', exact: true }).click();
        await expect.poll(() => tagsOf(s.api, s.ref), FIVE_SECONDS).toEqual(['tde-keep', 'tde-new']);
        expect(sent).toEqual([`PATCH /api/v1/tasks/${s.ref}`, `DELETE /api/v1/tasks/${s.ref}/tags/tde-drop`, `PUT /api/v1/tasks/${s.ref}/tags/tde-new`]);
        await s.api.dispose();
      });
    }

    test('the task page\'s Edit dialog: a tag step failing after the PATCH succeeded keeps the unsaved tag and the Description, with the fields locked while it is in flight', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `pagetagfail-${vp.name}`);
      await page.goto(`/#/t/${s.ref}`);
      await page.getByRole('group', { name: 'Task actions' }).getByRole('button', { name: 'Edit' }).click();
      const edit = page.getByRole('dialog', { name: 'Edit task' });
      const form = edit.getByTestId('edit-task-form');
      await expect(form.getByLabel('Title')).toHaveValue('Edit me', FIVE_SECONDS);
      await tagStepFailsAfterPatch(page, form, s.ref, () => page.getByTestId('task-title'));
      await expect(edit).toBeVisible();
      await form.getByRole('button', { name: 'Apply', exact: true }).click();
      await expect(form.getByTestId('dialog-error')).toHaveCount(0, FIVE_SECONDS);
      await expect(form.getByRole('button', { name: 'Apply', exact: true })).toBeDisabled();
      await expect(form.getByLabel('Description')).toHaveValue('Typed after the refusal');
      expect(await tagsOf(s.api, s.ref)).toEqual(['held-tag']);
      expect((await call<{ description: string }>(s.api, 'get', `/api/v1/tasks/${s.ref}`, undefined, 200)).description).toBe('Typed after the refusal');
      await s.api.dispose();
    });

    test('Back on the task page\'s Edit dialog asks on a dirty form and stays on the task page, and on a clean form closes the dialog only', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `pageback-${vp.name}`);
      // Reached the way a person does: the Backlog's task dialog, then Open full page.
      const preview = await openFromBacklog(page, s.ref);
      await preview.getByTestId('preview-open').click();
      await expect(page).toHaveURL(new RegExp(`#/t/${s.ref}$`));
      const openEdit = async () => {
        await page.getByRole('group', { name: 'Task actions' }).getByRole('button', { name: 'Edit' }).click();
        const dialog = page.getByRole('dialog', { name: 'Edit task' });
        await expect(dialog.getByLabel('Title')).toHaveValue('Edit me', FIVE_SECONDS);
        return dialog;
      };
      let edit = await openEdit();
      const ask = () => edit.getByRole('group', { name: 'Discard changes' });
      await edit.getByLabel('Title').fill('Dirty before Back');
      await page.goBack();
      await expect(ask()).toBeVisible(FIVE_SECONDS);
      await expect(edit).toBeVisible();
      await expect(page).toHaveURL(new RegExp(`#/t/${s.ref}$`));
      await ask().getByRole('button', { name: 'Keep editing' }).click();
      await expect(edit.getByLabel('Title')).toHaveValue('Dirty before Back');
      // Escape on the same dirty form asks too.
      await page.keyboard.press('Escape');
      await expect(ask()).toBeVisible();
      await ask().getByRole('button', { name: 'Keep editing' }).click();
      // A second Back asks again; Discard then closes the dialog and leaves the person on the task page.
      await page.goBack();
      await expect(ask()).toBeVisible(FIVE_SECONDS);
      await ask().getByRole('button', { name: 'Discard', exact: true }).click();
      await expect(edit).toHaveCount(0);
      await expect(page.getByTestId('task-title')).toHaveText('Edit me');
      await expect(page).toHaveURL(new RegExp(`#/t/${s.ref}$`));
      // Clean: Back closes the dialog at once and stays on the task page; the next Back leaves it for the Backlog.
      edit = await openEdit();
      await page.goBack();
      await expect(edit).toHaveCount(0);
      await expect(page.getByTestId('task-title')).toHaveText('Edit me');
      await expect(page).toHaveURL(new RegExp(`#/t/${s.ref}$`));
      await page.goBack();
      await expect(page).toHaveURL(new RegExp(`#/backlog\\?task=${s.ref}$`));
      // Save and close goes Back off the dialog's entry too: the next Back leaves the task page, not a stale dialog entry.
      await page.goto(`/#/t/${s.ref}`);
      edit = await openEdit();
      await edit.getByLabel('Title').fill('Saved from the page');
      await edit.getByRole('button', { name: 'Save and close' }).click();
      await expect(edit).toHaveCount(0, FIVE_SECONDS);
      await expect(page.getByTestId('task-title')).toHaveText('Saved from the page', FIVE_SECONDS);
      await page.goBack();
      await expect(page).toHaveURL(new RegExp(`#/backlog\\?task=${s.ref}$`));
      expect(await titleOf(s.api, s.ref)).toBe('Saved from the page');
      await s.api.dispose();
    });

    test('the task page\'s Edit dialog: a change through the API shows the banner on a dirty form, and updates a clean form silently', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `pagelive-${vp.name}`);
      await page.goto(`/#/t/${s.ref}`);
      await page.getByRole('group', { name: 'Task actions' }).getByRole('button', { name: 'Edit' }).click();
      const edit = page.getByRole('dialog', { name: 'Edit task' });
      const form = edit.getByTestId('edit-task-form');
      await expect(form.getByLabel('Title')).toHaveValue('Edit me', FIVE_SECONDS);
      expect((await s.api.patch(`/api/v1/tasks/${s.ref}`, { data: { title: 'Clean change' } })).status()).toBe(200);
      await expect(form.getByLabel('Title')).toHaveValue('Clean change', FIVE_SECONDS);
      await expect(form.getByTestId('edit-conflict')).toHaveCount(0);
      await form.getByLabel('Description').fill('Mine');
      expect((await s.api.patch(`/api/v1/tasks/${s.ref}`, { data: { title: 'Dirty change' } })).status()).toBe(200);
      await expect(form.getByTestId('edit-conflict')).toContainText('This task changed since you opened it', FIVE_SECONDS);
      await expect(form.getByLabel('Title')).toHaveValue('Clean change');
      await expect(form.getByLabel('Description')).toHaveValue('Mine');
      await form.getByRole('button', { name: 'Reload' }).click();
      await expect(form.getByTestId('edit-conflict')).toHaveCount(0, FIVE_SECONDS);
      await expect(form.getByLabel('Title')).toHaveValue('Dirty change');
      await expect(form.getByLabel('Description')).toHaveValue('Body text');
      await s.api.dispose();
    });

    test('the task page\'s Edit dialog shows Apply, Save and close and Cancel, and Apply keeps it open while Cancel on a dirty form asks', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `pagebuttons-${vp.name}`);
      await page.goto(`/#/t/${s.ref}`);
      await page.getByRole('group', { name: 'Task actions' }).getByRole('button', { name: 'Edit' }).click();
      const edit = page.getByRole('dialog', { name: 'Edit task' });
      await expect(edit.getByRole('button', { name: 'Apply', exact: true })).toBeDisabled();
      await expect(edit.getByRole('button', { name: 'Save and close' })).toBeDisabled();
      await expect(edit.getByRole('button', { name: 'Cancel' })).toBeEnabled();
      await edit.getByLabel('Title').fill('Applied on the page');
      await edit.getByRole('button', { name: 'Apply', exact: true }).click();
      await expect(page.getByTestId('task-title')).toHaveText('Applied on the page', FIVE_SECONDS);
      await expect(edit).toBeVisible();
      await expect(edit.getByLabel('Title')).toHaveValue('Applied on the page');
      await edit.getByLabel('Title').fill('Dirty again');
      await edit.getByRole('button', { name: 'Cancel' }).click();
      await expect(edit.getByRole('group', { name: 'Discard changes' })).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(edit).toBeVisible();
      await edit.getByRole('button', { name: 'Keep editing' }).click();
      await expect(edit.getByLabel('Title')).toHaveValue('Dirty again');
      await edit.getByRole('button', { name: 'Cancel' }).click();
      await edit.getByRole('button', { name: 'Discard', exact: true }).click();
      await expect(edit).toHaveCount(0);
      expect(await titleOf(s.api, s.ref)).toBe('Applied on the page');
      await s.api.dispose();
    });

    test('Done, Reopen and Close task in the dialog move the task, and Close asks the resolution', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `status-${vp.name}`);
      const dialog = await openFromBacklog(page, s.ref);
      const status = async () => (await call<{ status: string; resolution?: string }>(s.api, 'get', `/api/v1/tasks/${s.ref}`, undefined, 200));
      const actions = dialog.getByTestId('task-dialog-actions');
      // An open task offers Open full page, Done and Close; the lease, ask, note, check and dependency actions stay on the full page.
      await expect(dialog.getByTestId('preview-open')).toBeVisible();
      await expect(actions.getByRole('button')).toHaveText(['Done', 'Close task', 'Close']);
      for (const name of ['Reopen', 'Milestone', 'Record check', 'Add dependency', 'Post note', 'End lease', 'Answer']) await expect(dialog.getByRole('button', { name })).toHaveCount(0);

      await actions.getByRole('button', { name: 'Done', exact: true }).click();
      await expect(dialog.getByTestId('task-status')).toHaveText('done', FIVE_SECONDS);
      expect((await status()).status).toBe('done');
      await expect(actions.getByRole('button')).toHaveText(['Reopen', 'Close task', 'Close']);
      await expect(dialog.getByTestId('edit-task-form')).toBeVisible();

      await actions.getByRole('button', { name: 'Reopen', exact: true }).click();
      await expect(dialog.getByTestId('task-status')).toHaveText('open', FIVE_SECONDS);
      expect((await status()).status).toBe('open');

      await actions.getByRole('button', { name: 'Close task', exact: true }).click();
      const close = page.getByRole('dialog', { name: 'Close task' });
      await expect(close.getByLabel('Resolution')).toBeFocused();
      await close.getByLabel('Resolution').selectOption('duplicate');
      await close.getByRole('button', { name: 'Close task' }).click();
      await expect(close).toHaveCount(0);
      await expect(dialog.getByTestId('task-status')).toHaveText('closed', FIVE_SECONDS);
      expect(await status()).toMatchObject({ status: 'closed', resolution: 'duplicate' });
      await expect(actions.getByRole('button')).toHaveText(['Reopen', 'Close']);
      await expect(dialog.getByTestId('edit-readonly')).toContainText('This task is closed');

      await actions.getByRole('button', { name: 'Reopen', exact: true }).click();
      await expect(dialog.getByTestId('task-status')).toHaveText('open', FIVE_SECONDS);
      expect((await status()).status).toBe('open');
      await s.api.dispose();
    });

    test('a refused Close in the dialog shows in its confirmation, and Cancel leaves the task dialog open', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `refuse-${vp.name}`);
      const dialog = await openFromBacklog(page, s.ref);
      await dialog.getByRole('button', { name: 'Close task', exact: true }).click();
      const close = page.getByRole('dialog', { name: 'Close task' });
      await call(s.api, 'post', `/api/v1/tasks/${s.ref}/close`, { resolution: 'dropped' }, 200);
      await close.getByRole('button', { name: 'Close task' }).click();
      await expect(close.getByTestId('dialog-error')).toContainText('closed', FIVE_SECONDS);
      await expect(close).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(close).toHaveCount(0);
      await expect(dialog).toBeVisible();
      await s.api.dispose();
    });

    test('Done in the dialog over another actor\'s lease asks first and Cancel changes nothing', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `force-${vp.name}`);
      const holder = await apiAs(playwright, baseURL, `holder-${vp.name}`);
      await call(holder, 'post', '/api/v1/leases', { task: s.ref, intent: 'long refactor' }, 201);
      // A leased task is not in the Backlog, so the dialog is opened by its deep link.
      await page.goto(`/#/backlog?task=${s.ref}`);
      const dialog = dialogOf(page, s.ref);
      await expect(dialog.getByTestId('edit-task-form')).toBeVisible(FIVE_SECONDS);
      await dialog.getByRole('button', { name: 'Done', exact: true }).click();
      const confirm = page.getByRole('dialog', { name: `Mark ${s.ref} done` });
      await expect(confirm.getByTestId('dialog-body')).toContainText(`tde-holder-${vp.name} holds a live lease on this task`);
      await confirm.getByRole('button', { name: 'Cancel' }).click();
      await expect(confirm).toHaveCount(0);
      expect((await call<{ status: string }>(s.api, 'get', `/api/v1/tasks/${s.ref}`, undefined, 200)).status).toBe('open');
      await dialog.getByRole('button', { name: 'Done', exact: true }).click();
      await confirm.getByRole('button', { name: 'Mark done anyway' }).click();
      await expect(dialog.getByTestId('task-status')).toHaveText('done', FIVE_SECONDS);
      expect((await call<{ status: string }>(s.api, 'get', `/api/v1/tasks/${s.ref}`, undefined, 200)).status).toBe('done');
      await holder.dispose();
      await s.api.dispose();
    });

    test('Open full page in the dialog navigates to the task page', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `full-${vp.name}`);
      const dialog = await openFromBacklog(page, s.ref);
      await dialog.getByTestId('preview-open').click();
      await expect(page).toHaveURL(new RegExp(`#/t/${s.ref}$`));
      await expect(page.getByTestId('task-page')).toBeVisible(FIVE_SECONDS);
      await expect(page.getByRole('dialog')).toHaveCount(0);
      await s.api.dispose();
    });
  });
}
