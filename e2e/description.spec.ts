import AxeBuilder from '@axe-core/playwright';
import { expect, type Locator, type Page, type PlaywrightTestArgs } from '@playwright/test';
import { test } from './fixtures';
import { desktop, layoutViewports, phone } from './viewports';

// Reading a rendered Markdown description on the task page (SPEC 11, Rendered descriptions): a wide table and a wide code
// block scroll in their own boxes, long words and URLs wrap, the page never scrolls sideways, headings stand out by size
// and weight, and axe passes in both themes. A long description collapses in the task dialog and in asks lists, and only
// there (SPEC 11, Long descriptions). Everything is measured by computed style and layout, never by pixels.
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

// Long descriptions: 30 paragraphs between a link on the first line and one far below the cut.
const PARAGRAPHS = Array.from({ length: 30 }, (_, i) => `Paragraph ${i + 1}.`).join('\n\n');
const LONG = `[Shown link](https://example.com/shown)\n\n${PARAGRAPHS}\n\n[Hidden link](https://example.com/hidden)`;
const SHORT = 'Short and whole.';

async function apiFor(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined) {
  const api = await playwright.request.newContext({
    baseURL,
    extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'playwright' },
  });
  const post = async (path: string, data: object, status = 201) => {
    const response = await api.post(path, { data });
    expect(response.status(), `${path} ${await response.text()}`).toBe(status);
    return (await response.json()) as { ref: string };
  };
  return { api, post };
}

async function openPreview(page: Page, ref: string) {
  await page.goto('/#/backlog');
  await page.locator(`[data-testid=backlog-tile][data-ref="${ref}"]`).getByTestId('backlog-tile-title').click();
  const preview = page.getByRole('dialog', { name: `Task ${ref}` });
  await expect(preview.getByTestId('task-description')).toBeVisible();
  return preview;
}

// What is drawn of a description: the height of its text, of the box around it, and that box's fade.
const drawnHeights = (description: Locator) =>
  description.evaluate((el: HTMLElement) => {
    const box = el.parentElement!;
    return { text: el.offsetHeight, box: box.offsetHeight, line: parseFloat(getComputedStyle(el).lineHeight), fade: getComputedStyle(box).maskImage };
  });

// Collapsed: 12 lines of body text are drawn (under the 4 px kept for a focus ring), fading out, and the button says so.
async function expectCollapsed(scope: Locator, description: Locator) {
  await expect(scope.getByRole('button', { name: 'Show more' })).toHaveAttribute('aria-expanded', 'false');
  const drawn = await drawnHeights(description);
  expect(Math.abs(drawn.box - 4 - 12 * drawn.line)).toBeLessThanOrEqual(1);
  expect(drawn.text).toBeGreaterThan(drawn.box);
  expect(drawn.fade).toContain('linear-gradient');
}

async function expectWhole(description: Locator) {
  const drawn = await drawnHeights(description);
  expect(drawn.box).toBe(drawn.text);
  expect(drawn.fade).toBe('none');
}

async function expectExpanded(scope: Locator, description: Locator) {
  await expect(scope.getByRole('button', { name: 'Show less' })).toHaveAttribute('aria-expanded', 'true');
  await expectWhole(description);
}

// A description on its own page: drawn in full, all 30 paragraphs of it, with nothing around it that could cut or fade it.
async function expectInFull(description: Locator) {
  await expect(description).toContainText('Paragraph 30.');
  const drawn = await description.evaluate((el: HTMLElement) => ({ height: el.offsetHeight, line: parseFloat(getComputedStyle(el).lineHeight) }));
  expect(drawn.height).toBeGreaterThan(30 * drawn.line);
  await expect(description).toHaveCSS('max-height', 'none');
  await expect(description.locator('..')).toHaveCSS('max-height', 'none');
  await expect(description.locator('..')).toHaveCSS('mask-image', 'none');
}

async function expectNoButton(scope: Locator) {
  await expect(scope.getByRole('button', { name: /^Show (more|less)$/ })).toHaveCount(0);
}

async function seedPreviews(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, slug: string, long = LONG) {
  const { api, post } = await apiFor(playwright, baseURL);
  await post('/api/v1/initiatives', { slug, title: slug });
  const longTask = (await post('/api/v1/tasks', { initiative: slug, title: 'Long description', description: long })).ref;
  const shortTask = (await post('/api/v1/tasks', { initiative: slug, title: 'Short description', description: SHORT })).ref;
  return { api, longTask, shortTask };
}

