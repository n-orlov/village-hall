import { expect, type APIRequestContext, type Page, type PlaywrightTestArgs } from '@playwright/test';
import { test } from './fixtures';
import { actorApi, band, created, expireLease, showAllBands } from './now';
import { layoutViewports } from './viewports';

// Acknowledging the leases of Now's Expired leases band in bulk (PRD R6, SPEC 11): a checkbox on every row, the select-all
// checkbox and Acknowledge all (N) in the band header, the bulk bar's Acknowledge selected (N), both through one light confirm,
// and one summary toast. Three expired leases on two initiatives (two on the first, one on the second) per test, each test its
// own pair of initiatives; the initiative filter scopes what the band shows, so the board the other specs share is left alone.
const FIVE_SECONDS = { timeout: 5000 };

type Box = { x: number; y: number; width: number; height: number };

interface Lease {
  lease: string;
  task: string;
  title: string;
}

interface Seed {
  first: string;
  second: string;
  /** The two expired leases of the first initiative and the one of the second. */
  leases: Lease[];
  other: Lease;
  api: APIRequestContext;
}

async function seed(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, name: string): Promise<Seed> {
  const api = await actorApi(playwright, baseURL, `bulk-ack-${name}`);
  const first = `e2e-ba-${name}-a`;
  const second = `e2e-ba-${name}-b`;
  const expired = async (slug: string, title: string, n: number): Promise<Lease> => {
    const task = (await created(api, '/api/v1/tasks', { initiative: slug, title })).ref;
    const made = await created<{ lease: { ref: string } }>(api, '/api/v1/leases', { task, intent: 'long edit', resources: [`repo:ba-${name}-${n}`] });
    await expireLease(api, made.lease.ref);
    return { lease: made.lease.ref, task, title };
  };
  await created(api, '/api/v1/initiatives', { slug: first, title: `Bulk ack ${first}` });
  await created(api, '/api/v1/initiatives', { slug: second, title: `Bulk ack ${second}` });
  const leases = [await expired(first, 'Ran out one', 1), await expired(first, 'Ran out two', 2)];
  const other = await expired(second, 'Ran out elsewhere', 3);
  return { first, second, leases, other, api };
}

const rowBox = (page: Page, l: Lease) => band(page, 'expired').getByRole('checkbox', { name: `Select ${l.lease} on ${l.task} ${l.title}`, exact: true });
const ackAll = (page: Page) => band(page, 'expired').getByRole('button', { name: /^Acknowledge all \(\d+\)$/ });
const selectAll = (page: Page) => band(page, 'expired').getByRole('checkbox', { name: 'Select all Expired leases', exact: true });
const rows = (page: Page) => band(page, 'expired').getByTestId('attention-item');
const count = (page: Page) => page.getByTestId('bulk-count');
const badge = (page: Page) => page.getByTestId('attention-badge').locator('visible=true').first();

/** Keeps the real stream and records every `attention` message it delivers, as nav-badges.spec.ts does. */
async function recordAttention(page: Page) {
  await page.addInitScript(() => {
    const w = window as unknown as { __attention: { total: number; conflicts: number }[]; EventSource: typeof EventSource };
    w.__attention = [];
    const Real = w.EventSource;
    w.EventSource = class extends Real {
      constructor(url: string | URL, init?: EventSourceInit) {
        super(url, init);
        super.addEventListener('attention', (e) => w.__attention.push(JSON.parse((e as MessageEvent<string>).data)));
      }
    };
  });
}

const attentionFrames = (page: Page) =>
  page.evaluate(() => (window as unknown as { __attention: { total: number; conflicts: number }[] }).__attention);

async function openExpired(page: Page, ...slugs: string[]) {
  await showAllBands(page);
  await page.goto(`/#/now?${slugs.map((s) => `initiative=${s}`).join('&')}`);
  await expect(rows(page)).toHaveCount(slugs.length === 1 ? (slugs[0].endsWith('-a') ? 2 : 1) : 3, FIVE_SECONDS);
}

async function leaseState(api: APIRequestContext, ref: string) {
  const lease = (await (await api.get(`/api/v1/leases/${ref}`)).json()) as { state?: string; acked_at?: string };
  return { state: lease.state, acknowledged: lease.acked_at !== undefined };
}

