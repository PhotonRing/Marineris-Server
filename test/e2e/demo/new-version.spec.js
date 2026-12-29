// The notice of a new version of Marineris, and the dot in the menu.
import { test, expect } from '@playwright/test';
import { changeSettings, shot, watch } from './helpers.js';

const notice = (page) => page.getByRole('region', { name: 'New version of Marineris' });
const dashboard = (page) => page.getByRole('navigation').getByRole('link', { name: 'Status dashboard', exact: true });
const TOLD = 'A new version of Marineris is available';

for (const width of [1280, 390]) {
  test(`a new version is announced until it is hidden, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });

    // On another page, the menu tells.
    await page.goto('./#/audit');
    await expect(dashboard(page)).toHaveAccessibleDescription(TOLD);
    await expect(dashboard(page).locator('.dot')).toBeVisible();
    await shot(page, 'new-version-elsewhere');

    await dashboard(page).click();
    await expect(notice(page)).toContainText(/Marineris \d+\.\d+\.\d+ is available\. This server runs \d+\.\d+\.\d+\./);
    await expect(notice(page).getByRole('link', { name: 'Release notes' })).toHaveAttribute('href', /^https:\/\/github\.com\/PhotonRing\/Marineris-Server\/releases/);
    await expect(notice(page).getByRole('link', { name: 'Upgrade runbook' })).toHaveAttribute('href', /\/docs\/runbooks\/upgrade\.md$/);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
    await shot(page, 'new-version');

    // Nothing is announced while the daily check is off.
    await changeSettings(page, { update_check_enabled: false });
    await page.goto('./#/audit');
    await expect(dashboard(page).locator('.dot')).toHaveCount(0);
    await changeSettings(page, { update_check_enabled: true });
    await page.goto('./#/dashboard');
    await expect(notice(page)).toBeVisible();

    await notice(page).getByRole('button', { name: 'Hide until the next version' }).click();
    await expect(page.getByText('Hidden for every Administrator, until the next version')).toBeVisible();
    await expect(notice(page)).toHaveCount(0);
    await expect(dashboard(page).locator('.dot')).toHaveCount(0);
    await expect(dashboard(page)).toHaveAccessibleDescription('');
    await shot(page, 'new-version-hidden');
    await page.goto('./#/audit');
    await expect(page.getByRole('row', { name: /new_version\.hide/ })).toBeVisible();
    expect(problems).toEqual([]);
  });
}
