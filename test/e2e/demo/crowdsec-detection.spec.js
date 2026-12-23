import { test, expect } from '@playwright/test';
import { confirmIdentity, watch } from './helpers.js';

const detection = (page, address) => page.getByRole('region', { name: `Detection of ${address}` });

// Opens the first Detection of an address.
async function open(page, address) {
  await page.goto('./#/crowdsec');
  await page.getByRole('tab', { name: 'Detections' }).click();
  await page.getByRole('button', { name: `Open the Detection of ${address},` }).first().click();
  await expect(detection(page, address).getByRole('button').first()).toBeVisible();
}

test('opening a Detection shows its requests, one Detection at a time', async ({ page }) => {
  const problems = watch(page);
  await open(page, '198.51.100.23');
  const requests = detection(page, '198.51.100.23').getByRole('listitem');
  await expect(requests).toHaveCount(11);
  await expect(requests.first()).toContainText('answered 404');
  await expect(requests.first()).toContainText('GET media.mars.example/admin');
  await expect(requests.first()).toContainText('User agent: Mozilla/5.0 (compatible; example-scanner/2.1)');

  await page.getByRole('button', { name: 'Open the Detection of 192.0.2.200,' }).first().click();
  await expect(detection(page, '192.0.2.200')).toContainText('CrowdSec kept 6 of its 41 requests');
  await expect(detection(page, '198.51.100.23')).toHaveCount(0);
  await page.getByRole('button', { name: 'Close the Detection of 192.0.2.200,' }).click();
  await expect(page.getByRole('region', { name: /^Detection of/ })).toHaveCount(0);
  expect(problems).toEqual([]);
});

test('what an attacker wrote in a request is text, never a link or a page', async ({ page }) => {
  const problems = watch(page);
  await open(page, '192.0.2.33');
  const opened = detection(page, '192.0.2.33');
  for (const text of ['/?s=<img src=x onerror=alert(1)>', '<a href="https://evil.example">click</a>', '/wp-content/\\u202egnp.exe', 'https://evil.example/\\x1b[31m']) {
    await expect(opened).toContainText(text);
  }
  await expect(opened.locator('a, img, script')).toHaveCount(0);
  expect(problems).toEqual([]);
});

test('the address of a Detection is lifted, banned and trusted from there', async ({ page }) => {
  const problems = watch(page);
  await open(page, '192.0.2.140');
  const opened = detection(page, '192.0.2.140');
  const ban = opened.getByRole('button', { name: 'Ban this address' });
  await expect(opened).toContainText('Banned now by this server.');
  await expect(ban).toHaveCount(0);

  await opened.getByRole('button', { name: 'Lift its Ban' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Lift the Ban' }).click();
  await expect(opened).toContainText('Not banned now.');
  await expect(opened.getByRole('button', { name: 'Lift its Ban' })).toHaveCount(0);

  await ban.click();
  const banning = page.getByRole('dialog').filter({ hasText: 'Ban an address' });
  await expect(banning.getByLabel('Address or range')).toHaveValue('192.0.2.140');
  await banning.getByRole('button', { name: 'Ban', exact: true }).click();
  await expect(opened).toContainText('Banned now by this server.');

  await opened.getByRole('button', { name: 'Trust this address' }).click();
  const trusting = page.getByRole('dialog').filter({ hasText: 'Trust an address' });
  await expect(trusting.getByLabel('Address or range')).toHaveValue('192.0.2.140');
  await expect(trusting).toContainText('lifts the Ban of this server');
  await trusting.getByRole('button', { name: 'Trust this address' }).click();
  await confirmIdentity(page);
  await expect(opened).toContainText('Saved as a Trusted address');
  await expect(opened.getByRole('button', { name: 'Trust this address' })).toHaveCount(0);

  await page.getByRole('tab', { name: 'Trusted addresses' }).click();
  await expect(page.getByRole('tabpanel')).toContainText('192.0.2.140');
  expect(problems).toEqual([]);
});

test('a Ban asked from a Detection is refused as in the Bans tab, with the reason', async ({ page }) => {
  await page.goto('./#/crowdsec');
  await page.getByRole('tab', { name: 'Trusted addresses' }).click();
  await page.getByRole('button', { name: 'Trust an address' }).click();
  const trusting = page.getByRole('dialog').filter({ hasText: 'Trust an address' });
  await trusting.getByLabel('Address or range').fill('203.0.113.180');
  await trusting.getByRole('button', { name: 'Trust this address' }).click();
  await confirmIdentity(page);
  await expect(trusting).toBeHidden();
  await page.getByRole('tab', { name: 'Detections' }).click();
  await page.getByRole('button', { name: 'Open the Detection of 203.0.113.180,' }).click();
  await detection(page, '203.0.113.180').getByRole('button', { name: 'Ban this address' }).click();
  const banning = page.getByRole('dialog').filter({ hasText: 'Ban an address' });
  await banning.getByRole('button', { name: 'Ban', exact: true }).click();
  await expect(banning.getByRole('alert')).toContainText('Trusted address');
});

test('an address refused without a Ban is not called banned', async ({ page }) => {
  await open(page, '203.0.113.180');
  await expect(detection(page, '203.0.113.180')).toContainText('Not banned, but CrowdSec refuses it now in another way');
});

test('a Detection gone since says so', async ({ page }) => {
  await page.clock.install();
  await page.goto('./#/crowdsec');
  await page.getByRole('tab', { name: 'Detections' }).click();
  const button = page.getByRole('button', { name: 'Open the Detection of 192.0.2.33,' });
  await button.waitFor();
  await page.clock.setSystemTime(Date.now() + 8 * 24 * 3600 * 1000);
  await button.click();
  await expect(page.getByRole('alert').filter({ hasText: 'The Detection cannot be opened' })).toContainText('no longer there');
});

test('an opened Detection fits the width of a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, '2001:db8:77::5');
  await page.addStyleTag({ content: '* { letter-spacing: 1px }' });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  const box = await detection(page, '2001:db8:77::5').boundingBox();
  expect(box.x + box.width).toBeLessThanOrEqual(390);
});
