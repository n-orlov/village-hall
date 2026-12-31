import { DatabaseSync } from 'node:sqlite';
import { join } from 'node:path';
import AxeBuilder from '@axe-core/playwright';
import { expect, type APIRequestContext, type Page, type PlaywrightTestArgs } from '@playwright/test';
import { test as base } from './fixtures';
import { expectInitiatives } from './chips';
import { band, items, showAllBands } from './now';

// R9/R12: axe-core over every view and dialog/sheet, at the phone and the desktop viewport, in the light and the dark
// theme. `states` holds the 22 earlier states (the Now view over an open ask and a conflict, its Answer sheet, the Notes view with a body expanded and its Post note sheet, among them); R12 adds PHASE1_STATES, the finite list of the Phase 1 views `#/tasks`,
// `#/i/<slug>` and `#/t/<ref>` and the 9 dialogs edit initiative, close initiative, new task, edit task, close task,
// milestone, record check, add dependency and end lease, over a seeded watch task with links, a milestone, a check, an
// expired and a live lease, a blocking ask, a note with its body expanded, a blocker, a dependent and a conflict. R13 adds PHASE2_STATES, the 2 views `#/now` (all five sections filled) and `#/notes` and the six dialogs answer ask, withdraw ask, post note, close from attention, acknowledge (its confirmation sheet) and record check from attention, and the live indicator reading live, offline and reconnecting. The 34 earlier states and these 8 + 3 = 11 make 45 x 2 viewports x 2 themes = 180 scans. R12 (Phase 3) adds PHASE3_STATES, the finite list of 20 states: the views `#/timeline` (also with a focused initiative label and with a focused task label), `#/actors` and `#/archive`, the Needs attention sections of the Tasks view and the initiative page, the Stranded panel, the attention chip, badges and navigation badge, the three new dialogs (acknowledge on the task page, archive Reopen, force-done confirm) and the sorted Initiatives, Tasks, initiative page Tasks, API keys, Actors and Archive tables; they run at the phone and the desktop viewport in both themes. WIDE_STATES scans the Tasks view, the task page, the initiative page and Attention at 2560x1080 in both themes. No
// rule is disabled and no element is excluded; a serious or critical violation fails the scan with the rule, the
// elements and the contrast data named. Signs in through the mock provider, so no API key rides along.
const test = base;

const viewports = [
  { name: 'phone', size: { width: 390, height: 844 } },
  { name: 'desktop', size: { width: 1440, height: 900 } },
] as const;
const themes = ['light', 'dark'] as const;
/** The dark pass's rules: axe's two colour rules. The light pass is unrestricted. */
const DARK_PASS_RULES = ['color-contrast', 'link-in-text-block'];

/** Wait until every running animation or transition has finished, so a scan never reads a mid-fade colour. */
const settle = (page: Page) =>
  page.evaluate(() => Promise.all(document.getAnimations().map((a) => a.finished.catch(() => undefined))).then(() => undefined));

async function scan(page: Page, effectiveTheme: string, impacts: readonly string[] = ['serious', 'critical']) {
  await expect(page.locator('html')).toHaveAttribute('data-theme', effectiveTheme);
  await settle(page);
  // The light pass runs the full axe rule set; the dark pass runs the colour rules only (R9 g): the other rules read the
  // DOM, which the theme does not change, so the light pass of the same state already covers them.
  const { violations } =
    effectiveTheme === 'dark'
      ? await new AxeBuilder({ page }).withRules(DARK_PASS_RULES).analyze()
      : await new AxeBuilder({ page }).analyze();
  const blocking = violations.filter((v) => impacts.includes(v.impact ?? ''));
  const report = blocking.map((v) => ({
    rule: v.id,
    impact: v.impact,
    help: v.help,
    nodes: v.nodes.map((n) => ({ target: n.target, summary: n.failureSummary })),
  }));
  expect(report, 'serious or critical axe violations').toEqual([]);
}

/** The one page load of the states that start from the Initiatives view. */
const openInitiatives = async (page: Page) => {
  await page.goto('/#/initiatives');
  await expect(page.getByTestId('initiative-row').first()).toBeVisible();
};

type State = { name: string; open: (page: Page) => Promise<void> };

