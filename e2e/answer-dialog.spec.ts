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
        const rich = 'Some `code`, a [link](#/notes) and a quote:\n\n> Quoted.\n\n| a | b |\n|---|---|\n| 1 | 2 |';
        const options = [{ label: 'Yes', description: rich, recommended: true }, { label: 'No', description: rich }];
        const single = (await post('/api/v1/asks', { initiative: slug, question: 'Readable?', details: LONG, options })).ref;
        const multi = (await post('/api/v1/asks', { initiative: slug, question: 'Readable too?', multi: true, options })).ref;
        await page.emulateMedia({ reducedMotion: 'reduce' });
        const analyze = async () => {
          const { violations } = await new AxeBuilder({ page }).include('[role=dialog]').analyze();
          const blocking = violations.filter((v) => v.impact === 'serious' || v.impact === 'critical');
          expect(blocking.map((v) => ({ rule: v.id, nodes: v.nodes.map((n) => n.failureSummary) }))).toEqual([]);
        };
        // Each kind of card, once with the recommended one picked and once with nothing picked and the refusal shown.
        for (const ref of [single, multi]) {
          await openFromNow(page, slug, ref);
          await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
          const yes = page.getByTestId('answer-option').first();
          await expect(yes.getByTestId('answer-check')).toBeVisible();
          // axe takes a label scrolled out of sight for a hidden one, so the cards are brought into view.
          await page.getByTestId('answer-options').evaluate((el) => el.scrollIntoView({ block: 'start' }));
          await analyze();
          await yes.getByTestId('answer-option-label').click();
          await expect(yes.getByTestId('answer-check')).toBeHidden();
          await expectRefusalInFooter(page);
          await analyze();
          await page.getByRole('button', { name: 'Cancel' }).click();
        }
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
      // The frame follows the visual viewport's resize event, which comes after the new width has been laid out.
      await expect.poll(async () => (await settledBox(page)).width).toBeCloseTo(608, 0);
      const box = await settledBox(page);
      expect(box.x).toBeCloseTo(16, 0);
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

// Chromium in a test has no on-screen keyboard, so the page gets a visual viewport of its own, which the test resizes and
// scrolls as the keyboard would.
async function fakeVisualViewport(page: Page) {
  await page.addInitScript(() => {
    const fake = Object.assign(new EventTarget(), { offsetTop: 0, offsetLeft: 0, width: window.innerWidth, height: window.innerHeight });
    Object.defineProperty(window, 'visualViewport', { configurable: true, value: fake });
  });
}

const changeVisualViewport = (page: Page, type: 'resize' | 'scroll', change: { offsetTop?: number; height?: number }) =>
  page.evaluate(
    ([type, change]) => {
      Object.assign(window.visualViewport!, change);
      window.visualViewport!.dispatchEvent(new Event(type));
    },
    [type, change] as const,
  );

// Each part lies wholly inside the visual viewport, by its own box: the page's idea of "in view" is the layout viewport.
async function expectInside(page: Page, parts: Locator[], { offsetTop, height }: { offsetTop: number; height: number }) {
  for (const part of parts) {
    const box = await settledBox(page, part);
    expect(box.y).toBeGreaterThanOrEqual(offsetTop - 0.5);
    expect(box.y + box.height).toBeLessThanOrEqual(offsetTop + height + 0.5);
  }
}

