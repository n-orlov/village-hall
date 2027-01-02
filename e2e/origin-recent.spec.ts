import { expect, type APIRequestContext } from '@playwright/test';
import { test } from './fixtures';
import { openFold } from './now';
import { forgetOrigin } from './store';
import { logicViewports } from './viewports';

// The origin on Now's Recently touched rows (PRD R13, SPEC 11). Each row shows the task's last event; the row says
// "via <origin>" exactly when that event's own origin is set and is not its actor, whatever the actor's origin is now.
// The seed gives the display all three cases, each as the last event of its own task: an agent acting through a key the
// signed-in operator owns (differing), an agent whose events have no origin, as data older than key owners has (null),
// and the operator's own write (origin equal to the actor). A fourth task makes the point about "whatever the actor's
// origin is now": the owned key's agent writes once more, that event and the actor lose their origin in the store, and
// the first task's row, whose last event was written earlier, still says "via <operator>".
const FIVE_SECONDS = { timeout: 5000 };

type NowRecent = { task: { task: string }; last_event: { actor: { handle: string }; origin?: string } };

async function post<T = Record<string, never>>(api: APIRequestContext, path: string, data: object, status: number): Promise<T> {
  const response = await api.post(path, { data });
  expect(response.status(), `${path} ${await response.text()}`).toBe(status);
  return (await response.json()) as T;
}

const squash = (text: string | null) => (text ?? '').replace(/\s+/g, ' ').trim();

for (const vp of logicViewports) {
  test.describe(`${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size });

    test('Recently touched says via <origin> from the last event itself: differing, equal and null', async ({ page, playwright, baseURL }) => {
      const keyName = `e2e-originrecent-${vp.name}-key`;
      const owned = `e2e-originrecent-${vp.name}-owned`;
      const plain = `e2e-originrecent-${vp.name}-plain`;
      const slug = `e2e-originrecent-${vp.name}`;
      await page.goto('/');
      const operator = (await (await page.request.get('/auth/session')).json()).actor as string;
      expect(operator).not.toBe('');

      await page.goto('/#/settings/keys');
      await page.getByRole('button', { name: 'New API key' }).click();
      const dialog = page.getByRole('dialog', { name: 'New API key' });
      await dialog.getByLabel('Name').fill(keyName);
      await dialog.getByRole('button', { name: 'Create key' }).click();
      const ownedKey = (await page.getByTestId('new-key-value').textContent()) ?? '';
      expect(ownedKey).toMatch(/^brd_/);
      const viaOwned = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${ownedKey}`, 'Board-Actor': owned } });
      const viaPlain = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': plain } });

      await post(viaPlain, '/api/v1/initiatives', { slug, title: `Origin on Now ${vp.name}` }, 201);
      const differing = (await post<{ ref: string }>(viaOwned, '/api/v1/tasks', { initiative: slug, title: 'Differing origin' }, 201)).ref;
      const nullOrigin = (await post<{ ref: string }>(viaPlain, '/api/v1/tasks', { initiative: slug, title: 'Null origin' }, 201)).ref;
      const equal = (await post<{ ref: string }>(viaPlain, '/api/v1/tasks', { initiative: slug, title: 'Equal origin' }, 201)).ref;
      const later = (await post<{ ref: string }>(viaOwned, '/api/v1/tasks', { initiative: slug, title: 'Origin cleared later' }, 201)).ref;
      forgetOrigin(plain);
      // The owned key's agent writes again, and that write loses its origin: the agent's own is now none.
      await post(viaOwned, `/api/v1/tasks/${later}/milestones`, { summary: 'with no origin' }, 200);
      forgetOrigin(owned, 'milestone');
      const actorNow = ((await (await page.request.get('/api/v1/actors')).json()) as { items: { handle: string; origin?: string }[] }).items.find((a) => a.handle === owned);
      expect(actorNow?.origin).toBeUndefined();

      // The operator's own write, as the last event of the "equal" task.
      await page.goto(`/#/t/${equal}`);
      await page.getByRole('button', { name: 'Milestone' }).click();
      const mile = page.getByRole('dialog', { name: 'Record milestone' });
      await mile.getByLabel('Summary').fill(`milestone by ${operator}`);
      await mile.getByRole('button', { name: 'Record milestone' }).click();
      await expect(mile).toHaveCount(0, FIVE_SECONDS);

      const now = (await (await page.request.get('/api/v1/attention/now?window=8h')).json()) as { recent: NowRecent[] };
      const byTask = Object.fromEntries(now.recent.map((r) => [r.task.task, r.last_event]));
      expect(byTask[differing]).toMatchObject({ actor: { handle: owned }, origin: operator });
      expect(byTask[nullOrigin]).toMatchObject({ actor: { handle: plain } });
      expect(byTask[nullOrigin].origin).toBeUndefined();
      expect(byTask[equal]).toMatchObject({ actor: { handle: operator }, origin: operator });
      expect(byTask[later]).toMatchObject({ actor: { handle: owned } });
      expect(byTask[later].origin).toBeUndefined();

      await page.goto('/#/now');
      await openFold(page, 'recent');
      const row = (ref: string) => page.locator(`[data-testid=recent-row][data-task="${ref}"]`);
      await expect(row(differing)).toBeVisible(FIVE_SECONDS);
      const lastOf = async (ref: string) => squash(await row(ref).getByTestId('recent-last').textContent());
      expect(await lastOf(differing)).toMatch(new RegExp(`^task_created by ${owned} via ${operator} `));
      expect(await lastOf(nullOrigin)).not.toContain('via');
      expect(await lastOf(equal)).not.toContain('via');
      expect(await lastOf(equal)).toContain(`by ${operator} `);
      expect(await lastOf(later)).not.toContain('via');

      // Every row of the list says via exactly as its own event's origin and actor ask, without the Actors page's origin.
      const rows = await page.getByTestId('recent-row').evaluateAll((els) => els.map((el) => [el.getAttribute('data-task') ?? '', el.querySelector('[data-testid=recent-last]')?.textContent ?? ''] as const));
      for (const [ref, text] of rows) {
        const e = byTask[ref];
        if (e === undefined) continue;
        const want = e.origin !== undefined && e.origin !== e.actor.handle ? ` via ${e.origin} ` : null;
        if (want === null) expect(squash(text), ref).not.toMatch(/ via /);
        else expect(squash(text), ref).toContain(want);
      }
      await viaOwned.dispose();
      await viaPlain.dispose();
    });
  });
}