for (const vp of layoutViewports) {
  test.describe(`long descriptions, ${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size });

    test('a Backlog preview collapses a long description and not a short one, and the task page shows it in full', async ({ page, playwright, baseURL }) => {
      const { longTask, shortTask } = await seedPreviews(playwright, baseURL, `e2e-desc-preview-${vp.name}`);
      const preview = await openPreview(page, longTask);
      const description = preview.getByTestId('task-description');
      await expectCollapsed(preview, description);
      // Expanding scrolls nothing: the reader stays where the text was cut.
      await preview.getByRole('button', { name: 'Show more' }).scrollIntoViewIfNeeded();
      const top = (await description.boundingBox())!.y;
      await preview.getByRole('button', { name: 'Show more' }).click();
      await expectExpanded(preview, description);
      expect((await description.boundingBox())!.y).toBeCloseTo(top, 0);
      await preview.getByRole('button', { name: 'Show less' }).click();
      await expectCollapsed(preview, description);
      await expect(preview.getByRole('button', { name: 'Show more' })).toBeInViewport();

      await preview.getByTestId('preview-open').click();
      await expectInFull(page.getByTestId('task-main').getByTestId('task-description'));
      await expectNoButton(page.locator('#main'));

      const short = await openPreview(page, shortTask);
      await expect(short.getByTestId('task-description')).toHaveText(SHORT);
      await expectWhole(short.getByTestId('task-description'));
      await expectNoButton(short);
    });

    test('asks lists collapse long ask details; the pages’ descriptions, notes and the Answer dialog do not', async ({ page, playwright, baseURL }) => {
      const { post } = await apiFor(playwright, baseURL);
      const slug = `e2e-desc-asks-${vp.name}`;
      await post('/api/v1/initiatives', { slug, title: slug, description: LONG });
      const task = (await post('/api/v1/tasks', { initiative: slug, title: 'Asks with details', description: LONG })).ref;
      const ask = (await post('/api/v1/asks', { task, question: 'Which way?', details: LONG })).ref;
      await post('/api/v1/notes', { task, summary: 'Long note', body: LONG });

      await page.goto(`/#/t/${task}`);
      const listed = page.getByTestId('task-asks').locator(`[data-ref="${ask}"]`);
      await expectCollapsed(listed, listed.getByTestId('ask-details'));
      await listed.getByRole('button', { name: 'Show more' }).click();
      await expectExpanded(listed, listed.getByTestId('ask-details'));
      await expectNoButton(page.getByTestId('task-main'));
      await page.getByRole('button', { name: /^Show body of / }).click();
      await expect(page.getByTestId('note-body')).toContainText('Paragraph 30.');
      await expectNoButton(page.getByTestId('task-main'));

      await listed.getByRole('button', { name: `Answer ${ask}` }).click();
      const answer = page.getByRole('dialog', { name: 'Answer ask' });
      await expect(answer.getByTestId('answer-details')).toContainText('Paragraph 30.');
      await expectNoButton(answer);

      await page.goto(`/#/i/${slug}`);
      const onInitiative = page.locator(`[data-testid=ask][data-ref="${ask}"]`);
      await expectCollapsed(onInitiative, onInitiative.getByTestId('ask-details'));
      await expectInFull(page.getByTestId('initiative-description'));
      // The only button on the page is the ask's.
      await expect(page.getByRole('button', { name: /^Show (more|less)$/ })).toHaveCount(1);
    });
  });

  for (const theme of themes) {
    test.describe(`long descriptions, ${vp.name} ${vp.size.width}x${vp.size.height}, ${theme} theme`, () => {
      test.use({ viewport: vp.size, colorScheme: theme });

      test('axe finds nothing serious or critical on a collapsed and an expanded description', async ({ page, playwright, baseURL }) => {
        const { longTask } = await seedPreviews(playwright, baseURL, `e2e-desc-long-axe-${vp.name}-${theme}`);
        await page.emulateMedia({ reducedMotion: 'reduce' });
        const preview = await openPreview(page, longTask);
        await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
        const check = async () => {
          const { violations } = await new AxeBuilder({ page }).include('[data-testid=task-preview]').analyze();
          const blocking = violations.filter((v) => v.impact === 'serious' || v.impact === 'critical');
          expect(blocking.map((v) => ({ rule: v.id, nodes: v.nodes.map((n) => n.failureSummary) }))).toEqual([]);
        };
        await expectCollapsed(preview, preview.getByTestId('task-description'));
        await check();
        await preview.getByRole('button', { name: 'Show more' }).click();
        await expectExpanded(preview, preview.getByTestId('task-description'));
        await check();
      });
    });
  }
}

test.describe(`long descriptions as they change, ${desktop.name}`, () => {
  test.use({ viewport: desktop.size });

  test('the button appears when the width shrinks', async ({ page, playwright, baseURL }) => {
    const { longTask } = await seedPreviews(playwright, baseURL, 'e2e-desc-shrink', 'word '.repeat(130));
    const preview = await openPreview(page, longTask);
    const description = preview.getByTestId('task-description');
    const wide = await drawnHeights(description);
    expect(wide.text).toBeLessThanOrEqual(12 * wide.line + 1);
    await expectNoButton(preview);

    await page.setViewportSize(phone.size);
    await expectCollapsed(preview, description);
  });

  test('keyboard focus on a link in the hidden part expands the description', async ({ page, playwright, baseURL }) => {
    const { longTask } = await seedPreviews(playwright, baseURL, 'e2e-desc-focus');
    const preview = await openPreview(page, longTask);
    const description = preview.getByTestId('task-description');
    await expectCollapsed(preview, description);
    await expect(preview.getByTestId('preview-close')).toBeFocused();

    // The link on the first line is in view: focus leaves the description collapsed, without the fade over its ring.
    await page.keyboard.press('Tab');
    await expect(preview.getByRole('link', { name: 'Shown link' })).toBeFocused();
    await expect(preview.getByRole('button', { name: 'Show more' })).toHaveAttribute('aria-expanded', 'false');
    await expect(description.locator('..')).toHaveCSS('mask-image', 'none');

    await page.keyboard.press('Tab');
    await expect(preview.getByRole('link', { name: 'Hidden link' })).toBeFocused();
    await expectExpanded(preview, description);
    await expect(preview.getByRole('link', { name: 'Hidden link' })).toBeInViewport();
  });

  test('an expanded description stays expanded through a live refresh', async ({ page, playwright, baseURL }) => {
    const { api, longTask } = await seedPreviews(playwright, baseURL, 'e2e-desc-refresh');
    const preview = await openPreview(page, longTask);
    const description = preview.getByTestId('task-description');
    await preview.getByRole('button', { name: 'Show more' }).click();
    await expectExpanded(preview, description);

    const changed = await api.patch(`/api/v1/tasks/${longTask}`, { data: { description: `${LONG}\n\nAdded while open.` } });
    expect(changed.status(), await changed.text()).toBe(200);
    await expect(description).toContainText('Added while open.', { timeout: 5000 });
    await expectExpanded(preview, description);
  });
});
