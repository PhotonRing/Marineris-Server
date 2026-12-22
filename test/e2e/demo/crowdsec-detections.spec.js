import { test, expect } from '@playwright/test';
import { watch } from './helpers.js';

const lines = (page) => page.getByRole('tabpanel').locator('tbody tr');

async function open(page) {
  await page.goto('./#/crowdsec');
  await page.getByRole('tab', { name: 'Detections' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Detections' })).toHaveText('66 Detections, page 1 of 2');
}

test('the Detections say who did what, where, and whether a Ban followed', async ({ page }) => {
  const problems = watch(page);
  await open(page);
  await expect(page.getByText('Detections go back 7 days at most')).toBeVisible();
  await expect(lines(page)).toHaveCount(50);
  await expect(lines(page).nth(0)).toContainText('24 minutes ago');
  await expect(lines(page).nth(0)).toContainText('198.51.100.23');
  await expect(lines(page).nth(0)).toContainText('Netherlands, Example Hosting');
  await expect(lines(page).nth(0)).toContainText('Tried many addresses that do not exist');
  await expect(lines(page).nth(0)).toContainText('jellyfin media.mars.example');
  await expect(lines(page).nth(0)).toContainText('Ban followed');
  await expect(lines(page).nth(1)).toContainText('203.0.113.10 no route');
  await expect(lines(page).nth(2)).toContainText('No Ban');
  await expect(lines(page).nth(3)).toContainText('and 2 more');

  await page.getByRole('button', { name: 'Older' }).click();
  await expect(lines(page)).toHaveCount(16);
  await expect(page.getByRole('button', { name: 'Older' })).toBeDisabled();
  await page.getByRole('button', { name: 'Newer' }).click();
  await expect(lines(page)).toHaveCount(50);
  expect(problems).toEqual([]);
});

test('the Detections are filtered by address and by route', async ({ page }) => {
  await open(page);
  const address = page.getByLabel('Address or range');
  await address.fill('198.51.100.0/24');
  await address.press('Enter');
  await expect(lines(page)).toHaveCount(2);
  await page.getByLabel('Route', { exact: true }).selectOption({ label: 'nas (nas.mars.example)' });
  await expect(page.getByText('No Detection of the last 7 days matches.')).toBeVisible();
  await page.getByRole('button', { name: 'Show all' }).click();
  await expect(lines(page)).toHaveCount(50);
  await expect(address).toHaveValue('');
  await page.getByLabel('Route', { exact: true }).selectOption({ label: 'nas (nas.mars.example)' });
  await expect(lines(page)).toHaveCount(2);
  await address.fill('198.51');
  await page.getByRole('button', { name: 'Filter' }).click();
  await expect(page.getByRole('alert').filter({ hasText: 'must be an IP address' })).toBeVisible();
});

test('what a visitor wrote is text, never a link', async ({ page }) => {
  await open(page);
  await expect(lines(page).filter({ hasText: 'shop\\u202eelpmaxe.example' })).toHaveCount(1);
  await expect(page.getByRole('tabpanel').getByRole('link')).toHaveCount(0);
});

test('the Detections stay visible while CrowdSec is off, and fit a phone', async ({ page }) => {
  await page.goto('./#/crowdsec');
  await page.getByRole('button', { name: 'Turn off', exact: true }).click();
  await page.getByRole('button', { name: 'Turn CrowdSec off' }).click();
  const identity = page.getByRole('dialog').filter({ hasText: "Confirm it's you" });
  await identity.getByLabel('Password').fill('demo');
  await identity.getByLabel('Authenticator code').fill('123456');
  await identity.getByRole('button', { name: 'Confirm', exact: true }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole('tab', { name: 'Detections' }).click();
  await expect(page.getByText('Bans are not enforced')).toBeVisible();
  await expect(lines(page)).toHaveCount(50);
  await page.addStyleTag({ content: '* { letter-spacing: 1px }' });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
});