const states: State[] = [
  {
    name: 'Now view',
    open: async (page) => {
      await showAllBands(page);
      await page.goto('/#/now?initiative=e2e-a11y');
      await expect(page.getByTestId('copy-way-back').first()).toBeVisible();
      await expect(items(page, 'conflicts')).toHaveCount(1);
    },
  },
  {
    name: 'Answer sheet',
    open: async (page) => {
      await page.goto('/#/now?initiative=e2e-a11y');
      await page.getByTestId('action-answer').first().click();
      await expect(page.getByRole('dialog')).toBeVisible();
      await expect(page.getByTestId('answer-question')).toContainText('Is the page readable?');
    },
  },
  {
    name: 'Notes view',
    open: async (page) => {
      await page.goto('/#/notes?initiative=e2e-a11y');
      await expect(page.getByTestId('notes-list').getByTestId('note')).toHaveCount(1);
      await page.getByRole('button', { name: /Show body of/ }).click();
      await expect(page.getByTestId('note-body')).toBeVisible();
    },
  },
  {
    name: 'Post note sheet',
    open: async (page) => {
      await page.goto('/#/notes?initiative=e2e-a11y');
      await page.getByTestId('notes-view').getByRole('button', { name: 'Post note' }).click();
      await expect(page.getByRole('dialog', { name: 'Post note' })).toBeVisible();
    },
  },
  {
    name: 'Initiatives view',
    open: async (page) => {
      await openInitiatives(page);
    },
  },
  {
    name: 'Initiative page',
    open: async (page) => {
      await openInitiatives(page);
      await page.getByTestId('initiative-row').locator('[data-testid=initiative-link]').getByText('Accessibility').click();
      await expect(page.locator('[data-testid=task-row], [data-testid=needs-row]')).toHaveCount(1); // the task is in Needs attention or the table
      await expect(page.getByTestId('initiative-description').getByRole('link')).toHaveCount(1);
    },
  },
  {
    name: 'edit-initiative sheet',
    open: async (page) => {
      await openInitiatives(page);
      await page.getByTestId('initiative-row').locator('[data-testid=initiative-link]').getByText('Accessibility').click();
      await page.getByRole('button', { name: 'Edit' }).click();
      await expect(page.getByRole('dialog', { name: 'Edit initiative' })).toBeVisible();
    },
  },
  {
    name: 'close-initiative sheet',
    open: async (page) => {
      await openInitiatives(page);
      await page.getByTestId('initiative-row').locator('[data-testid=initiative-link]').getByText('Accessibility').click();
      await page.getByRole('button', { name: 'Close', exact: true }).click();
      await expect(page.getByRole('dialog', { name: 'Close initiative' })).toBeVisible();
    },
  },
  {
    name: 'Tasks view',
    open: async (page) => {
      await page.goto('/#/tasks?initiative=e2e-a11y');
      await expect(page.locator('[data-testid=task-row], [data-testid=needs-row]').first()).toBeVisible();
    },
  },
  {
    name: 'Tasks view with the Now panel open and a conflict',
    open: async (page) => {
      await page.goto('/#/tasks?initiative=e2e-a11y');
      await expect(page.locator('[data-testid=task-row], [data-testid=needs-row]').first()).toBeVisible();
      // The toggle (phone only) can draw after the rows do, so the open is repeated until the conflict row is on show,
      // inside the same 10 s the plain expect had, instead of deciding from one snapshot taken before the toggle exists.
      const toggle = page.getByTestId('now-toggle');
      await expect(async () => {
        if ((await toggle.isVisible()) && (await toggle.getAttribute('aria-expanded')) !== 'true') await toggle.click();
        await expect(page.locator('[data-testid=now-conflict][data-resource="repo:a11y"]')).toBeVisible({ timeout: 500 });
      }).toPass({ timeout: 10_000 });
    },
  },
  {
    name: 'new-task sheet',
    open: async (page) => {
      await page.goto('/#/tasks?initiative=e2e-a11y');
      await expect(page.locator('[data-testid=task-row], [data-testid=needs-row]').first()).toBeVisible();
      await page.getByRole('button', { name: 'New task' }).locator('visible=true').click();
      const dialog = page.getByRole('dialog', { name: 'New task' });
      await expect(dialog).toBeVisible();
      await dialog.getByLabel('Kind').selectOption('watch'); // the longest form: the cadence field shows
      await expect(dialog.getByLabel('Cadence')).toBeVisible();
      await dialog.getByLabel('Find an open task').fill('scan');
      await expect(dialog.getByTestId('blocker-options')).toBeVisible();
    },
  },
  {
    name: 'task page',
    open: async (page) => {
      await page.goto('/#/t/e2e-a11y-1');
      await expect(page.getByTestId('task-title')).toHaveText('Scan the page');
      await expect(page.getByRole('button', { name: /^End lease L\d+$/ })).toBeVisible(); // the live lease and its End lease button
    },
  },
  {
    name: 'task page with a conflict',
    open: async (page) => {
      await page.goto('/#/t/e2e-a11y-1');
      await expect(page.getByTestId('task-title')).toHaveText('Scan the page');
      await expect(page.getByTestId('conflict')).toHaveCount(1);
    },
  },
  {
    name: 'add-dependency sheet',
    open: async (page) => {
      await page.goto('/#/t/e2e-a11y-1');
      await expect(page.getByTestId('task-title')).toHaveText('Scan the page');
      await page.getByRole('button', { name: 'Add dependency' }).click();
      const dialog = page.getByRole('dialog', { name: 'Add dependency' });
      await expect(dialog).toBeVisible();
      await dialog.getByLabel('Find an open task').fill('possible blocker');
      await expect(dialog.getByTestId('dep-options')).toBeVisible();
    },
  },
  {
    name: 'milestone sheet',
    open: async (page) => {
      await page.goto('/#/t/e2e-a11y-1');
      await expect(page.getByTestId('task-title')).toHaveText('Scan the page');
      await page.getByRole('button', { name: 'Milestone' }).click();
      const dialog = page.getByRole('dialog', { name: 'Record milestone' });
      await expect(dialog).toBeVisible();
      await dialog.getByRole('button', { name: 'Record milestone' }).click(); // the refusal shows in the sheet
      await expect(dialog.getByTestId('dialog-error')).toBeVisible();
    },
  },
  {
    name: 'end-lease sheet',
    open: async (page) => {
      await page.goto('/#/t/e2e-a11y-1');
      await expect(page.getByTestId('task-title')).toHaveText('Scan the page');
      await page.getByRole('button', { name: /^End lease L\d+$/ }).click();
      await expect(page.getByRole('dialog', { name: 'End lease' })).toBeVisible();
    },
  },
  {
    name: 'Settings -> API keys view',
    open: async (page) => {
      await page.goto('/#/settings/keys');
      await expect(page.getByTestId('key-row').first()).toBeVisible();
    },
  },
  {
    name: 'Signed out view',
    open: async (page) => {
      await openInitiatives(page);
      await page.getByRole('button', { name: 'Account menu' }).click();
      await page.getByRole('dialog', { name: 'Account' }).getByRole('button', { name: 'Sign out' }).click();
      await expect(page).toHaveURL(/#\/signed-out$/);
      await expect(page.getByTestId('signed-out')).toBeVisible();
    },
  },
  {
    name: 'new-initiative sheet',
    open: async (page) => {
      await openInitiatives(page);
      await page.getByRole('button', { name: 'New initiative' }).locator('visible=true').click();
      await expect(page.getByRole('dialog', { name: 'New initiative' })).toBeVisible();
    },
  },
  {
    name: 'new-key sheet',
    open: async (page) => {
      await page.goto('/#/settings/keys');
      await expect(page.getByTestId('key-row').first()).toBeVisible();
      await page.getByRole('button', { name: 'New API key' }).locator('visible=true').click();
      await expect(page.getByRole('dialog', { name: 'New API key' })).toBeVisible();
    },
  },
  {
    name: 'revoke confirmation',
    open: async (page) => {
      await page.goto('/#/settings/keys');
      await expect(page.getByTestId('key-row').first()).toBeVisible();
      await page.getByTestId('key-row').getByRole('button', { name: 'Revoke' }).locator('visible=true').first().click();
      await expect(page.getByRole('dialog', { name: 'Revoke API key' })).toBeVisible();
    },
  },
  {
    name: 'account menu',
    open: async (page) => {
      await openInitiatives(page);
      await page.getByRole('button', { name: 'Account menu' }).click();
      await expect(page.getByRole('dialog', { name: 'Account' })).toBeVisible();
    },
  },
];

// ---- Phase 1 (R12) -------------------------------------------------------------------------------------------------

const P1_SLUG = 'e2e-a11y-p1';
const P1_RESOURCE = 'repo:a11y-p1';

type Seed = { watch: string; blocker: string; lease: string };
let seeded: Promise<Seed> | undefined;

async function apiContext(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, actor = 'playwright') {
  return playwright.request.newContext({
    baseURL,
    extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': actor },
  });
}

async function send(api: APIRequestContext, path: string, data: object, status: number) {
  const res = await api.post(path, { data });
  expect(res.status(), `${path} ${await res.text()}`).toBe(status);
  return (await res.json()) as Record<string, any>; // eslint-disable-line @typescript-eslint/no-explicit-any -- seed responses are read for one field each
}

// Runs a lease out the way the Go scenarios do: its expiry moves into the past in the e2e store, then an API read expires it.
async function expireLease(api: APIRequestContext, ref: string) {
  const db = new DatabaseSync(join(process.env.E2E_WORK!, 'board.db'));
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    const changed = db.prepare('UPDATE leases SET expires_at = ? WHERE n = ?').run(Date.now() - 30_000, Number(ref.slice(1)));
    expect(changed.changes).toBe(1);
  } finally {
    db.close();
  }
  expect((await api.get('/api/v1/leases?state=expired')).status()).toBe(200);
}

// One initiative with a watch task (the subject: a link, a blocker, a dependent, a milestone, a check, an expired lease and a
// live lease) and a second actor holding the same resource on the dependent, so the views show a conflict.
async function seedPhase1(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined): Promise<Seed> {
  const api = await apiContext(playwright, baseURL);
  const other = await apiContext(playwright, baseURL, 'a11y-p1-other');
  const created = await api.post('/api/v1/initiatives', {
    data: { slug: P1_SLUG, title: 'Phase 1 axe sweep', description: '## Scope\n\nSee [the docs](https://example.com/docs).', tags: ['a11y', 'axe'] },
  });
  expect([201, 409], `seed ${P1_SLUG}: ${created.status()}`).toContain(created.status());
  const task = async (title: string, extra: object = {}) => (await send(api, '/api/v1/tasks', { initiative: P1_SLUG, title, ...extra }, 201)).ref as string;
  const watch = await task('A11y watch', {
    kind: 'watch',
    cadence_seconds: 900,
    description: 'A watch task to scan.\n\n- one\n- two with [a link](https://example.com/x)',
    external_refs: [{ label: 'PR', url: 'https://example.com/pr/1' }],
  });
  const blocker = await task('A11y p1 blocker');
  const dependent = await task('A11y p1 dependent');
  await send(api, `/api/v1/tasks/${watch}/deps/${blocker}`, {}, 200);
  await send(api, `/api/v1/tasks/${dependent}/deps/${watch}`, {}, 200);
  await send(api, `/api/v1/tasks/${watch}/milestones`, { summary: 'Halfway there' }, 200);
  await send(api, `/api/v1/tasks/${watch}/checks`, { summary: 'Nothing changed' }, 200);
  const old = await send(api, '/api/v1/leases', { task: watch, intent: 'first try', resources: [P1_RESOURCE] }, 201);
  await expireLease(api, old.lease.ref);
  const live = await send(api, '/api/v1/leases', { task: watch, intent: 'second try', resources: [P1_RESOURCE, 'repo:a11y-p1-b'] }, 201);
  await send(other, '/api/v1/leases', { task: dependent, intent: 'also here', resources: [P1_RESOURCE] }, 201);
  await send(api, '/api/v1/asks', { task: watch, question: 'Keep watching?', details: 'Say **yes** or no.', options: ['yes', 'no'], mode: 'poll', blocking: true }, 201);
  await send(api, '/api/v1/notes', { task: watch, summary: 'A note with a body', body: 'The **body** of the note.', resource: 'host:a11y' }, 201);
  await api.dispose();
  await other.dispose();
  return { watch, blocker, lease: live.lease.ref as string };
}

// A visible button of the page: on the phone the action bar sits above the tab bar.
const button = (page: Page, name: string | RegExp, exact = false) => page.getByRole('button', { name, exact }).locator('visible=true').first();

const openDialog = async (page: Page, name: string) => {
  const dialog = page.getByRole('dialog', { name });
  await expect(dialog).toBeVisible();
  return dialog;
};

const taskPage = async (page: Page, seed: Seed) => {
  await page.goto(`/#/t/${seed.watch}`);
  await expect(page.getByTestId('task-title')).toHaveText('A11y watch');
  await expect(page.getByTestId('lease')).toHaveCount(1);
  await expect(page.getByTestId('expired-lease')).toHaveCount(1);
  await expect(page.getByTestId('conflict').first()).toBeVisible(); // the second actor holds the same resource
  await expect(page.getByTestId('blocked-reason')).toContainText('Keep watching?'); // the blocking ask and the note are on the page
  await page.getByRole('button', { name: /Show body of/ }).click();
  await expect(page.getByTestId('note-body')).toBeVisible();
};

const initiativePage = async (page: Page) => {
  await page.goto(`/#/i/${P1_SLUG}`);
  await expect(page.getByTestId('initiative-title')).toHaveText('Phase 1 axe sweep');
};

type Phase1State = { name: string; open: (page: Page, seed: Seed) => Promise<void> };

