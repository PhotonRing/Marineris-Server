// The daily check for Updates, in the Settings.
import { test, expect } from '@playwright/test';
import { changeSettings, shot, watch } from './helpers.js';

const OFF = 'Automatic updates are stopped too, and new versions of Marineris are no longer announced.';
const card = (page) => page.locator('.card').filter({ has: page.getByRole('heading', { name: 'Updates', exact: true }) });
const box = (page) => page.getByRole('checkbox', { name: 'Check for Updates every day' });
const time = (page) => page.getByLabel('Time', { exact: true });
const zone = (page) => page.getByLabel('Time zone');

async function save(page) {
  const saved = page.getByText('Settings saved and applied');
  await expect(saved).toHaveCount(0, { timeout: 10_000 }); // that of an earlier save
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(saved).toBeVisible();
}

// Leaves the page and comes back: the form is read again.
async function reopen(page) {
  await page.goto('./#/audit');
  await expect(page.getByRole('row').nth(1)).toBeVisible();
  await page.goto('./#/settings');
  await expect(box(page)).toBeVisible();
}

test.use({ timezoneId: 'America/New_York' });

for (const width of [1280, 390]) {
  test(`the time of the daily check is chosen, or none, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/settings');
    await expect(box(page)).toBeChecked();
    await expect(time(page)).toHaveValue('04:00');
    await expect(zone(page)).toHaveValue('Europe/Paris');
    await expect(card(page)).not.toContainText('UTC.');
    await shot(page, 'schedule-on');

    // Nobody has chosen a zone: this browser's is proposed.
    await changeSettings(page, { update_check_zone: '' });
    await reopen(page);
    await expect(zone(page)).toHaveValue('America/New_York');
    await expect(card(page)).toContainText('the check runs at 04:00 UTC. Saving these settings makes it 04:00 in America/New_York.');
    await shot(page, 'schedule-no-zone');
    // The browser asks for a time; the server refuses anything else, on its field.
    await time(page).evaluate((input) => { input.required = false; });
    await time(page).fill('');
    await page.getByRole('button', { name: 'Save & apply' }).click();
    await expect(card(page).getByRole('alert')).toHaveText('must be a time of day between 00:00 and 23:59');
    await expect(page.getByRole('alert')).toHaveCount(1);
    await shot(page, 'schedule-refused');
    await time(page).fill('03:15');
    await save(page);
    await expect(card(page)).not.toContainText('Nobody has chosen');

    await box(page).uncheck();
    await expect(card(page)).toContainText(OFF);
    await expect(box(page)).toHaveAccessibleDescription(OFF);
    await expect(time(page)).toHaveCount(0);
    await shot(page, 'schedule-off');
    await save(page);
    await reopen(page);
    await expect(box(page)).not.toBeChecked();
    expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);

    // "Check now" still works.
    await page.goto('./#/stacks/monitoring');
    await page.getByRole('button', { name: 'Check now' }).click();
    await expect(page.getByText('Last check for Updates: just now')).toBeVisible();

    await page.goto('./#/audit');
    await expect(page.getByRole('row', { name: /settings\.update.*Updates: checked every day at 03:15 \(America\/New_York\)/ })).toBeVisible();
    await expect(page.getByRole('row', { name: /settings\.update.*Updates: no daily check/ })).toBeVisible();
    expect(problems).toEqual([]);
  });
}
