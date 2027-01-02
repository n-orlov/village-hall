import { expect, type Page } from '@playwright/test';
import { adminKey, test } from './fixtures';

// R11 breakpoint rule (SPEC 11, "The table-sort rule"): every sorted table, API keys included, exposes its column-header
// buttons from 768 px and only the Sort select below it. Below 768 no header button is visible or focusable (a hidden header
// row is out of the tab order), from 768 px the select is gone and each header button is operable, the table never scrolls
// the page sideways, and where the pointer is coarse a header button keeps a 44 px target. 767, 768 and 1023 px are the
// widths either side of the breakpoint and the one the API keys table used to switch at (1024).
const WIDTHS = [767, 768, 1023] as const;

interface Table {
  name: string;
  /** The fragment to open and the number of sortable columns the table has. */
  hash: (slug: string) => string;
  columns: number;
  /** A locator prefix that scopes the headers to this view. */
  scope: string;
}

const TABLES: Table[] = [
  { name: 'Tasks', hash: () => '#/tasks', columns: 7, scope: '[data-testid=tasks-view]' },
  { name: 'Initiatives', hash: () => '#/initiatives', columns: 5, scope: 'section[aria-labelledby=initiatives-heading]' },
  { name: 'initiative page Tasks', hash: (slug) => `#/i/${slug}`, columns: 6, scope: 'main' },
  { name: 'Archive', hash: () => '#/archive', columns: 4, scope: '[data-testid=archive-view]' },
  { name: 'Actors', hash: () => '#/actors', columns: 4, scope: '[data-testid=actors-view]' },
  { name: 'API keys', hash: () => '#/settings/keys', columns: 6, scope: 'main' },
];

async function seed(page: Page, slug: string, baseURL: string | undefined): Promise<void> {
  const headers = { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'playwright' };
  const api = page.request;
  const post = async (path: string, data: object | undefined, status: number, extra = {}) => {
    const response = await api.post(`${baseURL}${path}`, { data, headers: { ...headers, ...extra } });
    expect(response.status(), `${path} ${await response.text()}`).toBe(status);
    return (await response.json().catch(() => ({}))) as { ref?: string };
  };
  await post('/api/v1/initiatives', { slug, title: `Breakpoint ${slug}` }, 201);
  await post('/api/v1/tasks', { initiative: slug, title: 'Breakpoint open task' }, 201);
  const closed = await post('/api/v1/tasks', { initiative: slug, title: 'Breakpoint closed task' }, 201);
  await post(`/api/v1/tasks/${closed.ref}/close`, { resolution: 'completed' }, 200);
  await post('/api/v1/keys', { name: `${slug}-key` }, 201, { Authorization: `Bearer ${adminKey()}` });
}

const headerButtons = (page: Page, scope: string) => page.locator(`${scope} th [data-testid^="sort-"]`);

for (const width of WIDTHS) {
  test.describe(`sorted tables at ${width}px`, () => {
    test.use({ viewport: { width, height: 900 } });

    for (const table of TABLES) {
      test(`${table.name}: ${width >= 768 ? 'header buttons and no Sort select' : 'the Sort select and no focusable header button'}`, async ({ page, baseURL }) => {
        const slug = `e2e-bp-${table.name.toLowerCase().replace(/[^a-z]+/g, '-')}-${width}`;
        await seed(page, slug, baseURL);
        await page.goto(`/${table.hash(slug)}`);
        const buttons = headerButtons(page, table.scope);
        await expect(buttons).toHaveCount(table.columns);
        const select = page.locator(`${table.scope} [data-testid=sort-select]`);
        if (width < 768) {
          await expect(select).toBeVisible();
          await expect(buttons.locator('visible=true')).toHaveCount(0);
          // A hidden header button takes no focus, from a script or the keyboard.
          const focusable = await buttons.evaluateAll((all) =>
            all.filter((button) => {
              (button as HTMLElement).focus();
              return document.activeElement === button;
            }).length,
          );
          expect(focusable, 'header buttons that take focus below 768 px').toBe(0);
          for (let i = 0; i < 40; i++) {
            await page.keyboard.press('Tab');
            const onHeader = await page.evaluate(() => document.activeElement?.closest('th') !== null && document.activeElement?.closest('th') !== undefined);
            expect(onHeader, 'Tab never lands in a header row below 768 px').toBe(false);
          }
        } else {
          await expect(select).toBeHidden();
          await expect(buttons.locator('visible=true')).toHaveCount(table.columns);
          const first = buttons.first();
          await first.focus();
          await expect(first).toBeFocused();
          await page.keyboard.press('Enter');
          await expect(page.locator(`${table.scope} th[aria-sort]:not([aria-sort=none])`)).toHaveCount(1);
          // The table fits: no sideways scroll of the page, nothing past the right edge.
          const fit = await page.evaluate(() => ({
            scroll: document.documentElement.scrollWidth,
            client: document.documentElement.clientWidth,
            past: [...document.querySelectorAll('main table, main th, main td')].filter((el) => el.getBoundingClientRect().right > document.documentElement.clientWidth + 0.5).length,
          }));
          expect(fit.scroll).toBeLessThanOrEqual(fit.client);
          expect(fit.past, 'table cells past the right edge').toBe(0);
        }
      });
    }
  });
}