// The finite list of Phase 1 states this spec scans: 3 views and 9 dialogs.
const PHASE1_STATES: Phase1State[] = [
  {
    name: 'view #/tasks',
    open: async (page, seed) => {
      await page.goto(`/#/tasks?initiative=${P1_SLUG}`);
      await expect(page.locator(`[data-testid=task-row][data-ref=${seed.watch}], [data-testid=needs-row][data-ref=${seed.watch}]`)).toBeVisible();
    },
  },
  {
    name: 'view #/i/<slug>',
    open: async (page, seed) => {
      await initiativePage(page);
      await expect(page.locator(`[data-testid=task-row][data-ref=${seed.watch}], [data-testid=needs-row][data-ref=${seed.watch}]`)).toBeVisible();
    },
  },
  { name: 'view #/t/<ref>', open: taskPage },
  {
    name: 'dialog edit initiative',
    open: async (page) => {
      await initiativePage(page);
      await button(page, 'Edit', true).click();
      await openDialog(page, 'Edit initiative');
    },
  },
  {
    name: 'dialog close initiative',
    open: async (page) => {
      await initiativePage(page);
      await button(page, 'Close', true).click();
      await openDialog(page, 'Close initiative');
    },
  },
  {
    name: 'dialog new task',
    open: async (page, seed) => {
      await page.goto(`/#/tasks?initiative=${P1_SLUG}`);
      await expect(page.locator(`[data-testid=task-row][data-ref=${seed.watch}], [data-testid=needs-row][data-ref=${seed.watch}]`)).toBeVisible();
      await button(page, 'New task').click();
      const dialog = await openDialog(page, 'New task');
      await dialog.getByLabel('Kind').selectOption('watch'); // the longest form: the cadence field shows
      await expect(dialog.getByLabel('Cadence')).toBeVisible();
      await dialog.getByLabel('Find an open task').fill(seed.blocker);
      await dialog.getByTestId('blocker-options').getByRole('button').first().click(); // a chosen blocker has its remove button
      await expect(dialog.getByTestId('blockers')).toBeVisible();
      await dialog.getByLabel('Link label').fill('PR');
      await dialog.getByLabel('Link URL').fill('https://example.com/1');
      await dialog.getByRole('button', { name: 'Add link' }).click();
      await expect(dialog.getByTestId('links')).toBeVisible();
    },
  },
  {
    name: 'dialog edit task',
    open: async (page, seed) => {
      await taskPage(page, seed);
      await button(page, 'Edit', true).click();
      await openDialog(page, 'Edit task');
    },
  },
  {
    name: 'dialog close task',
    open: async (page, seed) => {
      await taskPage(page, seed);
      await button(page, 'Close', true).click();
      await openDialog(page, 'Close task');
    },
  },
  {
    name: 'dialog milestone',
    open: async (page, seed) => {
      await taskPage(page, seed);
      await button(page, 'Milestone', true).click();
      const dialog = await openDialog(page, 'Record milestone');
      await dialog.getByRole('button', { name: 'Record milestone' }).click(); // the refusal shows in the sheet
      await expect(dialog.getByTestId('dialog-error')).toBeVisible();
    },
  },
  {
    name: 'dialog record check',
    open: async (page, seed) => {
      await taskPage(page, seed);
      await button(page, 'Record check', true).click();
      await openDialog(page, 'Record check');
    },
  },
  {
    name: 'dialog add dependency',
    open: async (page, seed) => {
      await taskPage(page, seed);
      await button(page, 'Add dependency', true).click();
      const dialog = await openDialog(page, 'Add dependency');
      await dialog.getByLabel('Find an open task').fill(P1_SLUG);
      await expect(dialog.getByTestId('dep-options')).toBeVisible();
    },
  },
  {
    name: 'dialog end lease',
    open: async (page, seed) => {
      await taskPage(page, seed);
      await button(page, `End lease ${seed.lease}`, true).click();
      await openDialog(page, 'End lease');
    },
  },
];

// ---- Phase 2 (R13) -------------------------------------------------------------------------------------------------

const P2_SLUG = 'e2e-a11y-p2';
const P2_RESOURCE = 'repo:a11y-p2';
const P2_ACTOR = 'a11y-p2-a';
const P2_HOLDER = 'a11y-p2-b';

type Seed2 = { ask: string; doneTask: string; watch: string; note: string };
let seeded2: Promise<Seed2> | undefined;

async function actorApi(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, actor: string) {
  return playwright.request.newContext({
    baseURL,
    extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': actor, 'Board-Actor-Way-Back': `ralphctl status ${actor}` },
  });
}

// One initiative with one item in each of the five Attention sections (an open blocking ask with options, a done task, an expired
// lease, an overdue watch and a conflict between two actors) and a note on a task, on the initiative and as a broadcast.
async function seedPhase2(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined): Promise<Seed2> {
  const a = await actorApi(playwright, baseURL, P2_ACTOR);
  const b = await actorApi(playwright, baseURL, P2_HOLDER);
  // A 409 is a second seeding by a worker the runner restarted after a failure: the initiative stays, its items are made again.
  const created = await a.post('/api/v1/initiatives', { data: { slug: P2_SLUG, title: 'Phase 2 axe sweep', tags: ['a11y'] } });
  expect([201, 409], `seed ${P2_SLUG}: ${created.status()}`).toContain(created.status());
  const task = async (title: string, extra: object = {}) => (await send(a, '/api/v1/tasks', { initiative: P2_SLUG, title, ...extra }, 201)).ref as string;

  const askTask = await task('A11y p2 ask subject');
  const ask = (await send(a, '/api/v1/asks', { question: 'Is this readable?', details: 'Scan it.', options: ['Yes', 'No', 'Maybe'], task: askTask, mode: 'poll', blocking: true }, 201)).ref as string;
  const doneTask = await task('A11y p2 done');
  await send(a, `/api/v1/tasks/${doneTask}/done`, {}, 200);
  const leaseTask = await task('A11y p2 lease');
  const old = await send(a, '/api/v1/leases', { task: leaseTask, intent: 'will expire', resources: ['repo:a11y-p2-old'] }, 201);
  await expireLease(a, old.lease.ref);
  const watch = await task('A11y p2 watch', { kind: 'watch', cadence_seconds: 900, next_check_at: '2020-01-01T00:00:00Z' });
  const first = await task('A11y p2 first holder');
  const second = await task('A11y p2 second holder');
  await send(a, '/api/v1/leases', { task: first, intent: 'holding', resources: [P2_RESOURCE] }, 201);
  await send(b, '/api/v1/leases', { task: second, intent: 'also holding', resources: [P2_RESOURCE] }, 201);

  const onTask = (await send(a, '/api/v1/notes', { task: askTask, summary: 'A note on the task', body: 'Body of the **note**.' }, 201)).ref as string;
  await send(a, '/api/v1/notes', { initiative: P2_SLUG, summary: 'A note on the initiative', body: 'More body.' }, 201);
  await send(a, '/api/v1/notes', { summary: 'A broadcast', body: 'To everyone.', resource: P2_RESOURCE }, 201);
  await a.dispose();
  await b.dispose();
  return { ask, doneTask, watch, note: onTask };
}

// The item that names `text` as a whole ref: `A1` is not `A11`, nor the "A11" inside "A11y" or "e2e-a11y-p2-1" inside "...-p2-10".
const attentionItem = (page: Page, text: string) =>
  page.getByTestId('attention-item').filter({ hasText: new RegExp(`(?<![\\w-])${text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}(?![\\w-])`) });

const openAttention = async (page: Page, seed: Seed2) => {
  await showAllBands(page);
  await page.goto(`/#/now?initiative=${P2_SLUG}`);
  await expect(page.getByTestId('band-count')).toHaveCount(4);
  await expect(attentionItem(page, seed.ask)).toBeVisible();
};

type Phase2State = { name: string; open: (page: Page, seed: Seed2, api: APIRequestContext) => Promise<void> };

