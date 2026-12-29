import AxeBuilder from '@axe-core/playwright';
import { type Locator, type Page, type PlaywrightTestArgs } from '@playwright/test';
import { expect, test } from './fixtures';
import { showAllBands } from './now';
import { layoutViewports, phone } from './viewports';

// The Answer dialog (SPEC 11): the question stays at the top, the refusal, Send answer and Cancel stay at the bottom, and
// only what is between them scrolls. Below 640 px it fills the screen, inside the safe areas; from 640 px up it is a
// centred box about 70ch wide and as tall as its content, up to the viewport less a small margin.
const themes = ['light', 'dark'] as const;

const paragraphs = (n: number) => Array.from({ length: n }, (_, i) => `Paragraph ${i + 1} of the details, long enough to say something.`).join('\n\n');
const LONG = paragraphs(40);
const QUESTION_200 = 'Which of the two ways should the next step of this work take, given all that the details say? '.repeat(3).slice(0, 199) + '?';

async function apiFor(playwright: PlaywrightTestArgs['playwright'], baseURL: string | undefined, slug: string) {
  const api = await playwright.request.newContext({
    baseURL,
    extraHTTPHeaders: { Authorization: `Bearer ${process.env.E2E_API_KEY}`, 'Board-Actor': 'playwright' },
  });
  const post = async (path: string, data: object) => {
    const response = await api.post(path, { data });
    expect(response.status(), `${path} ${await response.text()}`).toBe(201);
    return (await response.json()) as { ref: string };
  };
  await post('/api/v1/initiatives', { slug, title: slug });
  return { api, post };
}

const panel = (page: Page) => page.getByTestId('dialog');

async function openFromNow(page: Page, slug: string, ref: string) {
  await page.goto(`/#/now?initiative=${slug}`);
  await showAllBands(page);
  await page.getByRole('button', { name: `Answer ${ref}` }).click();
  await expect(page.getByTestId('answer-question')).toContainText(ref);
}

// The panel as drawn once its entry animation is over, so that its box is where it stays.
async function settledBox(page: Page, part: Locator = panel(page)) {
  await panel(page).evaluate((el) => Promise.all(el.getAnimations().map((a) => a.finished)));
  return (await part.boundingBox())!;
}

// The elements of the dialog that scroll up and down, by test id.
const scrollers = (page: Page) =>
  panel(page).evaluate((root) =>
    [root, ...root.querySelectorAll<HTMLElement>('*')]
      .filter((el) => /auto|scroll/.test(getComputedStyle(el).overflowY) && el.scrollHeight > el.clientHeight)
      .map((el) => el.getAttribute('data-testid')),
  );

// Wheels over an element and waits for the frames in which a scroll would land.
async function wheelOver(page: Page, target: Locator) {
  await target.hover({ position: { x: 4, y: 4 } });
  await page.mouse.wheel(0, 600);
  await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
}

// The middle alone scrolls, and with it at its end the question and the footer are where they were; the page stays put.
async function expectPinned(page: Page) {
  const question = page.getByTestId('answer-question');
  const footer = page.getByTestId('answer-footer');
  const middle = page.getByTestId('answer-scroll');
  await expect(page.getByTestId('answer-details')).toContainText('Paragraph 40');
  expect(await scrollers(page)).toEqual(['answer-scroll']);
  const before = { question: await settledBox(page, question), footer: await settledBox(page, footer) };
  const scrollY = await page.evaluate(() => window.scrollY);

  await middle.evaluate((el) => el.scrollTo(0, el.scrollHeight));
  await expect(page.getByTestId('answer-initiative')).toBeInViewport({ ratio: 1 });
  await expect(question).toBeInViewport({ ratio: 1 });
  await expect(footer.getByRole('button', { name: 'Send answer' })).toBeInViewport({ ratio: 1 });
  await expect(footer.getByRole('button', { name: 'Cancel' })).toBeInViewport({ ratio: 1 });
  expect({ question: await settledBox(page, question), footer: await settledBox(page, footer) }).toEqual(before);

  await expect(page.locator('html')).toHaveCSS('overflow', 'hidden');
  for (const part of [middle, question, footer]) await wheelOver(page, part);
  expect(await page.evaluate(() => window.scrollY)).toBe(scrollY);
}

