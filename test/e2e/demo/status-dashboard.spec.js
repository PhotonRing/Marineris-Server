// The Alerts and the Suggestions of the Status dashboard, and the page as home.
import { test, expect } from '@playwright/test';
import { call, changeSettings, shot, watch } from './helpers.js';

const alerts = (page) => page.getByRole('region', { name: 'Alerts' });
const suggestions = (page) => page.getByRole('region', { name: 'Suggestions' });
const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
// Every page reads its data when it opens.
const reopen = async (page) => {
  await page.goto('./#/audit');
  await expect(page.getByRole('heading', { level: 1, name: 'Audit log' })).toBeVisible();
  await page.goto('./#/dashboard');
  await expect(alerts(page)).toBeVisible();
};

for (const width of [1280, 390]) {
  test(`what is wrong comes first, then what could be better, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/dashboard');
    await expect(page.getByRole('heading', { level: 1, name: 'Status dashboard' })).toBeVisible();
    await expect(alerts(page).getByRole('listitem')).toHaveCount(1);
    await expect(alerts(page).getByRole('listitem')).toContainText('Warning');
    await expect(suggestions(page).getByRole('listitem')).toHaveCount(1);

    await changeSettings(page, { acme_staging: true });
    await reopen(page);
    const staging = suggestions(page).getByRole('listitem').filter({ hasText: 'staging CA' });
    await expect(staging).toBeVisible();
    const below = (await suggestions(page).boundingBox()).y - (await alerts(page).boundingBox()).y;
    expect(below).toBeGreaterThan(0);
    await fits(page);
    for (const theme of ['dark', 'light']) {
      await shot(page, `status-${theme}`);
      await page.getByRole('button', { name: 'Toggle theme' }).click();
    }
    await staging.getByRole('link', { name: 'open' }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Settings' })).toBeVisible();

    // Nothing left to tell.
    await changeSettings(page, { acme_staging: false });
    await page.goto('./#/dashboard');
    await suggestions(page).getByRole('button', { name: 'Hide until the next version' }).click();
    await expect(suggestions(page)).toHaveCount(0);
    await alerts(page).getByRole('button', { name: 'Close', exact: true }).click();
    // Under the banner of the Suspended Override.
    await expect(alerts(page)).toContainText('Nothing else is wrong');
    await shot(page, 'status-nothing');
    expect(problems).toEqual([]);
  });
}

test('whoever chose it as home page lands on it', async ({ page }) => {
  await page.goto('./#/settings');
  await page.getByLabel('Page shown after login').selectOption({ label: "Status dashboard — what is wrong and the server's state" });
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByText('Settings saved and applied')).toBeVisible();
  expect((await call(page, 'GET', '/api/settings')).home_page).toBe('dashboard');
  await page.goto('./#/');
  await expect(page.getByRole('heading', { level: 1, name: 'Status dashboard' })).toBeVisible();
});
