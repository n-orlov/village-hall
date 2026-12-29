import AxeBuilder from '@axe-core/playwright';
import { expect, type Locator, type Page, type PlaywrightTestArgs } from '@playwright/test';
import { test } from './fixtures';
import { layoutViewports } from './viewports';

// Reading a rendered Markdown description on the task page (SPEC 11, Rendered descriptions): a wide table and a wide code
// block scroll in their own boxes, long words and URLs wrap, the page never scrolls sideways, headings stand out by size
// and weight, and axe passes in both themes. Everything is measured by computed style and layout, never by pixels.
const themes = ['light', 'dark'] as const;
const LONG_WORD = 'w'.repeat(300);
const LONG_URL = `https://example.com/${'a'.repeat(300)}`;
const columns = Array.from({ length: 12 }, (_, i) => `wideColumnNumber${i}`);
const DESCRIPTION = [
  '# Heading three',
  '## Heading four',
  '### Heading five',
  '#### Heading six',
  'Body paragraph with `inline code`, [a link](https://example.com/) and **bold**.',
  LONG_WORD,
  LONG_URL,
  `| ${columns.join(' | ')} |\n|${' --- |'.repeat(columns.length)}\n| ${columns.join(' | ')} |`,
  `\`\`\`\n${'const value = other; '.repeat(20)}\n\`\`\``,
  '> A quoted line with `code` and [a quoted link](https://example.com/q).',
].join('\n\n');

async function openDescription(page: Page, playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, slug: string): Promise<Locator> {
  const api = await playwright.request.newContext({
    baseURL,
    extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'playwright' },
  });
  const initiative = await api.post('/api/v1/initiatives', { data: { slug, title: slug } });
  expect(initiative.status(), await initiative.text()).toBe(201);
  const task = await api.post('/api/v1/tasks', { data: { initiative: slug, title: 'Reads well', description: DESCRIPTION } });
  expect(task.status(), await task.text()).toBe(201);
  await page.goto(`/#/t/${((await task.json()) as { ref: string }).ref}`);
  const description = page.getByTestId('task-description');
  await expect(description).toBeVisible();
  return description;
}

const style = (element: Locator) =>
  element.evaluate((el) => {
    const s = getComputedStyle(el);
    return { fontSize: parseFloat(s.fontSize), fontWeight: Number(s.fontWeight), lineHeight: parseFloat(s.lineHeight) };
  });

// How many lines the element's text is drawn on, and whether every one of them is inside the box.
const textLines = async (element: Locator, box: Locator) =>
  element.evaluate((el, outer) => {
    const range = document.createRange();
    range.selectNodeContents(el);
    const rects = Array.from(range.getClientRects());
    const bounds = (outer as Element).getBoundingClientRect();
    return {
      lines: new Set(rects.map((r) => Math.round(r.top))).size,
      inside: rects.every((r) => r.left >= bounds.left - 0.5 && r.right <= bounds.right + 0.5),
    };
  }, await box.elementHandle());

async function expectScrollsInItsBox(box: Locator) {
  const measured = await box.evaluate((el) => {
    el.scrollLeft = el.scrollWidth;
    return { scrollWidth: el.scrollWidth, clientWidth: el.clientWidth, scrolled: el.scrollLeft };
  });
  expect(measured.scrollWidth).toBeGreaterThan(measured.clientWidth);
  expect(measured.scrolled).toBeGreaterThan(0);
}

for (const vp of layoutViewports) {
  test.describe(`${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size });

    test('a wide table and a wide code block scroll, long words wrap and the page does not scroll sideways', async ({ page, playwright, baseURL }) => {
      const description = await openDescription(page, playwright, baseURL, `e2e-desc-layout-${vp.name}`);
      await expectScrollsInItsBox(description.locator('.md-table'));
      await expectScrollsInItsBox(description.locator('pre'));
      for (const scroller of ['html', '#main']) {
        const overflow = await page.locator(scroller).evaluate((el) => el.scrollWidth - el.clientWidth);
        expect(overflow, scroller).toBeLessThanOrEqual(0);
      }

      const word = description.locator('p', { hasText: LONG_WORD });
      const url = description.getByRole('link', { name: LONG_URL });
      for (const long of [word, url]) {
        const drawn = await textLines(long, description);
        expect(drawn.lines).toBeGreaterThan(1);
        expect(drawn.inside).toBe(true);
      }
    });

    test('line height, headings, quotes, code and links are styled for reading', async ({ page, playwright, baseURL }) => {
      const description = await openDescription(page, playwright, baseURL, `e2e-desc-style-${vp.name}`);
      const paragraph = description.locator('p', { hasText: 'Body paragraph' });
      const body = await style(paragraph);
      for (const measured of [await style(description), body]) {
        const ratio = measured.lineHeight / measured.fontSize;
        expect(ratio).toBeGreaterThanOrEqual(1.5 - 0.001);
        expect(ratio).toBeLessThanOrEqual(1.6 + 0.001);
      }
      for (const level of ['h3', 'h4', 'h5', 'h6']) {
        const heading = await style(description.locator(level));
        expect(heading.fontSize, `${level} font-size`).toBeGreaterThan(body.fontSize);
        expect(heading.fontWeight, `${level} font-weight`).toBeGreaterThan(body.fontWeight);
      }
      // Blocks stand apart.
      const above = (await description.locator('h6').boundingBox())!;
      const below = (await paragraph.boundingBox())!;
      expect(below.y - (above.y + above.height)).toBeGreaterThanOrEqual(8);

      await expect(description.locator('blockquote')).toHaveCSS('border-left-style', 'solid');
      await expect(description.locator('blockquote')).toHaveCSS('border-left-width', '3px');
      await expect(paragraph.locator('code')).not.toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
      await expect(description.locator('pre code')).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
      expect((await paragraph.getByRole('link').boundingBox())!.height).toBeGreaterThanOrEqual(44);
    });
  });

  for (const theme of themes) {
    test.describe(`${vp.name} ${vp.size.width}x${vp.size.height}, ${theme} theme`, () => {
      test.use({ viewport: vp.size, colorScheme: theme });

      test('axe finds nothing serious or critical on the description', async ({ page, playwright, baseURL }) => {
        await openDescription(page, playwright, baseURL, `e2e-desc-axe-${vp.name}-${theme}`);
        await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
        const { violations } = await new AxeBuilder({ page }).include('[data-testid=task-description]').analyze();
        const blocking = violations.filter((v) => v.impact === 'serious' || v.impact === 'critical');
        expect(blocking.map((v) => ({ rule: v.id, nodes: v.nodes.map((n) => n.failureSummary) }))).toEqual([]);
      });
    });
  }
}