// The finite list of Phase 2 states this spec scans: 2 views and the six dialogs. Acknowledge's state is its confirmation
// sheet, opened over a lease of its own.
const PHASE2_STATES: Phase2State[] = [
  {
    name: 'view #/now',
    open: async (page, seed) => {
      await openAttention(page, seed);
      for (const key of ['open_asks', 'done_not_closed', 'expired_leases', 'overdue_watches', 'conflicts'] as const) {
        await expect(items(page, key).first()).toBeVisible();
      }
      await expect(page.getByTestId('copy-way-back').first()).toBeVisible();
    },
  },
  {
    name: 'view #/notes',
    open: async (page, seed) => {
      await page.goto(`/#/notes?initiative=${P2_SLUG}`);
      await expect(page.getByTestId('notes-list').getByTestId('note').first()).toBeVisible();
      await page.getByRole('button', { name: `Show body of ${seed.note}` }).click();
      await expect(page.getByTestId('note-body').first()).toBeVisible();
    },
  },
  {
    name: 'dialog answer ask',
    open: async (page, seed) => {
      await openAttention(page, seed);
      await attentionItem(page, seed.ask).getByRole('button', { name: `Answer ${seed.ask}` }).click();
      const dialog = await openDialog(page, `Answer ${seed.ask}`);
      await expect(page.getByTestId('answer-option')).toHaveCount(3);
      await dialog.getByRole('textbox', { name: 'Answer' }).fill('Yes');
    },
  },
  {
    name: 'dialog withdraw ask',
    open: async (page, seed) => {
      await openAttention(page, seed);
      await attentionItem(page, seed.ask).getByRole('button', { name: `Withdraw ${seed.ask}` }).click();
      await openDialog(page, `Withdraw ${seed.ask}`);
    },
  },
  {
    name: 'dialog post note',
    open: async (page) => {
      await page.goto(`/#/notes?initiative=${P2_SLUG}`);
      await expect(page.getByTestId('notes-list').getByTestId('note').first()).toBeVisible();
      await button(page, 'Post note', true).click();
      await openDialog(page, 'Post note');
    },
  },
  {
    name: 'dialog close from attention',
    open: async (page, seed) => {
      await openAttention(page, seed);
      await attentionItem(page, seed.doneTask).getByRole('button', { name: `Close ${seed.doneTask}` }).click();
      await openDialog(page, 'Close task');
    },
  },
  {
    name: 'dialog acknowledge',
    open: async (page, seed, api) => {
      // Each scan opens the confirmation over an expired lease of its own, so no other state depends on it.
      const task = (await send(api, '/api/v1/tasks', { initiative: P2_SLUG, title: 'A11y p2 acknowledged lease' }, 201)).ref as string;
      const lease = (await send(api, '/api/v1/leases', { task, intent: 'to acknowledge', resources: ['repo:a11y-p2-ack'] }, 201)).lease.ref as string;
      await expireLease(api, lease);
      await openAttention(page, seed);
      await attentionItem(page, lease).getByRole('button', { name: `Acknowledge ${lease}` }).click();
      await openDialog(page, `Acknowledge ${lease}`);
    },
  },
  {
    name: 'dialog record check from attention',
    open: async (page, seed) => {
      await openAttention(page, seed);
      await attentionItem(page, seed.watch).getByRole('button', { name: `Record check ${seed.watch}` }).click();
      await openDialog(page, 'Record check');
    },
  },
];

// ---- Phase 3 (R12) -------------------------------------------------------------------------------------------------

const P3_SLUG = 'e2e-a11y-p3';
const P3_CLOSED_SLUG = 'e2e-a11y-p3-closed';
const P3_ACTOR = 'a11y-p3-a';
const P3_HOLDER = 'a11y-p3-b';

type Seed3 = { stranded: string; lease: string; done: string; held: string; forced: string; closed: string };
let seeded3: Promise<Seed3> | undefined;

// One initiative with a stranded task (an expired lease nobody acknowledged), a done task, a task with an open ask under a live lease,
// a task under another actor's live lease (so Done asks first) and a task closed as superseded; a second initiative, closed, for the Archive.
async function seedPhase3(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined): Promise<Seed3> {
  const a = await actorApi(playwright, baseURL, P3_ACTOR);
  const b = await actorApi(playwright, baseURL, P3_HOLDER);
  // A 409 is a second seeding by a worker the runner restarted after a failure: the initiatives stay, their items are made again.
  for (const slug of [P3_SLUG, P3_CLOSED_SLUG]) {
    const created = await a.post('/api/v1/initiatives', { data: { slug, title: `A11y Phase 3 ${slug}`, tags: ['a11y'] } });
    expect([201, 409], `seed ${slug}: ${created.status()}`).toContain(created.status());
  }
  const task = async (title: string) => (await send(a, '/api/v1/tasks', { initiative: P3_SLUG, title }, 201)).ref as string;

  const stranded = await task('A11y p3 stranded');
  const old = await send(a, '/api/v1/leases', { task: stranded, intent: 'will strand', resources: ['repo:a11y-p3-old'] }, 201);
  await expireLease(a, old.lease.ref);
  const done = await task('A11y p3 done');
  await send(a, `/api/v1/tasks/${done}/done`, {}, 200);
  const held = await task('A11y p3 held');
  await send(a, '/api/v1/leases', { task: held, intent: 'holding', resources: ['repo:a11y-p3'] }, 201);
  await send(a, '/api/v1/asks', { question: 'Is this readable?', task: held }, 201);
  const forced = await task('A11y p3 forced');
  await send(b, '/api/v1/leases', { task: forced, intent: 'also holding', resources: ['repo:a11y-p3-b'] }, 201);
  const closed = await task('A11y p3 closed');
  await send(a, `/api/v1/tasks/${closed}/close`, { resolution: 'superseded' }, 200);
  const closedInitiative = await a.post(`/api/v1/initiatives/${P3_CLOSED_SLUG}/close`, { data: {} });
  expect([200, 409], `close ${P3_CLOSED_SLUG}: ${closedInitiative.status()}`).toContain(closedInitiative.status());
  await a.dispose();
  await b.dispose();
  return { stranded, lease: old.lease.ref as string, done, held, forced, closed };
}

const needsRow = (page: Page, ref: string) => page.locator(`[data-testid=needs-row][data-ref="${ref}"]`);

// The table is sorted as the URL says: at the phone the Sort select holds `<column>:<dir>`, from 768 px the column's th carries aria-sort.
async function expectSorted(page: Page, column: string, dir: 'asc' | 'desc') {
  if ((page.viewportSize()?.width ?? 0) < 768) {
    await expect(page.getByTestId('sort-select')).toHaveValue(`${column}:${dir}`);
  } else {
    await expect(page.getByTestId(`sort-${column}`).locator('xpath=..')).toHaveAttribute('aria-sort', dir === 'asc' ? 'ascending' : 'descending');
  }
}

type Phase3State = { name: string; open: (page: Page, seed: Seed3) => Promise<void> };

// The Timeline of the Phase 3 seed with the focus on one of its row labels, reached by Tab from the last zoom button (`tabs`
// presses: 1 the initiative's label, 2 its first task's). vis-timeline settles its rows a moment after the first draw and a
// label focused then loses the focus, so the move is made again until it holds.
async function focusTimelineLabel(page: Page, tabs: number, selector: string) {
  await page.goto(`/#/timeline?initiative=${P3_SLUG}`);
  await expect(page.locator('.vis-labelset .vis-label.tl-task').first()).toBeVisible();
  await expectInitiatives(page, [P3_SLUG]);
  await expect(async () => {
    await page.getByTestId('zoom-in').focus();
    for (let i = 0; i < tabs; i++) await page.keyboard.press('Tab');
    await expect(page.locator(selector).first()).toBeFocused({ timeout: 500 });
  }).toPass({ timeout: 5000 });
}

