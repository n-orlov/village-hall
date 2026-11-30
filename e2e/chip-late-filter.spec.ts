import { expect } from '@playwright/test';
import { test } from './fixtures';
import { actorApi, created } from './now';
import { showAllInitiatives } from './chips';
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