for (const vp of layoutViewports) {
  test.describe(`Answer dialog with an on-screen keyboard, ${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size });

    test('the footer and the focused note stay inside the visual viewport', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-answer-keyboard-${vp.name}`;
      const { post } = await apiFor(playwright, baseURL, slug);
      const ask = (await post('/api/v1/asks', { initiative: slug, question: 'Above the keyboard?', details: LONG })).ref;
      await fakeVisualViewport(page);
      await openFromNow(page, slug, ask);
      const note = page.getByRole('textbox', { name: 'Answer' });
      const parts = [page.getByTestId('answer-question'), note, page.getByTestId('answer-footer')];
      await note.focus();
      // The note as low in the middle as it goes, where a shorter dialog would leave it out of sight.
      await note.evaluate((el) => el.scrollIntoView({ block: 'end' }));

      const height = vp.size.height - 340;
      await changeVisualViewport(page, 'resize', { height });
      await expectInside(page, parts, { offsetTop: 0, height });

      await changeVisualViewport(page, 'scroll', { offsetTop: 100 });
      await expectInside(page, parts, { offsetTop: 100, height });
      await expect(note).toBeFocused();
      // The backdrop still covers the whole page.
      expect(await page.getByTestId('dialog-backdrop').boundingBox()).toEqual({ x: 0, y: 0, ...vp.size });

      // The keyboard closes.
      await changeVisualViewport(page, 'resize', { offsetTop: 0, height: vp.size.height });
      await expectInside(page, parts, { offsetTop: 0, height: vp.size.height });
    });
  });
}

