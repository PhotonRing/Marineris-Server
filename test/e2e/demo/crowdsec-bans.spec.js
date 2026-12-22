import { test, expect } from '@playwright/test';
import { watch } from './helpers.js';

const line = (page, address) => page.getByRole('row').filter({ has: page.getByRole('button', { name: `Lift the Ban of ${address}`, exact: true }) });

test('the CrowdSec page lists the Bans of this server, says why, and lifts one', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./');
  await page.getByRole('link', { name: 'CrowdSec', exact: true }).click();
  await expect(page.getByRole('tab')).toHaveText(['Bans', 'Detections']);
  await expect(page.getByRole('button', { name: /^Lift the Ban of/ })).toHaveCount(4);
  await expect(line(page, '198.51.100.23')).toContainText('Tried many addresses that do not exist after a Detection');
  await expect(line(page, '198.51.100.23')).toContainText('Looked for files that should stay private after a Detection');
  await expect(line(page, '198.51.100.23')).toContainText('in 4 hours');
  await expect(line(page, '198.51.100.0/24')).toContainText('Scans from this hosting company on the command line');
  await expect(line(page, '2001:db8:bad:1::/64')).toContainText('by an Administrator');
  await expect(page.getByText('Bans are not enforced')).toHaveCount(0);

  await page.getByRole('button', { name: 'Lift the Ban of 192.0.2.140' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('It can take 15 seconds. The Detections are kept.');
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(line(page, '192.0.2.140')).toBeVisible();
  await page.getByRole('button', { name: 'Lift the Ban of 192.0.2.140' }).click();
  await dialog.getByRole('button', { name: 'Lift the Ban' }).click();
  await expect(page.locator('.toast')).toHaveText('Ban of 192.0.2.140 lifted. It can take 15 seconds.');
  await expect(dialog).toBeHidden();
  await expect(line(page, '192.0.2.140')).toHaveCount(0);
  await page.getByRole('link', { name: 'Audit log', exact: true }).click();
  await expect(page.getByRole('row').filter({ hasText: 'ban.lift' })).toContainText('192.0.2.140');
  expect(problems).toEqual([]);
});

test('a range that still covers the address is named, and lifted only when asked', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/crowdsec');
  const dialog = page.getByRole('dialog');
  await page.getByRole('button', { name: 'Lift the Ban of 198.51.100.23' }).click();
  await dialog.getByRole('button', { name: 'Lift the Ban' }).click();
  await expect(dialog.getByRole('heading', { name: '198.51.100.23 is still banned' })).toBeVisible();
  await expect(dialog.getByRole('alert')).toContainText('it is in a banned range: 198.51.100.0/24');
  await expect(line(page, '198.51.100.23')).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Leave it banned' }).click();
  await expect(line(page, '198.51.100.0/24')).toBeVisible();

  // On a new page, this time with the range.
  await page.reload();
  await page.getByRole('button', { name: 'Lift the Ban of 198.51.100.23' }).click();
  await dialog.getByRole('button', { name: 'Lift the Ban' }).click();
  await dialog.getByRole('button', { name: 'Lift 198.51.100.0/24' }).click();
  await expect(dialog).toBeHidden();
  await expect(line(page, '198.51.100.0/24')).toHaveCount(0);

  for (const address of ['192.0.2.140', '2001:db8:bad:1::/64']) {
    await page.getByRole('button', { name: `Lift the Ban of ${address}` }).click();
    await dialog.getByRole('button', { name: 'Lift the Ban' }).click();
    await expect(dialog).toBeHidden();
  }
  await expect(page.getByText('No address is banned by this server.')).toBeVisible();
  expect(problems).toEqual([]);
});

test("the page has Marineris's words, CrowdSec's own only in the help, and a link to the rate limits", async ({ page }) => {
  await page.goto('./#/crowdsec');
  await expect(page.getByRole('button', { name: /^Lift the Ban of/ })).toHaveCount(4);
  const own = async () => (await page.locator('main').innerText()).match(/\b(decision|alert|allowlist)s?\b/gi) ?? [];
  expect(await own()).toEqual([]);
  await page.getByText('What these words mean').click();
  expect(await own()).toEqual(['decision', 'alert', 'allowlist']);
  await page.getByRole('main').getByRole('link', { name: 'Settings', exact: true }).click();
  await expect(page.getByLabel('Default rate limit (requests per IP)')).toBeVisible();
});

test('while CrowdSec is off, the page says that Bans are not enforced and still lists them', async ({ page }) => {
  await page.goto('./#/settings');
  await page.getByLabel('Block IPs banned by CrowdSec on every route').uncheck();
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByText('Settings saved and applied')).toBeVisible();
  await page.getByRole('link', { name: 'CrowdSec', exact: true }).click();
  await expect(page.getByText('Bans are not enforced')).toBeVisible();
  await expect(page.getByRole('button', { name: /^Lift the Ban of/ })).toHaveCount(4);
});

test('the CrowdSec page fits the width of a phone, "Lift" included', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('./#/crowdsec');
  const lift = page.getByRole('button', { name: 'Lift the Ban of 2001:db8:bad:1::/64' });
  await expect(lift).toBeVisible();
  await page.addStyleTag({ content: '* { letter-spacing: 1px }' });
  const box = await lift.boundingBox();
  expect(box.x + box.width).toBeLessThanOrEqual(390);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
});