// Every header button lies inside its own header cell (it never spills into the next column), and on a coarse pointer it is at
// least 44 x 44 px, in both densities. 800 x 420 is a phone held landscape; 900 and 1024 px are between the breakpoints, where the
// side navigation appears at 1024 and narrows the table again.
async function headerBoxes(page: Page, scope: string) {
  return headerButtons(page, scope).evaluateAll((all) =>
    all.map((button) => {
      const b = button.getBoundingClientRect();
      const cell = button.closest('th')!.getBoundingClientRect();
      return {
        label: button.textContent?.trim() ?? '',
        width: b.width,
        height: b.height,
        inside: b.left >= cell.left - 0.5 && b.right <= cell.right + 0.5,
      };
    }),
  );
}

for (const density of ['sparse', 'compact'] as const) {
  test.describe(`header buttons on a coarse pointer, ${density} density`, () => {
    for (const { width, height } of [
      { width: 768, height: 900 },
      { width: 800, height: 420 },
      { width: 900, height: 900 },
      { width: 1023, height: 900 },
      { width: 1024, height: 768 },
    ]) {
      test.describe(`${width} x ${height}`, () => {
        test.use({ viewport: { width, height }, hasTouch: true });

        for (const table of TABLES) {
          test(`${table.name}: every header button is 44 x 44 px and inside its header cell`, async ({ page, baseURL }) => {
            const slug = `bpt-${density}-${table.name.toLowerCase().replace(/[^a-z]+/g, '')}-${width}`;
            await seed(page, slug, baseURL);
            await page.addInitScript((value) => localStorage.setItem('vh.density.v1', value), density);
            await page.goto(`/${table.hash(slug)}`);
            await expect(page.locator('html')).toHaveAttribute('data-density', density);
            expect(await page.evaluate(() => matchMedia('(pointer: coarse)').matches)).toBe(true);
            await expect(headerButtons(page, table.scope)).toHaveCount(table.columns);
            for (const box of await headerBoxes(page, table.scope)) {
              expect(box.width, `${box.label} width`).toBeGreaterThanOrEqual(44);
              expect(box.height, `${box.label} height`).toBeGreaterThanOrEqual(44);
              expect(box.inside, `${box.label} inside its header cell`).toBe(true);
            }
          });
        }
      });
    }
  });
}

test.describe('header buttons on a fine pointer', () => {
  for (const width of [768, 800, 1024, 1279, 1280]) {
    test.describe(`${width}px`, () => {
      test.use({ viewport: { width, height: 900 } });

      for (const table of TABLES) {
        test(`${table.name}: every header button is inside its header cell`, async ({ page, baseURL }) => {
          const slug = `e2e-bp-fine-${table.name.toLowerCase().replace(/[^a-z]+/g, '-')}-${width}`;
          await seed(page, slug, baseURL);
          await page.goto(`/${table.hash(slug)}`);
          await expect(headerButtons(page, table.scope)).toHaveCount(table.columns);
          for (const box of await headerBoxes(page, table.scope)) expect(box.inside, `${box.label} inside its header cell`).toBe(true);
        });
      }
    });
  }
});