// The finite list of Phase 3 states this spec scans: the 3 views, the Needs attention sections of the Tasks view and the initiative
// page, the Stranded panel, the 3 attention chips and badges, the 3 new dialogs and the 6 sorted tables.
const PHASE3_STATES: Phase3State[] = [
  {
    name: 'view #/timeline',
    open: async (page) => {
      await page.goto(`/#/timeline?initiative=${P3_SLUG}`);
      await expect(page.getByTestId('timeline-chart')).toBeVisible();
      await expect(page.getByTestId('timeline-legend')).toBeVisible(); // the legend is part of the scanned view
      await expect(page.locator('.vis-labelset .vis-label').first()).toBeVisible();
      await expectInitiatives(page, [P3_SLUG]);
    },
  },
  {
    name: 'view #/timeline with a focused initiative label',
    open: async (page) => {
      await focusTimelineLabel(page, 1, '.vis-labelset .vis-label.tl-initiative');
      await expect(page.locator('.vis-labelset .vis-label.tl-initiative').first()).toHaveAttribute('aria-expanded', 'true');
    },
  },
  {
    name: 'view #/timeline with a focused task label',
    open: async (page) => {
      await focusTimelineLabel(page, 2, '.vis-labelset .vis-label.tl-task');
    },
  },
  {
    name: 'view #/actors',
    open: async (page) => {
      await page.goto('/#/actors');
      await expect(page.locator(`[data-testid=actor-row][data-handle="${P3_ACTOR}"]`).getByTestId('actor-lease').first()).toBeVisible();
    },
  },
  {
    name: 'view #/archive',
    open: async (page, seed) => {
      await page.goto('/#/archive?window=7');
      await expect(page.locator(`[data-testid=archive-row][data-kind=task][data-ref="${seed.closed}"]`)).toBeVisible();
      await expect(page.locator(`[data-testid=archive-row][data-kind=initiative][data-ref="${P3_CLOSED_SLUG}"]`)).toBeVisible();
    },
  },
  {
    name: 'Needs attention on #/tasks',
    open: async (page, seed) => {
      await page.goto(`/#/tasks?initiative=${P3_SLUG}`);
      for (const ref of [seed.stranded, seed.done, seed.held]) await expect(needsRow(page, ref)).toBeVisible();
      await expect(needsRow(page, seed.held).getByTestId('needs-holder')).toContainText(P3_ACTOR);
    },
  },
  {
    name: 'Needs attention on #/i/<slug>',
    open: async (page, seed) => {
      await page.goto(`/#/i/${P3_SLUG}`);
      for (const ref of [seed.stranded, seed.done, seed.held]) await expect(needsRow(page, ref)).toBeVisible();
      await expect(needsRow(page, seed.held).getByTestId('needs-holder')).toContainText(P3_ACTOR);
    },
  },
  {
    name: 'Stranded panel on #/t/<ref>',
    open: async (page, seed) => {
      await page.goto(`/#/t/${seed.stranded}`);
      const panel = page.getByTestId('stranded-panel');
      await expect(panel).toBeVisible();
      await expect(panel.getByTestId('stranded-holder')).toHaveText(P3_ACTOR);
      await expect(panel.getByRole('button', { name: `Acknowledge lease ${seed.lease}` })).toBeVisible();
    },
  },
  {
    name: 'attention chip on #/initiatives',
    open: async (page) => {
      await page.goto('/#/initiatives');
      const row = page.locator(`[data-testid=initiative-row][data-slug=${P3_SLUG}]`);
      await expect(row.getByTestId('initiative-attention')).toContainText(/need(s)? attention/);
    },
  },
  {
    name: 'attention badges on #/t/<ref>',
    open: async (page, seed) => {
      await page.goto(`/#/t/${seed.stranded}`);
      await expect(page.getByTestId('task-title')).toHaveText('A11y p3 stranded');
      await expect(page.getByTestId('task-page').getByTestId('attention-stranded')).toBeVisible();
    },
  },
  {
    name: 'attention badge in the navigation',
    open: async (page) => {
      await page.goto(`/#/tasks?initiative=${P3_SLUG}`);
      await expect(page.locator('[data-testid=attention-badge]').locator('visible=true').first()).toBeVisible();
    },
  },
  {
    name: 'dialog acknowledge on #/t/<ref>',
    open: async (page, seed) => {
      await page.goto(`/#/t/${seed.stranded}`);
      await page.getByTestId('stranded-panel').getByRole('button', { name: `Acknowledge lease ${seed.lease}` }).click();
      await openDialog(page, `Acknowledge lease ${seed.lease}`);
    },
  },
  {
    name: 'dialog archive Reopen',
    open: async (page, seed) => {
      await page.goto('/#/archive?window=7');
      await page.locator(`[data-testid=archive-row][data-ref="${seed.closed}"]`).getByRole('button', { name: `Reopen task ${seed.closed}` }).click();
      await openDialog(page, 'Reopen task');
    },
  },
  {
    name: 'dialog force-done confirm',
    open: async (page, seed) => {
      await page.goto(`/#/t/${seed.forced}`);
      await expect(page.getByTestId('task-title')).toHaveText('A11y p3 forced');
      await button(page, 'Done', true).click();
      const dialog = await openDialog(page, `Mark ${seed.forced} done`);
      await expect(dialog.getByTestId('dialog-body')).toContainText(P3_HOLDER);
    },
  },
  {
    name: 'sorted Initiatives table',
    open: async (page) => {
      await page.goto('/#/initiatives?sort=title&dir=desc');
      await expect(page.locator(`[data-testid=initiative-row][data-slug=${P3_SLUG}]`)).toBeVisible();
      await expectSorted(page, 'title', 'desc');
    },
  },
  {
    name: 'sorted Tasks table',
    open: async (page, seed) => {
      await page.goto(`/#/tasks?initiative=${P3_SLUG}&sort=holder&dir=desc`);
      await expect(page.locator(`[data-testid=task-row][data-ref=${seed.forced}]`)).toBeVisible();
      await expectSorted(page, 'holder', 'desc');
    },
  },
  {
    name: 'sorted initiative page Tasks table',
    open: async (page, seed) => {
      await page.goto(`/#/i/${P3_SLUG}?sort=holder&dir=desc`);
      await expect(page.locator(`[data-testid=task-row][data-ref=${seed.forced}]`)).toBeVisible();
      await expectSorted(page, 'holder', 'desc');
    },
  },
  {
    name: 'sorted API keys table',
    open: async (page) => {
      await page.goto('/#/settings/keys?sort=created&dir=desc');
      await expect(page.getByTestId('key-row').first()).toBeVisible();
      await expectSorted(page, 'created', 'desc');
    },
  },
  {
    name: 'sorted Actors table',
    open: async (page) => {
      await page.goto('/#/actors?sort=seen&dir=asc');
      await expect(page.locator(`[data-testid=actor-row][data-handle="${P3_ACTOR}"]`)).toBeVisible();
      await expectSorted(page, 'seen', 'asc');
    },
  },
  {
    name: 'sorted Archive table',
    open: async (page, seed) => {
      await page.goto('/#/archive?window=7&sort=item&dir=desc');
      await expect(page.locator(`[data-testid=archive-row][data-ref="${seed.closed}"]`)).toBeVisible();
      await expectSorted(page, 'item', 'desc');
    },
  },
];

// The wide viewport's states: the four views R13 lays out in two columns or a grid.
const WIDE_STATES: { name: string; open: (page: Page, seed: Seed, seed2: Seed2) => Promise<void> }[] = [
  {
    name: 'Tasks view',
    open: async (page, seed) => {
      await page.goto(`/#/tasks?initiative=${P1_SLUG}`);
      await expect(page.locator(`[data-testid=task-row][data-ref=${seed.watch}], [data-testid=needs-row][data-ref=${seed.watch}]`)).toBeVisible();
    },
  },
  { name: 'task page', open: taskPage },
  {
    name: 'initiative page',
    open: async (page, seed) => {
      await initiativePage(page);
      await expect(page.locator(`[data-testid=task-row][data-ref=${seed.watch}], [data-testid=needs-row][data-ref=${seed.watch}]`)).toBeVisible();
    },
  },
  { name: 'Now', open: async (page, _seed, seed2) => openAttention(page, seed2) },
];

const LIVE_STATES = ['live', 'offline', 'reconnecting'] as const;

// The board every state of `states` and the live indicator tests read, seeded once per worker (a 409 is the same
// worker's store seen again). The tests make their own page loads: nothing navigates beforehand.
test.beforeAll(async ({ playwright, workerServer }) => {
  const seed = await apiContext(playwright, workerServer.baseURL);
  const res = await seed.post('/api/v1/initiatives', {
    data: { slug: 'e2e-a11y', title: 'Accessibility', tags: ['a11y', 'axe'], description: '## Scope\n\nSee [the docs](https://example.com/docs).' },
  });
  expect([201, 409]).toContain(res.status());
  if (res.status() === 201) {
    const task = await seed.post('/api/v1/tasks', { data: { initiative: 'e2e-a11y', title: 'Scan the page' } });
    expect(task.status()).toBe(201);
    const { ref } = (await task.json()) as { ref: string };
    expect((await seed.post('/api/v1/leases', { data: { task: ref, intent: 'scanning', resources: ['repo:a11y'] } })).status()).toBe(201);
    // An open ask by an actor with a way back, for the Now view.
    const ask = await seed.post('/api/v1/asks', {
      data: { question: 'Is the page readable?', task: ref, blocking: true },
      headers: { 'Board-Actor': 'a11y-asker', 'Board-Actor-Way-Back': 'ralphctl status a11y-asker' },
    });
    expect(ask.status()).toBe(201);
    // A note with a body, for the Notes view.
    expect((await seed.post('/api/v1/notes', { data: { task: ref, summary: 'Scan started', body: 'Using **axe**.' } })).status()).toBe(201);
    // Something the Add dependency sheet can offer as a blocker.
    expect((await seed.post('/api/v1/initiatives', { data: { slug: 'e2e-a11y-blockers', title: 'Blockers' } })).status()).toBe(201);
    const blocker = await seed.post('/api/v1/tasks', { data: { initiative: 'e2e-a11y-blockers', title: 'Possible blocker' } });
    expect(blocker.status()).toBe(201);
    // A second actor holds the same resource, so the Now panel and the task page show a conflict.
    const other = ((await blocker.json()) as { ref: string }).ref;
    const lease = await seed.post('/api/v1/leases', {
      data: { task: other, intent: 'also scanning', resources: ['repo:a11y'] },
      headers: { 'Board-Actor': 'a11y-other' },
    });
    expect(lease.status()).toBe(201);
  }
  await seed.dispose();
});

