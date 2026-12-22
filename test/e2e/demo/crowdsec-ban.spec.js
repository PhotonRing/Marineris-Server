import { test, expect } from '@playwright/test';
import { watch } from './helpers.js';

const line = (page, address) => page.getByRole('row').filter({ has: page.getByRole('button', { name: `Lift the Ban of ${address}`, exact: true }) });

async function openForm(page) {
  await page.getByRole('button', { name: 'Ban an address' }).click();
  return page.getByRole('dialog');
}

test('an Administrator bans an address, then a range for longer with a reason', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/crowdsec');
  let dialog = await openForm(page);
  await expect(dialog.getByLabel('Address or range')).toBeFocused();
  await expect(dialog.getByRole('option')).toHaveText(['4 hours', '1 day', '7 days', '30 days', '1 year']);
  await expect(dialog.getByLabel('For', { exact: true })).toHaveValue('4h');
  await page.keyboard.type('::ffff:192.0.2.77');
  await page.keyboard.press('Enter');
  await expect(page.locator('.toast')).toHaveText('192.0.2.77 is banned. It can take 15 seconds.');
  await expect(dialog).toBeHidden();
  await expect(line(page, '192.0.2.77')).toContainText('No reason given by an Administrator');
  await expect(line(page, '192.0.2.77')).toContainText('in 4 hours');

  dialog = await openForm(page);
  await expect(dialog.getByLabel('Address or range')).toHaveValue('');
  await dialog.getByLabel('Address or range').fill('2001:db8:5::1/48');
  await dialog.getByLabel('For', { exact: true }).selectOption('30 days');
  await dialog.getByLabel('Reason (optional)').fill('<b>Too</b> curious');
  await dialog.getByRole('button', { name: 'Ban', exact: true }).click();
  await expect(line(page, '2001:db8:5::/48')).toContainText('<b>Too</b> curious by an Administrator');

  await page.getByRole('link', { name: 'Audit log', exact: true }).click();
  await expect(page.getByRole('row').filter({ hasText: 'ban.add' })).toHaveCount(2);
  await expect(page.getByRole('row').filter({ hasText: '2001:db8:5::/48' })).toContainText('admin');
  expect(problems).toEqual([]);
});

test('a Ban that would do harm is refused, naming what it meets', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/crowdsec');
  const dialog = await openForm(page);
  for (const [address, why] of [
    ['198.51.100', 'address: must be an IP address (192.0.2.7) or a range (192.0.2.0/24)'],
    ['198.51.0.0/12', 'address: is too wide: at most a /16'],
    ['2001:db8::/20', 'address: is too wide: at most a /32 for IPv6'],
    ['::ffff:192.168.1.7', '192.168.1.7 cannot be banned: it overlaps 192.168.0.0/16 (private networks)'],
    ['203.0.113.24', '203.0.113.24 cannot be banned: it overlaps your current address, 203.0.113.24'],
    ['203.0.113.0/24', '203.0.113.0/24 cannot be banned: it overlaps your current address, 203.0.113.24'],
    ['192.0.2.40', '192.0.2.40 cannot be banned: it overlaps the Trusted address 192.0.2.32/28'],
    ['192.0.2.192/26', '192.0.2.192/26 cannot be banned: it overlaps 192.0.2.200, never banned either (“uptime-monitor”, managed outside Marineris)'],
  ]) {
    await dialog.getByLabel('Address or range').fill(address);
    await dialog.getByRole('button', { name: 'Ban', exact: true }).click();
    await expect(dialog.getByRole('alert')).toHaveText(why);
  }
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByRole('button', { name: /^Lift the Ban of/ })).toHaveCount(4);
  // The refusal is gone when the form opens again.
  await openForm(page);
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await page.getByRole('link', { name: 'Audit log', exact: true }).click();
  await expect(page.getByRole('row').filter({ hasText: 'own_address' })).toHaveCount(2);
  expect(problems).toEqual([]);
});

for (const width of [1280, 390]) {
  test(`the form fits a width of ${width} px, a long refusal included`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await page.goto('./#/crowdsec');
    const dialog = await openForm(page);
    if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/form-${width}.png` });
    await dialog.getByLabel('Address or range').fill('192.0.2.192/26');
    await dialog.getByRole('button', { name: 'Ban', exact: true }).click();
    await expect(dialog.getByRole('alert')).toBeVisible();
    const box = await dialog.getByRole('button', { name: 'Ban', exact: true }).boundingBox();
    expect(box.x + box.width).toBeLessThanOrEqual(width);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    if (process.env.SHOTS) {
      await page.screenshot({ path: `${process.env.SHOTS}/refused-${width}.png` });
      await dialog.getByLabel('Address or range').fill('192.0.2.77');
      await dialog.getByRole('button', { name: 'Ban', exact: true }).click();
      await expect(line(page, '192.0.2.77')).toBeVisible();
      await page.screenshot({ path: `${process.env.SHOTS}/banned-${width}.png`, fullPage: true });
    }
  });
}