// An answer that cannot be sent: the refusal is in the footer, in view.
async function expectRefusalInFooter(page: Page) {
  await page.getByRole('button', { name: 'Send answer' }).click();
  const error = page.getByTestId('answer-footer').getByTestId('dialog-error');
  await expect(error).toContainText('Write an answer');
  await expect(error).toBeInViewport({ ratio: 1 });
}

for (const vp of layoutViewports) {
  test.describe(`Answer dialog, ${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size });

    test('long details scroll between the question and the footer on Now, the task page and the initiative page', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-answer-long-${vp.name}`;
      const { post } = await apiFor(playwright, baseURL, slug);
      // A long description, so that the task page behind the dialog could scroll.
      const task = (await post('/api/v1/tasks', { initiative: slug, title: 'Long ask', description: LONG })).ref;
      const ask = (await post('/api/v1/asks', { task, question: 'Which way?', details: LONG, options: ['Left', 'Right'] })).ref;
      const dialog = page.getByRole('dialog');
      const answerButton = page.getByRole('button', { name: `Answer ${ask}` });
      const check = async () => {
        await expectPinned(page);
        await expectRefusalInFooter(page);
        await dialog.getByRole('button', { name: 'Cancel' }).click();
        await expect(dialog).toHaveCount(0);
      };

      await openFromNow(page, slug, ask);
      await check();

      await page.goto(`/#/t/${task}`);
      await answerButton.click();
      expect(await page.evaluate(() => document.documentElement.scrollHeight > window.innerHeight)).toBe(true);
      await check();

      await page.goto(`/#/i/${slug}`);
      await answerButton.click();
      await check();
    });

    test('a plain ask with no options is answered', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-answer-plain-${vp.name}`;
      const { api, post } = await apiFor(playwright, baseURL, slug);
      const ask = (await post('/api/v1/asks', { initiative: slug, question: 'What now?' })).ref;
      await openFromNow(page, slug, ask);
      await expect(page.getByTestId('answer-options')).toHaveCount(0);
      await expect(page.getByTestId('answer-details')).toHaveCount(0);
      expect(await scrollers(page)).toEqual([]);
      await page.getByRole('textbox', { name: 'Answer' }).fill('Ship it on Friday');
      await page.getByRole('button', { name: 'Send answer' }).click();
      await expect(page.getByTestId('toast')).toHaveText(`Answered ${ask}`);
      await expect(page.getByRole('dialog')).toHaveCount(0);
      expect(await (await api.get(`/api/v1/asks/${ask}`)).json()).toMatchObject({ state: 'answered', answer: 'Ship it on Friday' });
    });
  });

  for (const theme of themes) {
    test.describe(`Answer dialog, ${vp.name} ${vp.size.width}x${vp.size.height}, ${theme} theme`, () => {
      test.use({ viewport: vp.size, colorScheme: theme });

      test('axe finds nothing serious or critical', async ({ page, playwright, baseURL }) => {
        const slug = `e2e-answer-axe-${vp.name}-${theme}`;
        const { post } = await apiFor(playwright, baseURL, slug);
        const ask = (await post('/api/v1/asks', { initiative: slug, question: 'Readable?', details: LONG, options: ['Yes', 'No'] })).ref;
        await page.emulateMedia({ reducedMotion: 'reduce' });
        await openFromNow(page, slug, ask);
        await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
        await expectRefusalInFooter(page);
        const { violations } = await new AxeBuilder({ page }).include('[role=dialog]').analyze();
        const blocking = violations.filter((v) => v.impact === 'serious' || v.impact === 'critical');
        expect(blocking.map((v) => ({ rule: v.id, nodes: v.nodes.map((n) => n.failureSummary) }))).toEqual([]);
      });
    });
  }
}

test.describe(`Answer dialog with a 200-character question, ${phone.size.width}x${phone.size.height}`, () => {
  test.use({ viewport: phone.size });

  test('the middle part still scrolls and the note in it is reached', async ({ page, playwright, baseURL }) => {
    const slug = 'e2e-answer-200';
    const { api, post } = await apiFor(playwright, baseURL, slug);
    expect(QUESTION_200).toHaveLength(200);
    const ask = (await post('/api/v1/asks', { initiative: slug, question: QUESTION_200, details: LONG })).ref;
    await openFromNow(page, slug, ask);
    await expect(page.getByTestId('answer-question')).toContainText(QUESTION_200);
    await expect(page.getByTestId('answer-question')).toBeInViewport({ ratio: 1 });

    const middle = page.getByTestId('answer-scroll');
    const room = await middle.evaluate((el) => ({ height: el.clientHeight, content: el.scrollHeight }));
    expect(room.height).toBeGreaterThan(phone.size.height / 2);
    expect(room.content).toBeGreaterThan(room.height);
    const note = page.getByRole('textbox', { name: 'Answer' });
    await note.scrollIntoViewIfNeeded();
    await expect(note).toBeInViewport({ ratio: 1 });
    await note.fill('The first way');
    await page.getByRole('button', { name: 'Send answer' }).click();
    await expect(page.getByTestId('toast')).toHaveText(`Answered ${ask}`);
    expect(await (await api.get(`/api/v1/asks/${ask}`)).json()).toMatchObject({ answer: 'The first way' });
  });
});

test.describe('Answer dialog layout by width', () => {
  test.use({ viewport: { width: 639, height: 800 } });

  test('fills the screen at 639 px and is a centred box from 640 px', async ({ page, playwright, baseURL }) => {
    const slug = 'e2e-answer-width';
    const { post } = await apiFor(playwright, baseURL, slug);
    const short = (await post('/api/v1/asks', { initiative: slug, question: 'Short?' })).ref;
    const long = (await post('/api/v1/asks', { initiative: slug, question: 'Long?', details: LONG })).ref;

    for (const ref of [short, long]) {
      await page.setViewportSize({ width: 639, height: 800 });
      await openFromNow(page, slug, ref);
      expect(await settledBox(page)).toEqual({ x: 0, y: 0, width: 639, height: 800 });
      await expect(panel(page)).toHaveCSS('border-top-left-radius', '0px');

      await page.setViewportSize({ width: 640, height: 800 });
      const box = await settledBox(page);
      expect(box.x).toBeCloseTo(16, 0);
      expect(box.width).toBeCloseTo(608, 0);
      expect(box.y).toBeCloseTo((800 - box.height) / 2, 0);
      await expect(panel(page)).not.toHaveCSS('border-top-left-radius', '0px');
      if (ref === short) {
        expect(box.height).toBeLessThan(600);
        expect(await scrollers(page)).toEqual([]);
      } else {
        expect(box.height).toBeCloseTo(800 - 32, 0);
        expect(await scrollers(page)).toEqual(['answer-scroll']);
      }
      await page.getByRole('button', { name: 'Cancel' }).click();
    }

    // With room to spare the text is 70ch wide.
    await page.setViewportSize({ width: 1440, height: 900 });
    await openFromNow(page, slug, long);
    const widths = await page.getByTestId('answer-scroll').evaluate((el) => {
      const probe = document.createElement('div');
      probe.style.width = '70ch';
      el.append(probe);
      const ch70 = probe.getBoundingClientRect().width;
      probe.remove();
      return { ch70, text: el.querySelector('[data-testid=answer-details]')!.getBoundingClientRect().width };
    });
    expect(Math.abs(widths.text - widths.ch70)).toBeLessThanOrEqual(2);
  });
});

test.describe(`Answer dialog inside the safe areas, ${phone.size.width}x${phone.size.height}`, () => {
  test.use({ viewport: phone.size });

  test('keeps the question and the footer clear of them', async ({ page, playwright, baseURL }) => {
    const slug = 'e2e-answer-safe';
    const { post } = await apiFor(playwright, baseURL, slug);
    const ask = (await post('/api/v1/asks', { initiative: slug, question: 'Clear of the notch?', details: LONG })).ref;
    const devtools = await page.context().newCDPSession(page);
    await devtools.send('Emulation.setSafeAreaInsetsOverride' as never, { insets: { top: 47, bottom: 34 } } as never);
    await openFromNow(page, slug, ask);
    expect(await settledBox(page)).toEqual({ x: 0, y: 0, ...phone.size });
    expect((await settledBox(page, page.getByTestId('answer-question'))).y).toBe(47);
    const footer = await settledBox(page, page.getByTestId('answer-footer'));
    expect(footer.y + footer.height).toBe(phone.size.height - 34);
  });
});