for (const vp of viewports) {
  for (const theme of themes) {
    test.describe(`${vp.name} ${vp.size.width}x${vp.size.height}, ${theme} theme`, () => {
      test.use({ viewport: vp.size, colorScheme: theme });

      for (const state of states) {
        test(`${state.name} has no serious or critical axe violation`, async ({ page }) => {
          await state.open(page);
          await scan(page, theme);
        });
      }

      for (const state of PHASE1_STATES) {
        test(`${state.name} has no serious or critical axe violation`, async ({ page, playwright, baseURL }) => {
          seeded ??= seedPhase1(playwright, baseURL);
          await state.open(page, await seeded);
          await scan(page, theme);
        });
      }

      for (const state of PHASE2_STATES) {
        test(`${state.name} has no serious or critical axe violation`, async ({ page, playwright, baseURL }) => {
          seeded2 ??= seedPhase2(playwright, baseURL);
          const seed = await seeded2;
          const api = await actorApi(playwright, baseURL, P2_ACTOR);
          try {
            await state.open(page, seed, api);
            await scan(page, theme);
          } finally {
            await api.dispose();
          }
        });
      }

      for (const state of PHASE3_STATES) {
        test(`${state.name} has no serious or critical axe violation`, async ({ page, playwright, baseURL }) => {
          seeded3 ??= seedPhase3(playwright, baseURL);
          await state.open(page, await seeded3);
          await scan(page, theme);
        });
      }

      for (const word of LIVE_STATES) {
        test(`the live indicator reading ${word} has no serious or critical axe violation`, async ({ page, context }) => {
          if (word === 'reconnecting') {
            // The stream never opens: the indicator stays on `reconnecting`.
            await page.addInitScript(() => {
              class Silent {
                readyState = 0;
                onopen = null;
                onerror = null;
                addEventListener() {}
                close() {}
              }
              (window as unknown as { EventSource: unknown }).EventSource = Silent;
            });
          }
          await page.goto('/#/now'); // the first load of the page: the stand-in applies to this document
          const indicator = page.getByRole('status', { name: /^Live updates:/ });
          await expect(indicator).toBeVisible();
          if (word === 'offline') await context.setOffline(true);
          await expect(indicator).toHaveAccessibleName(`Live updates: ${word}`);
          await expect(indicator).toHaveText(word);
          await scan(page, theme);
          await context.setOffline(false);
        });
      }
    });
  }
}

// R12 at the wide viewport (R13's two-column and grid layouts), in both themes.
for (const theme of themes) {
  test.describe(`wide 2560x1080, ${theme} theme`, () => {
    test.use({ viewport: { width: 2560, height: 1080 }, colorScheme: theme });

    for (const state of WIDE_STATES) {
      test(`${state.name} has no serious or critical axe violation`, async ({ page, playwright, baseURL }) => {
        seeded ??= seedPhase1(playwright, baseURL);
        seeded2 ??= seedPhase2(playwright, baseURL);
        await state.open(page, await seeded, await seeded2);
        await scan(page, theme);
      });
    }
  });
}

// ---- R13: the Backlog, the edit dialogs and the sorted tables ---------------------------------------------------------------

const P4_SLUG = 'e2e-a11y-p4';
const P4_ACTOR = 'a11y-p4-a';
const wideViewport = { name: 'wide', size: { width: 2560, height: 1080 } } as const;
const allViewports = [viewports[0], viewports[1], wideViewport] as const;

type Seed4 = { refs: string[]; blocked: string };
let seeded4: Promise<Seed4> | undefined;

// One initiative with four ready work tasks (a description, tags, a link) and a fifth that depends on the first, so it is not
// ready: Show not ready adds it with the chip that names why.
async function seedPhase4(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined): Promise<Seed4> {
  const api = await actorApi(playwright, baseURL, P4_ACTOR);
  const created = await api.post('/api/v1/initiatives', {
    data: { slug: P4_SLUG, title: 'A11y Backlog sweep', description: 'Words with [a link](https://example.com/docs).', tags: ['a11y'] },
  });
  expect([201, 409], `seed ${P4_SLUG}: ${created.status()}`).toContain(created.status());
  const refs: string[] = [];
  for (const title of ['A11y p4 a', 'A11y p4 b', 'A11y p4 c', 'A11y p4 d']) {
    const description = `First line of ${title}\n\nMore words, with [a link](https://example.com/x).`;
    refs.push((await send(api, '/api/v1/tasks', { initiative: P4_SLUG, title, description, tags: ['alpha', 'beta'] }, 201)).ref as string);
  }
  const blocked = (await send(api, '/api/v1/tasks', { initiative: P4_SLUG, title: 'A11y p4 not ready', description: 'Waits for the first task.' }, 201)).ref as string;
  await send(api, `/api/v1/tasks/${blocked}/deps/${refs[0]}`, {}, 200);
  await api.dispose();
  return { refs, blocked };
}

const p4Group = (page: Page) => page.locator(`[data-testid=backlog-group][data-initiative="${P4_SLUG}"]`);
const p4Tile = (page: Page, ref: string) => page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`);

const openP4Backlog = async (page: Page, seed: Seed4) => {
  await page.goto('/#/backlog');
  await expect(p4Tile(page, seed.refs[0]!)).toBeVisible();
};

/** Opens the task dialog on the first Backlog tile; the editor is on show beside the body. */
const openP4TaskDialog = async (page: Page, seed: Seed4) => {
  await openP4Backlog(page, seed);
  await p4Tile(page, seed.refs[0]!).getByTestId('backlog-tile-title').click();
  const dialog = await openDialog(page, `Task ${seed.refs[0]}`);
  await expect(dialog.getByTestId('edit-task-form')).toBeVisible();
  return dialog;
};

const openP4InitiativeEdit = async (page: Page) => {
  await page.goto(`/#/i/${P4_SLUG}`);
  await expect(page.getByTestId('initiative-title')).toHaveText('A11y Backlog sweep');
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  return openDialog(page, 'Edit initiative');
};

type Phase4State = { name: string; widths: readonly string[]; open: (page: Page, seed: Seed4) => Promise<void> };

// The finite list of the R13 states this spec adds: the Backlog (Show not ready on, a drag in progress, empty, with the task
// dialog open) at the phone, the desktop and the wide viewport; the task dialog clean and dirty at the phone and the desktop; the
// initiative edit dialog, clean and dirty, at the desktop.
const PHASE4_STATES: Phase4State[] = [
  {
    name: 'Backlog with Show not ready on',
    widths: ['phone', 'desktop', 'wide'],
    open: async (page, seed) => {
      await openP4Backlog(page, seed);
      await page.getByTestId('backlog-notready').check();
      await expect(p4Tile(page, seed.blocked)).toBeVisible();
      await expect(p4Tile(page, seed.blocked).getByTestId('backlog-tile-chip')).toHaveCount(1);
    },
  },
  {
    name: 'Backlog with a drag in progress',
    widths: ['phone', 'desktop', 'wide'],
    open: async (page, seed) => {
      await openP4Backlog(page, seed);
      await p4Group(page).evaluate((el) => el.scrollIntoView());
      await page.evaluate(() => window.scrollBy(0, -140));
      const handle = (await p4Tile(page, seed.refs[0]!).getByTestId('backlog-tile-handle').boundingBox())!;
      const target = (await p4Tile(page, seed.refs[2]!).boundingBox())!;
      const from = { x: handle.x + handle.width / 2, y: handle.y + handle.height / 2 };
      await page.mouse.move(from.x, from.y);
      await page.mouse.down();
      await page.mouse.move(from.x + 6, from.y + 6, { steps: 3 });
      await page.mouse.move(target.x + target.width * 0.25, target.y + target.height * 0.25, { steps: 12 });
      // The button stays down for the scan: the tile is lifted and the placeholder shows the drop position.
      await expect(p4Tile(page, seed.refs[0]!)).toHaveAttribute('data-dragging', 'true');
      await expect(p4Group(page).getByTestId('backlog-drop-placeholder')).toHaveCount(1);
    },
  },
  {
    name: 'empty Backlog',
    widths: ['phone', 'desktop', 'wide'],
    open: async (page) => {
      // Every ready task of the board is hidden by a route that answers an empty page, so the view needs no empty board.
      await page.route('**/api/v1/tasks?*', (route) => route.fulfill({ json: { items: [] } }));
      await page.goto('/#/backlog');
      await expect(page.getByTestId('backlog-empty')).toBeVisible();
    },
  },
  {
    name: 'Backlog with the task dialog open',
    widths: ['phone', 'desktop', 'wide'],
    open: async (page, seed) => {
      await openP4TaskDialog(page, seed);
    },
  },
  {
    name: 'task dialog, clean',
    widths: ['phone', 'desktop'],
    open: async (page, seed) => {
      const dialog = await openP4TaskDialog(page, seed);
      await expect(dialog.getByTestId('edit-task-form').getByLabel('Title')).toHaveValue('A11y p4 a');
    },
  },
  {
    name: 'task dialog, dirty with the Discard changes prompt shown',
    widths: ['phone', 'desktop'],
    open: async (page, seed) => {
      const dialog = await openP4TaskDialog(page, seed);
      const form = dialog.getByTestId('edit-task-form');
      await form.getByLabel('Title').fill('Typed, not saved');
      await form.getByRole('button', { name: 'Cancel' }).click();
      await expect(dialog.getByRole('group', { name: 'Discard changes' })).toBeVisible();
    },
  },
  {
    name: 'initiative edit dialog, clean',
    widths: ['desktop'],
    open: async (page) => {
      const dialog = await openP4InitiativeEdit(page);
      await expect(dialog.getByLabel('Title')).toHaveValue('A11y Backlog sweep');
    },
  },
  {
    name: 'initiative edit dialog, dirty with the Discard changes prompt shown',
    widths: ['desktop'],
    open: async (page) => {
      const dialog = await openP4InitiativeEdit(page);
      await dialog.getByLabel('Title').fill('Typed, not saved');
      await dialog.getByRole('button', { name: 'Cancel' }).click();
      await expect(dialog.getByRole('group', { name: 'Discard changes' })).toBeVisible();
    },
  },
];

