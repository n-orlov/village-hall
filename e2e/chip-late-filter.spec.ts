import { expect } from '@playwright/test';
import { test } from './fixtures';
import { actorApi, created } from './now';
import { revealInitiative, showAllInitiatives } from './chips';
import { phone } from './viewports';

// The E2E chip helpers on a phone, whose filter is folded behind `chip-toggle`: the Tasks view, and so the toggle, only draws
// once the shell's notices read (GET /api/v1/now) has settled, so a helper that opens the filter once, right after the
// navigation, can run before the toggle exists and leave the filter folded.

test.describe('showAllInitiatives at the phone', () => {
  test.beforeEach(async ({ page }) => page.setViewportSize(phone.size));

  test('showAllInitiatives opens a phone filter whose toggle draws late', async ({ page, playwright, baseURL }) => {
    const slug = `late-filter-${Date.now().toString(36).slice(-6)}`;
    const api = await actorApi(playwright, baseURL, 'ralph:review');
    try {
      await created(api, '/api/v1/initiatives', { slug, title: slug });
      // The notices read answers 3 s late, so the view's filter (and its toggle) is not drawn for the first 3 s.
      await page.route('**/api/v1/now**', async (route) => {
        if (new URL(route.request().url()).pathname !== '/api/v1/now' || route.request().method() !== 'GET') return route.fallback();
        await new Promise((resolve) => setTimeout(resolve, 3_000));
        await route.fallback();
      });
      await page.goto('/#/tasks');
      await showAllInitiatives(page);
      await expect(page.getByTestId('chip-toggle')).toHaveAttribute('aria-expanded', 'true');
      await expect(page.getByTestId('chip-initiatives')).toBeVisible();
    } finally {
      await api.dispose();
    }
  });
});

test.describe('revealInitiative at the phone', () => {
  test.beforeEach(async ({ page }) => page.setViewportSize(phone.size));

  test('revealInitiative opens a phone filter whose chip is in the DOM but folded', async ({ page, playwright, baseURL }) => {
    const slug = `folded-chip-${Date.now().toString(36).slice(-6)}`;
    const api = await actorApi(playwright, baseURL, 'ralph:review');
    try {
      await created(api, '/api/v1/initiatives', { slug, title: slug });
      // The toggle is held back (not drawn) for the first 3 s of the page, while the filter's body, with the chip in it, is
      // already in the DOM and folded away: the chip is there but hidden, and a helper that opens the filter once, before the
      // toggle is drawn, leaves it folded.
      await page.addInitScript(() => {
        const style = document.createElement('style');
        style.textContent = '[data-testid="chip-toggle"] { display: none !important; }';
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
      await page.goto('/#/tasks');
      const chip = await revealInitiative(page, slug);
      await expect(chip).toBeVisible();
      await expect(page.getByTestId('chip-toggle')).toHaveAttribute('aria-expanded', 'true');
    } finally {
      await api.dispose();
    }
  });
});
