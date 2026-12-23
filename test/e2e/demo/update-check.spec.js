import { test, expect } from '@playwright/test';
import { shot, watch } from './helpers.js';

const service = (page, name) => page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: new RegExp(`^${name}`) });
const said = (page) => page.locator('.update-check');

const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);

async function open(page, stack, name) {
  await page.goto(`./#/stacks/${stack}`);
  await service(page, name).click();
}

for (const width of [1280, 390]) {
  test(`Updates available are shown, and what could not be checked, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/stacks');
    const row = (name) => page.getByRole('row').filter({ has: page.getByRole('link', { name: new RegExp(`^${name}`) }) });
    await expect(row('media').getByText('Update available')).toBeVisible();
    await expect(row('documents')).toBeVisible();
    await expect(page.getByText('Update available')).toHaveCount(1);
    await shot(page, 'updates-list');

    // On the stack, in the list of services, on the service.
    await open(page, 'media', 'jellyfin');
    await expect(page.locator('.card').first()).toContainText('Update available');
    await expect(service(page, 'jellyfin')).toContainText('Update available');
    await expect(service(page, 'jellyseerr')).not.toContainText('Update available');
    await expect(said(page)).toHaveText(/Update available\s+Follows the tag 10\.11\s*$/);
    await expect(page.getByText('Last check for Updates: 5 hours ago')).toBeVisible();
    await shot(page, 'updates-available');
    await service(page, 'jellyseerr').click();
    await expect(said(page)).toHaveText(/Up to date\s+Follows the tag 2\s*$/);

    await page.goto('./#/stacks');
    await open(page, 'documents', 'database');
    await expect(said(page)).toContainText('Pinned');
    await expect(said(page)).not.toContainText('Follows');
    await fits(page); // its name is long
    await shot(page, 'updates-pinned');
    await service(page, 'scanner').click();
    await expect(said(page)).toContainText(/Cannot be checked.*The registry asks for a sign-in/);
    await shot(page, 'updates-uncheckable');

    await page.goto('./#/stacks');
    await open(page, 'backup', 'restic');
    await expect(said(page)).toContainText('Up to date');
    await expect(said(page)).toContainText('The last check failed: the registry took too long to answer. This is what was known 2 days ago.');
    await shot(page, 'updates-failed');

    // "Check now" checks what was not.
    await page.goto('./#/stacks');
    await open(page, 'monitoring', 'uptime-kuma');
    await expect(said(page)).toContainText('Not checked yet');
    await shot(page, 'updates-not-checked');
    await page.getByRole('button', { name: 'Check now' }).click();
    await expect(page.getByRole('button', { name: 'Checking…' })).toBeDisabled();
    await expect(page.locator('.toast')).toContainText('no Update found for this stack');
    await expect(said(page)).toContainText('Up to date');
    await expect(page.getByText('Last check for Updates: just now')).toBeVisible();
    await fits(page);
    expect(problems).toEqual([]);
  });
}

test('the badge goes once the service runs the newer image', async ({ page }) => {
  const problems = watch(page);
  await open(page, 'media', 'jellyfin');
  // Recreated from the image the server has: nothing newer.
  await page.getByRole('button', { name: 'Recreate', exact: true }).click();
  await expect(page.locator('.toast')).toContainText('jellyfin recreated');
  await expect(said(page)).toContainText('Update available');
  await page.getByRole('button', { name: 'Update image', exact: true }).click();
  await expect(said(page)).toContainText('Up to date', { timeout: 15_000 });
  await expect(page.getByText('Update available')).toHaveCount(0);
  expect(problems).toEqual([]);
});