for (const vp of allViewports) {
  for (const theme of themes) {
    test.describe(`R13 states at ${vp.name} ${vp.size.width}x${vp.size.height}, ${theme} theme`, () => {
      test.use({ viewport: vp.size, colorScheme: theme });

      for (const state of PHASE4_STATES.filter((s) => s.widths.includes(vp.name))) {
        test(`${state.name} has no serious or critical axe violation`, async ({ page, playwright, baseURL }) => {
          seeded4 ??= seedPhase4(playwright, baseURL);
          await state.open(page, await seeded4);
          await scan(page, theme);
        });
      }
    });
  }
}

// ---- Phase 7 (R10): the bulk actions of Now, Tasks and the Backlog ----------------------------------------------------------

const P7_SLUG = 'e2e-a11y-p7';
const P7_ACTOR = 'a11y-p7-a';
const P7_TITLES = { openA: 'A11y p7 open a', openB: 'A11y p7 open b', openC: 'A11y p7 open c', doneA: 'A11y p7 done a', doneB: 'A11y p7 done b', staleA: 'A11y p7 stale a', staleB: 'A11y p7 stale b' };
/** Rows of the Tasks list under the P7 initiative: three open, two done, two with an expired lease. */
const P7_ROWS = 7;

let seeded7: Promise<void> | undefined;

// One initiative with three open tasks (two with the own tag alpha, one held by another actor's live lease), two done tasks (the Done,
// not closed band) and two open tasks whose lease expired (the Expired leases band). Every state only reads it: no confirm is sent.
async function seedPhase7(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined): Promise<void> {
  const api = await actorApi(playwright, baseURL, P7_ACTOR);
  const holder = await actorApi(playwright, baseURL, 'a11y-p7-holder');
  const created = await api.post('/api/v1/initiatives', { data: { slug: P7_SLUG, title: 'A11y bulk sweep', description: 'Words to select.' } });
  expect([201, 409], `seed ${P7_SLUG}: ${created.status()}`).toContain(created.status());
  const task = async (title: string) => (await send(api, '/api/v1/tasks', { initiative: P7_SLUG, title }, 201)).ref as string;
  const openA = await task(P7_TITLES.openA);
  const openB = await task(P7_TITLES.openB);
  await task(P7_TITLES.openC);
  for (const ref of [openA, openB]) expect((await api.put(`/api/v1/tasks/${ref}/tags/alpha`)).status()).toBe(200);
  await send(holder, '/api/v1/leases', { task: openB, intent: 'p7 held', resources: ['repo:a11y-p7-held'] }, 201);
  for (const title of [P7_TITLES.doneA, P7_TITLES.doneB]) await send(api, `/api/v1/tasks/${await task(title)}/done`, {}, 200);
  let n = 0;
  for (const title of [P7_TITLES.staleA, P7_TITLES.staleB]) {
    const lease = await send(api, '/api/v1/leases', { task: await task(title), intent: 'p7 ran out', resources: [`repo:a11y-p7-${(n += 1)}`] }, 201);
    await expireLease(api, lease.lease.ref as string);
  }
  await api.dispose();
  await holder.dispose();
}

const p7Band = async (page: Page, key: 'done' | 'expired') => {
  await showAllBands(page);
  await page.goto(`/#/now?initiative=${P7_SLUG}`);
  const rows = band(page, key).getByTestId('attention-item');
  await expect(rows).toHaveCount(2);
  return band(page, key);
};

/** Ticks the first row of a band, so the bar shows and the band's select-all is mixed. */
const p7TickOne = async (page: Page, key: 'done' | 'expired') => {
  const section = await p7Band(page, key);
  await section.getByRole('checkbox', { name: /^Select (?!all)/ }).first().check();
  await expect(page.getByTestId('bulk-count')).toHaveText('1 selected');
  return section;
};

const p7TickAllNow = async (page: Page, key: 'done' | 'expired') => {
  const section = await p7Band(page, key);
  await section.getByRole('checkbox', { name: /^Select all / }).check();
  await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
};

const p7Tasks = async (page: Page) => {
  await page.goto(`/#/tasks?initiative=${P7_SLUG}&status=not_closed`);
  await expect(page.getByTestId('select-all')).toBeVisible();
  await expect(page.locator('[data-testid=task-row], [data-testid=needs-row]')).toHaveCount(P7_ROWS);
};

const p7TickAllTasks = async (page: Page) => {
  await p7Tasks(page);
  await page.getByTestId('select-all').check();
  await expect(page.getByTestId('bulk-count')).toHaveText(`${P7_ROWS} selected`);
};

const p7BarButton = (page: Page, name: RegExp) => page.getByTestId('bulk-bar').getByRole('button', { name });

const p7TasksConfirm = async (page: Page, button: RegExp, dialogName: string | RegExp) => {
  await p7TickAllTasks(page);
  await p7BarButton(page, button).click();
  const dialog = page.getByRole('dialog', { name: dialogName });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByTestId('bulk-confirm-row').first()).toBeVisible();
  return dialog;
};

const p7BacklogGroup = (page: Page) => page.locator(`[data-testid=backlog-group][data-initiative="${P7_SLUG}"]`);

const p7TickTiles = async (page: Page) => {
  await page.goto(`/#/backlog?initiative=${P7_SLUG}`);
  await expect(p7BacklogGroup(page)).toBeVisible();
  const group = p7BacklogGroup(page);
  for (const title of [P7_TITLES.openA, P7_TITLES.openC]) await group.getByRole('checkbox', { name: `Select ${title}`, exact: true }).check();
  await expect(page.getByTestId('bulk-count')).toHaveText('2 selected');
};

/** R10 asks for 0 violations over the bulk states: a minor or moderate one fails the scan too. */
const EVERY_IMPACT = ['minor', 'moderate', 'serious', 'critical'] as const;

type Phase7State = { name: string; open: (page: Page) => Promise<void> };

// The finite list of the R10 states this spec adds, each at the phone, the desktop and the wide viewport: Now with ticked rows and
// the bulk bar in the Done, not closed band and in the Expired leases band; the eight confirms (Now close, Now acknowledge, Tasks
// close, Mark done, Reopen, Add tag, Remove tag, Backlog close); the Tasks list with ticked rows (cards at the phone, the table
// from 768 px); the Backlog with ticked tiles.
const PHASE7_STATES: Phase7State[] = [
  { name: 'Now Done, not closed with a ticked row and the bulk bar', open: async (page) => void (await p7TickOne(page, 'done')) },
  { name: 'Now Expired leases with a ticked row and the bulk bar', open: async (page) => void (await p7TickOne(page, 'expired')) },
  {
    name: 'Now close confirm',
    open: async (page) => {
      await p7TickAllNow(page, 'done');
      await page.getByRole('button', { name: 'Close selected (2)' }).click();
      const dialog = page.getByRole('dialog', { name: 'Close tasks' });
      await expect(dialog.getByTestId('bulk-close-row')).toHaveCount(2);
    },
  },
  {
    name: 'Now acknowledge confirm',
    open: async (page) => {
      await p7TickAllNow(page, 'expired');
      await page.getByRole('button', { name: 'Acknowledge selected (2)' }).click();
      const dialog = page.getByRole('dialog', { name: 'Acknowledge 2 expired leases?' });
      await expect(dialog.getByTestId('bulk-ack-row')).toHaveCount(2);
    },
  },
  { name: 'Tasks close confirm', open: async (page) => void (await p7TasksConfirm(page, /^Close \(\d+\)$/, /^Close \d+ tasks$/)) },
  { name: 'Tasks Mark done confirm', open: async (page) => void (await p7TasksConfirm(page, /^Mark done \(\d+\)$/, /^Mark \d+ tasks done$/)) },
  { name: 'Tasks Reopen confirm', open: async (page) => void (await p7TasksConfirm(page, /^Reopen \(\d+\)$/, /^Reopen \d+ tasks\?$/)) },
  {
    name: 'Tasks Add tag confirm',
    open: async (page) => {
      await p7TickAllTasks(page);
      await p7BarButton(page, /^Add tag \(\d+\)$/).click();
      const dialog = page.getByRole('dialog', { name: /^Add a tag to \d+ tasks$/ });
      await dialog.getByRole('combobox', { name: 'Tag' }).fill('beta');
      await expect(dialog.getByTestId('bulk-confirm-row').first()).toBeVisible();
    },
  },
  {
    name: 'Tasks Remove tag confirm',
    open: async (page) => {
      await p7TickAllTasks(page);
      await p7BarButton(page, /^Remove tag \(\d+\)$/).click();
      const dialog = page.getByRole('dialog', { name: /^Remove a tag from \d+ tasks$/ });
      await dialog.getByRole('combobox', { name: 'Tag' }).fill('alpha');
      await expect(dialog.getByTestId('bulk-confirm-row').first()).toBeVisible();
    },
  },
  { name: 'Tasks list with ticked rows', open: p7TickAllTasks },
  { name: 'Backlog with ticked tiles', open: p7TickTiles },
  {
    name: 'Backlog close confirm',
    open: async (page) => {
      await p7TickTiles(page);
      await p7BarButton(page, /^Close \(\d+\)$/).click();
      const dialog = page.getByRole('dialog', { name: 'Close 2 tasks' });
      await expect(dialog.getByTestId('bulk-confirm-row')).toHaveCount(2);
    },
  },
];

