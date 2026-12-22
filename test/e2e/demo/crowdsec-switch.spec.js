import { test, expect } from '@playwright/test';
import { watch } from './helpers.js';

const bans = (page) => page.getByRole('button', { name: /^Lift the Ban of/ });
const banner = (page) => page.getByRole('status').filter({ hasText: 'Bans are not enforced' });

async function confirmIdentity(page) {
  const dialog = page.getByRole('dialog').filter({ hasText: "Confirm it's you" });
  await dialog.getByLabel('Password').fill('any');
  await dialog.getByLabel(/code/i).fill('123456');
  await dialog.getByRole('button', { name: 'Confirm', exact: true }).click();
}

test('CrowdSec is turned off from its page, after confirming, and on again in one click', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/crowdsec');
  await expect(page.getByRole('heading', { name: 'CrowdSec is on' })).toBeVisible();
  await expect(banner(page)).toHaveCount(0);

  // Asked first: nothing changes without an answer.
  const dialog = page.getByRole('dialog').filter({ hasText: 'Turn CrowdSec off' });
  await page.getByRole('button', { name: 'Turn off', exact: true }).click();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByRole('heading', { name: 'CrowdSec is on' })).toBeVisible();

  // Then the step-up, which can be given up too.
  await page.getByRole('button', { name: 'Turn off', exact: true }).click();
  await dialog.getByRole('button', { name: 'Turn CrowdSec off' }).click();
  await expect(page.getByRole('heading', { name: "Confirm it's you" })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(dialog.getByRole('alert')).toContainText('confirm your identity');
  await expect(banner(page)).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Turn CrowdSec off' }).click();
  await confirmIdentity(page);
  await expect(page.locator('.toast')).toHaveText('CrowdSec is off: Bans are not enforced');
  await expect(banner(page)).toBeVisible();
  await expect(page.getByRole('heading', { name: 'CrowdSec is off' })).toBeVisible();
  await expect(bans(page)).toHaveCount(4);

  await page.getByRole('button', { name: 'Turn on', exact: true }).click();
  await expect(banner(page)).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'CrowdSec is on' })).toBeVisible();
  await page.getByRole('link', { name: 'Audit log', exact: true }).click();
  await expect(page.getByRole('row').filter({ hasText: 'crowdsec.off' })).toHaveCount(1);
  await expect(page.getByRole('row').filter({ hasText: 'crowdsec.on' })).toHaveCount(1);
  expect(problems).toEqual([]);
});

test('the Settings have no CrowdSec checkbox, lead to its page, and save while it is off', async ({ page }) => {
  await page.goto('./#/crowdsec');
  await page.getByRole('button', { name: 'Turn off', exact: true }).click();
  await page.getByRole('button', { name: 'Turn CrowdSec off' }).click();
  await confirmIdentity(page);
  await expect(banner(page)).toBeVisible();
  await page.getByRole('link', { name: 'Settings', exact: true }).first().click();
  await expect(page.getByLabel('Default rate limit (requests per IP)')).toBeVisible();
  await expect(page.getByRole('checkbox', { name: /CrowdSec/ })).toHaveCount(0);
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByText('Settings saved and applied')).toBeVisible();
  await page.getByRole('main').getByRole('link', { name: 'CrowdSec', exact: true }).click();
  await expect(banner(page)).toBeVisible();
});

test('the switch fits the width of a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('./#/crowdsec');
  await expect(page.getByRole('button', { name: 'Turn off', exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
});