const refusal = (detail: string) => ({
  status: 409,
  contentType: 'application/problem+json',
  body: JSON.stringify({ type: 'about:blank', title: 'Conflict', status: 409, detail, next: 'Read what exists, or choose another name.' }),
});

for (const vp of layoutViewports) {
  test.describe(`${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size, hasTouch: vp.name === 'phone' });

    test('acknowledging two selected leases takes them off the band, its count and the Needs me badge', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-two`);
      await recordAttention(page);
      await openExpired(page, s.first, s.second);
      await expect(page.getByTestId('bulk-bar')).toBeHidden();
      await expect(band(page, 'expired').getByTestId('band-count')).toHaveText('3');
      await expect(badge(page)).toBeVisible(FIVE_SECONDS);
      for (const l of s.leases) await rowBox(page, l).check();
      await expect(count(page)).toHaveText('2 selected');
      await expect(selectAll(page)).toHaveAttribute('aria-checked', 'mixed');
      await page.getByRole('button', { name: 'Acknowledge selected (2)' }).click();
      const dialog = page.getByRole('dialog', { name: 'Acknowledge 2 expired leases?' });
      await expect(dialog.getByTestId('bulk-ack-row')).toHaveCount(2);
      const framesBefore = (await attentionFrames(page)).length;
      await dialog.getByRole('button', { name: 'Acknowledge', exact: true }).click();
      await expect(page.getByTestId('toast')).toHaveText('Acknowledged 2', FIVE_SECONDS);
      await expect(rows(page)).toHaveCount(1, FIVE_SECONDS);
      await expect(band(page, 'expired').getByTestId('band-count')).toHaveText('1', FIVE_SECONDS);
      await expect(page.getByTestId('bulk-bar')).toBeHidden();
      // The badge is the board-wide total, which the specs running beside this one move too (and a lease expired by a database
      // edit reaches the stream's counts only with the next event or recheck), so a delta against a count read first is a race.
      // The page itself is the witness: the `attention` message the stream sent after the acknowledgement must have arrived, and
      // the badge shows what that newest message says.
      await expect
        .poll(async () => {
          const frames = await attentionFrames(page);
          if (frames.length <= framesBefore) return 'no attention message after the acknowledgement yet';
          // The badge shows the Needs me total: the server's total less the conflicts, which are for information only.
          const newest = frames[frames.length - 1];
          const total = newest.total - newest.conflicts;
          const want = total <= 0 ? '' : total > 99 ? '99+' : String(total);
          const shown = (await page.getByTestId('attention-badge').count()) === 0 ? '' : ((await badge(page).textContent()) ?? '');
          return shown === want ? 'shown' : `badge '${shown}', newest message wants '${want}'`;
        }, FIVE_SECONDS)
        .toBe('shown');
      for (const l of s.leases) expect(await leaseState(s.api, l.lease)).toMatchObject({ state: 'expired', acknowledged: true });
      expect(await leaseState(s.api, s.other.lease)).toMatchObject({ acknowledged: false });
      await s.api.dispose();
    });

    test('Acknowledge all (N) under an initiative filter acknowledges only that initiative’s leases', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-all`);
      await openExpired(page, s.first, s.second);
      await page.goto(`/#/now?initiative=${s.first}`);
      await expect(rows(page)).toHaveCount(2, FIVE_SECONDS);
      const all = page.getByRole('button', { name: 'Acknowledge all (2)', exact: true });
      await expect(all).toBeEnabled();
      await all.click();
      const dialog = page.getByRole('dialog', { name: 'Acknowledge 2 expired leases?' });
      await expect(dialog.getByTestId('bulk-ack-row')).toHaveCount(2);
      await dialog.getByRole('button', { name: 'Acknowledge', exact: true }).click();
      await expect(page.getByTestId('toast')).toHaveText('Acknowledged 2', FIVE_SECONDS);
      await expect(rows(page)).toHaveCount(0, FIVE_SECONDS);
      for (const l of s.leases) expect(await leaseState(s.api, l.lease)).toMatchObject({ acknowledged: true });
      expect(await leaseState(s.api, s.other.lease)).toMatchObject({ acknowledged: false });
      // The other initiative's lease is still waiting under its own filter.
      await page.goto(`/#/now?initiative=${s.second}`);
      await expect(rowBox(page, s.other)).toBeVisible(FIVE_SECONDS);
      await s.api.dispose();
    });

    test('Cancel closes the confirm and leaves the selection and the leases as they were', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-cancel`);
      await openExpired(page, s.first);
      await rowBox(page, s.leases[0]).check();
      await page.getByRole('button', { name: 'Acknowledge selected (1)' }).click();
      await page.getByRole('dialog', { name: 'Acknowledge 1 expired lease?' }).getByRole('button', { name: 'Cancel' }).click();
      await expect(page.getByRole('dialog')).toBeHidden();
      await expect(count(page)).toHaveText('1 selected');
      await expect(rowBox(page, s.leases[0])).toBeChecked();
      await expect(rowBox(page, s.leases[1])).not.toBeChecked();
      await expect(page.getByRole('button', { name: 'Acknowledge selected (1)' })).toBeFocused();
      expect(await leaseState(s.api, s.leases[0].lease)).toMatchObject({ acknowledged: false });
      await s.api.dispose();
    });

    test('a lease acknowledged through the API after the confirm opens, with the refresh held, counts as ok', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-held`);
      await openExpired(page, s.first, s.second);
      for (const l of s.leases) await rowBox(page, l).check();
      await page.getByRole('button', { name: 'Acknowledge selected (2)' }).click();
      const dialog = page.getByRole('dialog', { name: 'Acknowledge 2 expired leases?' });
      await expect(dialog.getByTestId('bulk-ack-row')).toHaveCount(2);
      // Every read of the band from here on waits behind the gate, so the page still draws all three leases.
      let release: () => void = () => undefined;
      const gate = new Promise<void>((resolve) => (release = resolve));
      let reads = 0;
      await page.route('**/api/v1/attention/now?**', async (route) => {
        reads++;
        await gate;
        await route.continue();
      });
      expect((await s.api.post(`/api/v1/leases/${s.leases[0].lease}/ack`, { data: {} })).status()).toBe(200);
      await expect.poll(() => reads, FIVE_SECONDS).toBeGreaterThan(0);
      await expect(rows(page)).toHaveCount(3);
      await dialog.getByRole('button', { name: 'Acknowledge', exact: true }).click();
      // The second acknowledgement of the first lease answers 200 and changes nothing: it counts as ok.
      await expect(page.getByTestId('toast')).toHaveText('Acknowledged 2', FIVE_SECONDS);
      await expect(rows(page)).toHaveCount(3);
      release();
      await expect(rows(page)).toHaveCount(1, FIVE_SECONDS);
      await expect(page.getByTestId('bulk-bar')).toBeHidden();
      await s.api.dispose();
    });

    test('a refused acknowledge leaves its row ticked with the error under it, and the summary counts it', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-fail`);
      const refused = s.leases[1];
      await page.route(`**/api/v1/leases/${refused.lease}/ack`, (route) => route.fulfill(refusal('lease is held elsewhere')));
      await openExpired(page, s.first);
      await page.getByRole('button', { name: 'Acknowledge all (2)', exact: true }).click();
      await page.getByRole('dialog', { name: 'Acknowledge 2 expired leases?' }).getByRole('button', { name: 'Acknowledge', exact: true }).click();
      await expect(page.getByTestId('toast')).toHaveText(`Acknowledged 1, 1 failed: ${refused.lease} lease is held elsewhere`, FIVE_SECONDS);
      await expect(rows(page)).toHaveCount(1, FIVE_SECONDS);
      await expect(rowBox(page, refused)).toBeChecked();
      await expect(count(page)).toHaveText('1 selected');
      await expect(band(page, 'expired').getByTestId('bulk-row-error')).toHaveText('lease is held elsewhere');
      // The batch turned the opener off while it ran; focus comes back to it once the batch ends.
      await expect(page.getByRole('button', { name: 'Acknowledge all (1)', exact: true })).toBeFocused();
      expect(await leaseState(s.api, s.leases[0].lease)).toMatchObject({ acknowledged: true });
      expect(await leaseState(s.api, refused.lease)).toMatchObject({ acknowledged: false });
      await s.api.dispose();
    });

    test('a batch in one band locks the other band and only the running band reports its progress', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-lock`);
      const ref = (await created(s.api, '/api/v1/tasks', { initiative: s.first, title: 'Finished beside' })).ref;
      expect((await s.api.post(`/api/v1/tasks/${ref}/done`, { data: {} })).status()).toBe(200);
      await openExpired(page, s.first);
      const doneBox = band(page, 'done').getByRole('checkbox', { name: `Select ${ref} Finished beside`, exact: true });
      await expect(doneBox).toBeVisible(FIVE_SECONDS);
      const doneBar = band(page, 'done').getByTestId('bulk-bar');
      const expiredBar = band(page, 'expired').getByTestId('bulk-bar');
      const closeSelected = doneBar.getByRole('button', { name: 'Close selected (1)' });
      const ackSelected = expiredBar.getByRole('button', { name: 'Acknowledge selected (1)' });
      await doneBox.check();
      await rowBox(page, s.leases[0]).check();
      await rowBox(page, s.leases[1]).check();
      await rowBox(page, s.leases[1]).uncheck();
      await expect(expiredBar.getByTestId('bulk-count')).toHaveText('1 selected');
      if (vp.name === 'phone') {
        // On the phone each open band with ticks keeps room for its bar under its rows.
        const pad = (key: 'done' | 'expired') => band(page, key).getByTestId('band-rows').evaluate((el) => parseFloat(getComputedStyle(el).paddingBottom));
        for (const [key, bar] of [['done', doneBar], ['expired', expiredBar]] as const) {
          const height = (await bar.boundingBox())!.height;
          expect(height).toBeGreaterThan(0);
          await expect.poll(() => pad(key), FIVE_SECONDS).toBeCloseTo(height, 0);
        }
      }
      // The acknowledge is held at a gate: the Expired bar reports it, the Done bar is locked and reports nothing.
      let releaseAck: () => void = () => undefined;
      const ackGate = new Promise<void>((resolve) => (releaseAck = resolve));
      await page.route(`**/api/v1/leases/${s.leases[0].lease}/ack`, async (route) => {
        await ackGate;
        await route.continue();
      });
      await ackSelected.click();
      await page.getByRole('dialog', { name: 'Acknowledge 1 expired lease?' }).getByRole('button', { name: 'Acknowledge', exact: true }).click();
      await expect(expiredBar.getByTestId('bulk-progress')).toHaveText('Acknowledging 1 of 1', FIVE_SECONDS);
      await expect(doneBar.getByTestId('bulk-progress')).toHaveCount(0);
      await expect(doneBar.getByTestId('bulk-count')).toHaveText('1 selected');
      await expect(closeSelected).toBeDisabled();
      await expect(page.getByRole('button', { name: 'Close all (1)', exact: true })).toBeDisabled();
      releaseAck();
      await expect(page.getByTestId('toast')).toHaveText('Acknowledged 1', FIVE_SECONDS);
      await expect(closeSelected).toBeEnabled(FIVE_SECONDS);
      // Now the other way round: the close is held, the Done bar reports it and the Expired bar reports nothing.
      await rowBox(page, s.leases[1]).check();
      let releaseClose: () => void = () => undefined;
      const closeGate = new Promise<void>((resolve) => (releaseClose = resolve));
      await page.route(`**/api/v1/tasks/${ref}/close`, async (route) => {
        await closeGate;
        await route.continue();
      });
      await closeSelected.click();
      await page.getByRole('dialog', { name: 'Close tasks' }).getByRole('button', { name: 'Close 1', exact: true }).click();
      await expect(doneBar.getByTestId('bulk-progress')).toHaveText('Closing 1 of 1', FIVE_SECONDS);
      await expect(expiredBar.getByTestId('bulk-progress')).toHaveCount(0);
      await expect(expiredBar.getByRole('button', { name: 'Acknowledge selected (1)' })).toBeDisabled();
      await expect(page.getByRole('button', { name: 'Acknowledge all (1)', exact: true })).toBeDisabled();
      releaseClose();
      await expect(page.getByTestId('toast')).toHaveText('Closed 1', FIVE_SECONDS);
      await expect(expiredBar.getByRole('button', { name: 'Acknowledge selected (1)' })).toBeEnabled(FIVE_SECONDS);
      expect(await leaseState(s.api, s.leases[0].lease)).toMatchObject({ acknowledged: true });
      expect(await leaseState(s.api, s.leases[1].lease)).toMatchObject({ acknowledged: false });
      await s.api.dispose();
    });

    // The filter changes to the first initiative alone while its read is held or refused: the rows drawn are still the ones the
    // previous filter read, so the three controls are off and the ticks stay as they are until a read lands (SPEC 11).
    const controls = (page: Page) => [
      page.getByRole('button', { name: /^Acknowledge all \(\d+\)$/ }),
      page.getByRole('button', { name: /^Acknowledge selected \(\d+\)$/ }),
      selectAll(page),
    ];
    const firstOnly = (s: Seed) => (url: URL) => url.pathname === '/api/v1/attention/now' && url.searchParams.getAll('initiative').join(',') === s.first;

    test('a filter change whose read is held turns Acknowledge all, Acknowledge selected and the header checkbox off, keeps the ticks, and turns them on when the read lands', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-held-read`);
      await openExpired(page, s.first, s.second);
      for (const l of s.leases) await rowBox(page, l).check();
      await expect(count(page)).toHaveText('2 selected');
      let release: () => void = () => undefined;
      const gate = new Promise<void>((resolve) => (release = resolve));
      let reached: () => void = () => undefined;
      const arrived = new Promise<void>((resolve) => (reached = resolve));
      await page.route('**/api/v1/attention/now?**', async (route) => {
        if (!firstOnly(s)(new URL(route.request().url()))) return route.continue();
        reached();
        await gate;
        await route.continue();
      });
      await page.goto(`/#/now?initiative=${s.first}`);
      await arrived;
      for (const control of controls(page)) await expect(control).toBeDisabled(FIVE_SECONDS);
      await expect(rows(page)).toHaveCount(3);
      for (const l of s.leases) await expect(rowBox(page, l)).toBeChecked();
      await expect(count(page)).toHaveText('2 selected');
      release();
      await expect(rows(page)).toHaveCount(2, FIVE_SECONDS);
      for (const control of controls(page)) await expect(control).toBeEnabled(FIVE_SECONDS);
      for (const l of s.leases) await expect(rowBox(page, l)).toBeChecked();
      await expect(count(page)).toHaveText('2 selected');
      await s.api.dispose();
    });

    test('a filter change whose read is refused with a 500 keeps the previous rows, the three controls off and the ticks', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-failed-read`);
      await openExpired(page, s.first, s.second);
      for (const l of s.leases) await rowBox(page, l).check();
      await expect(count(page)).toHaveText('2 selected');
      await page.route('**/api/v1/attention/now?**', (route) =>
        firstOnly(s)(new URL(route.request().url()))
          ? route.fulfill({
              status: 500,
              contentType: 'application/problem+json',
              body: JSON.stringify({ type: 'about:blank', title: 'Internal Server Error', status: 500, detail: 'read refused', next: 'Try again.' }),
            })
          : route.continue(),
      );
      await page.goto(`/#/now?initiative=${s.first}`);
      // The read has ended: the error is shown, and the rows are the previous filter's (the other initiative's still drawn).
      await expect(page.getByRole('alert').filter({ hasText: /\S/ }).first()).toBeVisible(FIVE_SECONDS);
      await expect(rows(page)).toHaveCount(3);
      for (const control of controls(page)) await expect(control).toBeDisabled();
      for (const l of s.leases) await expect(rowBox(page, l)).toBeChecked();
      await expect(count(page)).toHaveText('2 selected');
      await s.api.dispose();
    });

    test('collapsing the band hides the bulk bar, and opening it again shows the bar and the same ticked leases', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-collapse`);
      await openExpired(page, s.first);
      for (const l of s.leases) await rowBox(page, l).check();
      await expect(count(page)).toHaveText('2 selected');
      const toggle = band(page, 'expired').getByTestId('band-toggle');
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-expanded', 'false');
      await expect(page.getByTestId('bulk-bar')).toBeHidden();
      // Collapsed, the band draws no row, so its header offers no "all": no select-all and no Acknowledge all.
      await expect(selectAll(page)).toBeHidden();
      await expect(ackAll(page)).toBeHidden();
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-expanded', 'true');
      await expect(page.getByTestId('bulk-bar')).toBeVisible();
      await expect(count(page)).toHaveText('2 selected');
      for (const l of s.leases) await expect(rowBox(page, l)).toBeChecked();
      await expect(selectAll(page)).toBeEnabled();
      await expect(ackAll(page)).toBeEnabled();
      await s.api.dispose();
    });

    test('a collapsed band cannot be ticked or acknowledged through its header, and opening it makes Acknowledge all act on exactly the leases shown', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-hidden`);
      await openExpired(page, s.first);
      const toggle = band(page, 'expired').getByTestId('band-toggle');
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-expanded', 'false');
      await expect(selectAll(page)).toBeHidden();
      await expect(ackAll(page)).toBeHidden();
      await expect(page.getByTestId('bulk-bar')).toBeHidden();
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-expanded', 'true');
      await expect(ackAll(page)).toHaveText(/^Acknowledge all \(\d+\)$/);
      await selectAll(page).check();
      await expect(count(page)).toHaveText(`${s.leases.length} selected`);
      for (const l of s.leases) await expect(rowBox(page, l)).toBeChecked();
      await s.api.dispose();
    });

    test('while a Done, not closed close batch is held, Acknowledge selected and Acknowledge all are off, and on again after its toast', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-cross`);
      const ref = (await created(s.api, '/api/v1/tasks', { initiative: s.first, title: 'Finished across' })).ref;
      expect((await s.api.post(`/api/v1/tasks/${ref}/done`, { data: {} })).status()).toBe(200);
      await openExpired(page, s.first);
      const doneBox = band(page, 'done').getByRole('checkbox', { name: `Select ${ref} Finished across`, exact: true });
      await expect(doneBox).toBeVisible(FIVE_SECONDS);
      await doneBox.check();
      for (const l of s.leases) await rowBox(page, l).check();
      const ackSelected = page.getByRole('button', { name: 'Acknowledge selected (2)', exact: true });
      const ackAll = page.getByRole('button', { name: 'Acknowledge all (2)', exact: true });
      await expect(ackSelected).toBeEnabled();
      await expect(ackAll).toBeEnabled();
      let release: () => void = () => undefined;
      const gate = new Promise<void>((resolve) => (release = resolve));
      await page.route(`**/api/v1/tasks/${ref}/close`, async (route) => {
        await gate;
        await route.continue();
      });
      await page.getByRole('button', { name: 'Close selected (1)' }).click();
      await page.getByRole('dialog', { name: 'Close tasks' }).getByRole('button', { name: 'Close 1', exact: true }).click();
      await expect(band(page, 'done').getByTestId('bulk-progress')).toHaveText('Closing 1 of 1', FIVE_SECONDS);
      await expect(ackSelected).toBeDisabled();
      await expect(ackAll).toBeDisabled();
      await expect(band(page, 'expired').getByTestId('bulk-count')).toHaveText('2 selected');
      release();
      await expect(page.getByTestId('toast')).toHaveText('Closed 1', FIVE_SECONDS);
      await expect(ackSelected).toBeEnabled(FIVE_SECONDS);
      await expect(ackAll).toBeEnabled(FIVE_SECONDS);
      for (const l of s.leases) await expect(rowBox(page, l)).toBeChecked();
      await s.api.dispose();
    });

    // The cross-band batch above ends in a toast; with a refused row the Done bar stays, stuck to the bottom of the screen at the
    // end of the page. The toast is drawn clear of every bar (on the phone it rises above the tallest one), and on the phone a bar
    // scrolled up with its band passes under the top bar rather than over it.
    test('the batch toast is drawn clear of the bulk bars, and a bar scrolled up passes under the phone top bar', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-clear`);
      const refs: string[] = [];
      for (const title of ['Finished clear', 'Finished refused']) {
        const ref = (await created(s.api, '/api/v1/tasks', { initiative: s.first, title })).ref;
        expect((await s.api.post(`/api/v1/tasks/${ref}/done`, { data: {} })).status()).toBe(200);
        refs.push(ref);
      }
      await page.route(`**/api/v1/tasks/${refs[1]}/close`, (route) => route.fulfill(refusal('task is held elsewhere')));
      await openExpired(page, s.first);
      for (const [ref, title] of [[refs[0], 'Finished clear'], [refs[1], 'Finished refused']]) {
        const box = band(page, 'done').getByRole('checkbox', { name: `Select ${ref} ${title}`, exact: true });
        await expect(box).toBeVisible(FIVE_SECONDS);
        await box.check();
      }
      await rowBox(page, s.leases[0]).check();
      const doneBar = band(page, 'done').getByTestId('bulk-bar');
      const expiredBar = band(page, 'expired').getByTestId('bulk-bar');
      await doneBar.getByRole('button', { name: 'Close selected (2)' }).click();
      await page.getByRole('dialog', { name: 'Close tasks' }).getByRole('button', { name: 'Close 2', exact: true }).click();
      const toast = page.getByTestId('toast');
      await expect(toast).toHaveText(`Closed 1, 1 failed: ${refs[1]} task is held elsewhere`, FIVE_SECONDS);
      await expect(doneBar.getByTestId('bulk-count')).toHaveText('1 selected');
      await doneBar.getByRole('button', { name: 'Close selected (1)' }).scrollIntoViewIfNeeded();
      const overlaps = (a: Box, b: Box) => a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
      const toastBox = (await toast.boundingBox())!;
      for (const bar of [doneBar, expiredBar]) expect(overlaps(toastBox, (await bar.boundingBox())!)).toBe(false);
      if (vp.name !== 'phone') return s.api.dispose();
      // The Expired bar is scrolled up to the top of the screen: where it meets the top bar, the top bar is what is drawn.
      const topbar = page.getByTestId('topbar');
      const top = (await topbar.boundingBox())!;
      await page.evaluate((dy) => window.scrollBy(0, dy), (await expiredBar.boundingBox())!.y - top.height / 2);
      await expect.poll(async () => overlaps((await expiredBar.boundingBox())!, top), FIVE_SECONDS).toBe(true);
      const bar = (await expiredBar.boundingBox())!;
      const y = Math.max(bar.y, top.y) + 2;
      const hit = await page.evaluate(([x, y]) => document.elementFromPoint(x, y)?.closest('[data-testid="topbar"]') != null, [bar.x + bar.width / 2, y] as const);
      expect(hit).toBe(true);
      await s.api.dispose();
    });

    test('two batches in a row with the same summary each show a fresh toast', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-again`);
      await openExpired(page, s.first, s.second);
      await rowBox(page, s.leases[0]).check();
      await page.getByRole('button', { name: 'Acknowledge selected (1)' }).click();
      const dialog = page.getByRole('dialog', { name: 'Acknowledge 1 expired lease?' });
      await dialog.getByRole('button', { name: 'Acknowledge', exact: true }).click();
      await expect(page.getByTestId('toast')).toHaveText('Acknowledged 1', FIVE_SECONDS);
      await page.getByTestId('toast').evaluate((el) => el.setAttribute('data-first', 'yes'));
      await rowBox(page, s.leases[1]).check();
      await page.getByRole('button', { name: 'Acknowledge selected (1)' }).click();
      await expect(page.getByTestId('toast')).toHaveAttribute('data-first', 'yes');
      await dialog.getByRole('button', { name: 'Acknowledge', exact: true }).click();
      await expect(page.getByTestId('toast')).not.toHaveAttribute('data-first', 'yes', FIVE_SECONDS);
      await expect(page.getByTestId('toast')).toHaveText('Acknowledged 1');
      await expect(page.getByTestId('toast')).toHaveCount(1);
      expect(await leaseState(s.api, s.leases[1].lease)).toMatchObject({ acknowledged: true });
      await s.api.dispose();
    });

    test('shift-click ticks a range and the select-all checkbox goes mixed, then all', async ({ page, playwright, baseURL }) => {
      const s = await seed(playwright, baseURL, `${vp.name}-range`);
      await openExpired(page, s.first, s.second);
      const boxes = band(page, 'expired').getByTestId('select-row');
      await expect(selectAll(page)).not.toBeChecked();
      await boxes.nth(0).check();
      await expect(selectAll(page)).toHaveAttribute('aria-checked', 'mixed');
      await boxes.nth(2).click({ modifiers: ['Shift'] });
      await expect(count(page)).toHaveText('3 selected');
      for (let n = 0; n < 3; n++) await expect(boxes.nth(n)).toBeChecked();
      await expect(selectAll(page)).toHaveAttribute('aria-checked', 'true');
      await selectAll(page).click();
      await expect(page.getByTestId('bulk-bar')).toBeHidden();
      await s.api.dispose();
    });
  });
}