for (const vp of allViewports) {
  for (const theme of themes) {
    test.describe(`R10 bulk states at ${vp.name} ${vp.size.width}x${vp.size.height}, ${theme} theme`, () => {
      test.use({ viewport: vp.size, colorScheme: theme });

      for (const state of PHASE7_STATES) {
        test(`${state.name} has no axe violation`, async ({ page, playwright, baseURL }) => {
          seeded7 ??= seedPhase7(playwright, baseURL);
          await seeded7;
          await state.open(page);
          await scan(page, theme, EVERY_IMPACT);
        });
      }
    });
  }
}

test('the R10 list names the Now bands, the eight confirms, the Tasks list and the Backlog states', () => {
  expect(PHASE7_STATES.map((s) => s.name)).toEqual([
    'Now Done, not closed with a ticked row and the bulk bar',
    'Now Expired leases with a ticked row and the bulk bar',
    'Now close confirm',
    'Now acknowledge confirm',
    'Tasks close confirm',
    'Tasks Mark done confirm',
    'Tasks Reopen confirm',
    'Tasks Add tag confirm',
    'Tasks Remove tag confirm',
    'Tasks list with ticked rows',
    'Backlog with ticked tiles',
    'Backlog close confirm',
  ]);
});

// ---- Phase 10 (R1): the collapsed Backlog ----------------------------------------------------------------------------------

// The finite list of the Phase 10 states, at the phone, the desktop and the wide viewport: the Backlog with a collapsed group above
// an expanded one (the Phase 7 and the R13 initiatives, both only read).
const PHASE10_STATES: { name: string; open: (page: Page, seed: Seed4) => Promise<void> }[] = [
  {
    name: 'Backlog with a collapsed group',
    open: async (page, seed) => {
      await page.goto(`/#/backlog?initiative=${P7_SLUG}&initiative=${P4_SLUG}`);
      await expect(p4Tile(page, seed.refs[0]!)).toBeVisible();
      const toggle = p7BacklogGroup(page).getByTestId('backlog-group-toggle');
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-expanded', 'false');
      await expect(p7BacklogGroup(page).getByTestId('backlog-tile')).toHaveCount(0);
      await expect(page.getByTestId('backlog-collapse-all')).toBeVisible();
      await expect(page.getByTestId('backlog-expand-all')).toBeVisible();
    },
  },
];

for (const vp of allViewports) {
  for (const theme of themes) {
    test.describe(`Phase 10 states at ${vp.name} ${vp.size.width}x${vp.size.height}, ${theme} theme`, () => {
      test.use({ viewport: vp.size, colorScheme: theme });

      for (const state of PHASE10_STATES) {
        test(`${state.name} has no axe violation`, async ({ page, playwright, baseURL }) => {
          seeded4 ??= seedPhase4(playwright, baseURL);
          seeded7 ??= seedPhase7(playwright, baseURL);
          await seeded7;
          await state.open(page, await seeded4);
          await scan(page, theme, EVERY_IMPACT);
        });
      }
    });
  }
}

test('the Phase 10 list names the Backlog with a collapsed group', () => {
  expect(PHASE10_STATES.map((s) => s.name)).toEqual(['Backlog with a collapsed group']);
});

// The five sorted tables (Tasks, Initiatives, the initiative page, Archive, Actors), with their header buttons from 768 px and their
// SortSelect card layout below it. The phone and desktop scans are PHASE3_STATES' (they run in the viewport loops above) and expectSorted
// checks the header button or the Sort select of each; the wide scans are these.
const SORTED_TABLES = ['sorted Tasks table', 'sorted Initiatives table', 'sorted initiative page Tasks table', 'sorted Archive table', 'sorted Actors table'];
const sortedStates = SORTED_TABLES.map((name) => PHASE3_STATES.find((s) => s.name === name)!);

for (const theme of themes) {
  test.describe(`sorted tables at wide 2560x1080, ${theme} theme`, () => {
    test.use({ viewport: wideViewport.size, colorScheme: theme });

    for (const state of sortedStates) {
      test(`${state.name} has no serious or critical axe violation`, async ({ page, playwright, baseURL }) => {
        seeded3 ??= seedPhase3(playwright, baseURL);
        await state.open(page, await seeded3);
        await scan(page, theme);
      });
    }
  });
}

test('the R13 lists name the Backlog, dialog and sorted-table states at their viewports', () => {
  expect(PHASE4_STATES.map((s) => [s.name, s.widths.join('+')])).toEqual([
    ['Backlog with Show not ready on', 'phone+desktop+wide'],
    ['Backlog with a drag in progress', 'phone+desktop+wide'],
    ['empty Backlog', 'phone+desktop+wide'],
    ['Backlog with the task dialog open', 'phone+desktop+wide'],
    ['task dialog, clean', 'phone+desktop'],
    ['task dialog, dirty with the Discard changes prompt shown', 'phone+desktop'],
    ['initiative edit dialog, clean', 'desktop'],
    ['initiative edit dialog, dirty with the Discard changes prompt shown', 'desktop'],
  ]);
  expect(sortedStates.map((s) => s.name)).toEqual(SORTED_TABLES);
});

test.describe('the Now-panel open at the phone', () => {
  test.use({ viewport: viewports[0].size });

  test("the Now-panel open of 'Tasks view with the Now panel open and a conflict' opens a toggle that draws late", async ({ page }) => {
    // The toggle is held back for 3 s after the page loads: the task rows are on show, the toggle is not yet.
    await page.addInitScript(() => {
      const style = document.createElement('style');
      style.textContent = '[data-testid="now-toggle"]{display:none!important}';
      const attach = (): boolean => {
        if (!document.documentElement) return false;
        document.documentElement.append(style);
        return true;
      };
      if (!attach()) {
        const watch = new MutationObserver(() => {
          if (attach()) watch.disconnect();
        });
        watch.observe(document, { childList: true });
      }
      setTimeout(() => style.remove(), 3_000);
    });
    const state = states.find((s) => s.name === 'Tasks view with the Now panel open and a conflict');
    expect(state, 'the state is listed').toBeDefined();
    await state!.open(page);
    await expect(page.getByTestId('now-toggle')).toHaveAttribute('aria-expanded', 'true');
  });
});

test('the Phase 1 list names the 3 views and the 9 dialogs', () => {
  const names = PHASE1_STATES.map((s) => s.name);
  expect(names.filter((n) => n.startsWith('view '))).toEqual(['view #/tasks', 'view #/i/<slug>', 'view #/t/<ref>']);
  expect(names.filter((n) => n.startsWith('dialog ')).map((n) => n.slice('dialog '.length))).toEqual([
    'edit initiative',
    'close initiative',
    'new task',
    'edit task',
    'close task',
    'milestone',
    'record check',
    'add dependency',
    'end lease',
  ]);
});

test('the Phase 2 list names the 2 views, the six dialogs and the three live indicator states', () => {
  const names = PHASE2_STATES.map((s) => s.name);
  expect(names.filter((n) => n.startsWith('view '))).toEqual(['view #/now', 'view #/notes']);
  expect(names.filter((n) => n.startsWith('dialog ')).map((n) => n.slice('dialog '.length))).toEqual([
    'answer ask',
    'withdraw ask',
    'post note',
    'close from attention',
    'acknowledge',
    'record check from attention',
  ]);
  expect(LIVE_STATES).toEqual(['live', 'offline', 'reconnecting']);
});

test('the Phase 3 list names the 3 views (the Timeline also with a focused label of each kind), the Needs attention sections, the Stranded panel, the chips, the 3 dialogs and the 6 sorted tables, and the wide list the 4 views', () => {
  expect(PHASE3_STATES.map((s) => s.name)).toEqual([
    'view #/timeline',
    'view #/timeline with a focused initiative label',
    'view #/timeline with a focused task label',
    'view #/actors',
    'view #/archive',
    'Needs attention on #/tasks',
    'Needs attention on #/i/<slug>',
    'Stranded panel on #/t/<ref>',
    'attention chip on #/initiatives',
    'attention badges on #/t/<ref>',
    'attention badge in the navigation',
    'dialog acknowledge on #/t/<ref>',
    'dialog archive Reopen',
    'dialog force-done confirm',
    'sorted Initiatives table',
    'sorted Tasks table',
    'sorted initiative page Tasks table',
    'sorted API keys table',
    'sorted Actors table',
    'sorted Archive table',
  ]);
  expect(WIDE_STATES.map((s) => s.name)).toEqual(['Tasks view', 'task page', 'initiative page', 'Now']);
});