test.describe('Answer dialog with an on-screen keyboard over a phone on its side, 844x390', () => {
  test.use({ viewport: { width: 844, height: 390 } });

  test('a long question gives way so that the footer stays in sight', async ({ page, playwright, baseURL }) => {
    const slug = 'e2e-answer-keyboard-side';
    const { post } = await apiFor(playwright, baseURL, slug);
    const ask = (await post('/api/v1/asks', { initiative: slug, question: QUESTION_200, details: LONG })).ref;
    await fakeVisualViewport(page);
    await openFromNow(page, slug, ask);
    const footer = page.getByTestId('answer-footer');
    await page.getByRole('textbox', { name: 'Answer' }).focus();
    await changeVisualViewport(page, 'resize', { height: 200 });
    await expectInside(page, [page.getByTestId('answer-question'), footer], { offsetTop: 0, height: 200 });
    // Some of the middle is left, with the note in it.
    const middle = await settledBox(page, page.getByTestId('answer-scroll'));
    const note = await settledBox(page, page.getByRole('textbox', { name: 'Answer' }));
    expect(Math.min(note.y + note.height, middle.y + middle.height) - Math.max(note.y, middle.y)).toBeGreaterThan(20);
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

// The colour a token such as --accent is drawn in, as computed styles give it.
const tokenColour = (page: Page, token: string) =>
  page.evaluate((name) => {
    const probe = document.body.appendChild(document.createElement('span'));
    probe.style.color = `var(${name})`;
    const colour = getComputedStyle(probe).color;
    probe.remove();
    return colour;
  }, token);

const card = (page: Page, label: string) => page.getByTestId('answer-option').filter({ has: page.getByTestId('answer-option-label').getByText(label, { exact: true }) });

// What shows that a card is picked: its control filled, its border, its tint and its check mark.
const looks = async (option: Locator) => ({
  control: await option.getByTestId('answer-control').evaluate((el) => getComputedStyle(el).backgroundColor),
  border: await option.evaluate((el) => getComputedStyle(el).borderTopColor),
  tint: await option.evaluate((el) => getComputedStyle(el).backgroundColor),
  check: await option.getByTestId('answer-check').isVisible(),
});

const NO_TINT = 'rgba(0, 0, 0, 0)';

// A click on the card below and beside its control: on the description's plain text.
const clickBody = (option: Locator) => option.getByText('Explains', { exact: false }).click();

const described = (label: string, more = '') => ({ label, description: `Explains ${label}.\n\nRead [about ${label}](#/notes) first.${more}` });

async function answered(api: Awaited<ReturnType<typeof apiFor>>['api'], ref: string) {
  return (await (await api.get(`/api/v1/asks/${ref}`)).json()) as { state: string; picks: string[]; note: string; answer: string };
}

async function send(page: Page, ref: string) {
  await page.getByRole('button', { name: 'Send answer' }).click();
  await expect(page.getByTestId('toast')).toHaveText(`Answered ${ref}`);
  await expect(page.getByRole('dialog')).toHaveCount(0);
}

// Follows the link of a card's description, which opens beside the dialog, and closes what it opened.
async function followLink(page: Page, option: Locator) {
  const [opened] = await Promise.all([page.waitForEvent('popup'), option.getByRole('link').click()]);
  expect(opened.url()).toContain('#/notes');
  await opened.close();
}

for (const vp of layoutViewports) {
  test.describe(`Answer dialog option cards, ${vp.name} ${vp.size.width}x${vp.size.height}`, () => {
    test.use({ viewport: vp.size });

    test('a single choice: recommended first and marked, a selected card, the card body, a link, picks with a note', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-answer-single-${vp.name}`;
      const { api, post } = await apiFor(playwright, baseURL, slug);
      const options = [described('Postgres', '\n\n**Runs** here already.'), { ...described('SQLite'), recommended: true }, described('Files')];
      const ask = (await post('/api/v1/asks', { initiative: slug, question: 'Which store?', options })).ref;
      await openFromNow(page, slug, ask);

      await expect(page.getByTestId('answer-option-label')).toHaveText(['SQLite', 'Postgres', 'Files']);
      const group = page.getByRole('radiogroup', { name: 'Suggested answers' });
      await expect(group.getByRole('radio')).toHaveCount(3);
      await expect(page.getByTestId('answer-selected')).toHaveCount(0);
      await expect(card(page, 'Postgres').getByTestId('answer-option-description').locator('strong')).toHaveText('Runs');
      const middle = await settledBox(page, page.getByTestId('answer-scroll'));
      expect((await settledBox(page, card(page, 'Files'))).width).toBeCloseTo(middle.width - 32, 0);

      // The recommended card: its pill and its accent border, and picked from the start.
      const accent = await tokenColour(page, '--accent');
      await expect(card(page, 'SQLite').getByTestId('answer-recommended')).toHaveText('Recommended');
      await expect(page.getByTestId('answer-recommended')).toHaveCount(1);
      await expect(card(page, 'SQLite')).toHaveCSS('border-top-color', accent);
      await expect(page.getByRole('radio', { name: 'SQLite' })).toBeChecked();

      // The pick moved away from the recommended one: a selected card against one that is neither selected nor recommended.
      await clickBody(card(page, 'Postgres'));
      await expect(page.getByRole('radio', { name: 'Postgres' })).toBeChecked();
      await expect(page.getByRole('radio', { name: 'SQLite' })).not.toBeChecked();
      await page.mouse.move(0, 0);
      const selected = await looks(card(page, 'Postgres'));
      const plain = await looks(card(page, 'Files'));
      expect(selected).toMatchObject({ control: accent, border: accent, check: true });
      expect(selected.tint).not.toBe(NO_TINT);
      expect(plain).toMatchObject({ tint: NO_TINT, check: false });
      expect(plain.control).not.toBe(accent);
      expect(plain.border).not.toBe(accent);
      // Unpicked, the recommended one keeps its accent border and nothing else of a selected card.
      expect(await looks(card(page, 'SQLite'))).toMatchObject({ border: accent, tint: NO_TINT, check: false });

      // A link opens and changes no pick, in the picked card and in another one.
      for (const label of ['Postgres', 'Files']) await followLink(page, card(page, label));
      await expect(page.getByRole('radio', { name: 'Postgres' })).toBeChecked();
      await expect(page.getByRole('radio', { name: 'Files' })).not.toBeChecked();

      // A second click on the card body clears it; the note keeps its text through the changes.
      const note = page.getByTestId('answer-scroll').locator('textarea');
      await note.fill('Because it is there');
      await clickBody(card(page, 'Postgres'));
      await expect(page.getByRole('radio', { name: 'Postgres' })).not.toBeChecked();
      await expect(page.getByRole('textbox', { name: 'Answer' })).toHaveValue('Because it is there');
      // So does the control itself.
      const files = page.getByRole('radio', { name: 'Files' });
      await files.click();
      await expect(files).toBeChecked();
      await files.click();
      await expect(files).not.toBeChecked();
      await files.click();
      await expect(files).toBeChecked();
      await expect(page.getByRole('textbox', { name: 'Note (optional)' })).toHaveValue('Because it is there');

      await send(page, ask);
      expect(await answered(api, ask)).toMatchObject({ state: 'answered', picks: ['Files'], note: 'Because it is there', answer: 'Picked: Files. Because it is there' });
    });

    test('a multi choice counts what is selected and sends the picks in the asker order with the note', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-answer-multi-${vp.name}`;
      const { api, post } = await apiFor(playwright, baseURL, slug);
      const options = [described('Lint'), described('Tests'), described('Docs')];
      const ask = (await post('/api/v1/asks', { initiative: slug, question: 'Which gates?', multi: true, options })).ref;
      await openFromNow(page, slug, ask);

      await expect(page.getByRole('group', { name: 'Suggested answers' }).getByRole('checkbox')).toHaveCount(3);
      const count = page.getByTestId('answer-selected');
      await expect(count).toHaveText('0 selected');
      await clickBody(card(page, 'Docs'));
      await clickBody(card(page, 'Lint'));
      await expect(count).toHaveText('2 selected');
      await clickBody(card(page, 'Tests'));
      await expect(count).toHaveText('3 selected');
      await followLink(page, card(page, 'Tests'));
      await expect(count).toHaveText('3 selected');
      // A second click on the card body clears a checkbox too.
      await clickBody(card(page, 'Tests'));
      await expect(count).toHaveText('2 selected');
      await expect(page.getByRole('checkbox', { name: 'Tests' })).not.toBeChecked();
      await expect(page.getByRole('checkbox', { name: 'Lint' })).toBeChecked();
      await expect(page.getByRole('checkbox', { name: 'Docs' })).toBeChecked();

      await page.getByRole('textbox', { name: 'Note (optional)' }).fill('  the rest later  ');
      await send(page, ask);
      expect(await answered(api, ask)).toMatchObject({ picks: ['Lint', 'Docs'], note: 'the rest later', answer: 'Picked: Lint, Docs. the rest later' });
    });

    test('a recommended option cleared as the last pick leaves the answer required', async ({ page, playwright, baseURL }) => {
      const slug = `e2e-answer-cleared-${vp.name}`;
      const { api, post } = await apiFor(playwright, baseURL, slug);
      const ask = (await post('/api/v1/asks', { initiative: slug, question: 'Go?', options: [described('No'), { ...described('Yes'), recommended: true }] })).ref;
      let posts = 0;
      page.on('request', (request) => {
        if (request.method() === 'POST' && request.url().endsWith(`/asks/${ask}/answer`)) posts += 1;
      });
      await openFromNow(page, slug, ask);

      await expect(page.getByRole('radio', { name: 'Yes' })).toBeChecked();
      await expect(page.getByRole('textbox', { name: 'Note (optional)' })).toHaveAttribute('aria-required', 'false');
      await clickBody(card(page, 'Yes'));
      await expect(page.getByRole('radio', { name: 'Yes' })).not.toBeChecked();
      const note = page.getByRole('textbox', { name: 'Answer' });
      await expect(note).toHaveAttribute('aria-required', 'true');
      for (const blank of ['', ' \n\t ']) {
        await note.fill(blank);
        await expectRefusalInFooter(page);
      }
      expect(posts).toBe(0);
      expect((await answered(api, ask)).state).toBe('open');

      await note.fill('Not yet');
      await send(page, ask);
      expect(posts).toBe(1);
      expect(await answered(api, ask)).toMatchObject({ state: 'answered', picks: [], note: 'Not yet', answer: 'Not yet' });
    });
  });
}
