import { expect, type APIRequestContext, type Page, type PlaywrightTestArgs } from '@playwright/test';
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

async function openFromBacklog(page: Page, ref: string) {
  await page.goto('/#/backlog');
  const tile = page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`);
  await expect(tile).toBeVisible(FIVE_SECONDS);
  await tile.getByTestId('backlog-tile-title').click();
  const dialog = dialogOf(page, ref);
  await expect(dialog.getByTestId('task-title')).toBeVisible(FIVE_SECONDS);
  await expect(dialog.getByTestId('edit-task-form')).toBeVisible(FIVE_SECONDS);
  return dialog;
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

    test('a tag typed in the dialog is sent on Save as one PUT, and the body shows the chip', async ({ page, playwright, baseURL }) => {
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
      expect(await tagsOf(s.api, s.ref), 'nothing is sent before Save').toEqual([]);
      await form.getByRole('button', { name: 'Save' }).click();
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

    test('a tag removed in the dialog is sent on Save as one DELETE, and the chip leaves the body', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `remove-${vp.name}`, { tags: ['tde-keep', 'tde-drop'] });
      const dialog = await openFromBacklog(page, s.ref);
      const deletes: string[] = [];
      page.on('request', (request) => {
        if (request.method() === 'DELETE') deletes.push(new URL(request.url()).pathname);
      });
      const form = dialog.getByTestId('edit-task-form');
      await form.locator('[data-testid=edit-tag][data-tag=tde-drop]').getByTestId('edit-tag-remove').click();
      await expect(form.getByTestId('edit-tag')).toHaveText([/^tde-keep/]);
      await form.getByRole('button', { name: 'Save' }).click();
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
      await expect(form.getByRole('button', { name: 'Save' })).toHaveCount(0);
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
      await expect(form.getByRole('button', { name: 'Save' })).toHaveCount(0);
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
      await edit.getByRole('button', { name: 'Save' }).click();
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
      await watchEdit.getByRole('button', { name: 'Save' }).click();
      await expect(watchEdit).toHaveCount(0);
      expect((await call<{ cadence_seconds: number }>(s.api, 'get', `/api/v1/tasks/${watch}`, undefined, 200)).cadence_seconds).toBe(7200);
      await s.api.dispose();
    });
  });
}
