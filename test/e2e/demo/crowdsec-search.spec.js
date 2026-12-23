import { test, expect } from '@playwright/test';
import { confirmIdentity, shot, watch } from './helpers.js';

const card = (page) => page.locator('.card').filter({ has: page.getByRole('heading', { name: 'Is this address banned?' }) });

async function search(page, address) {
  await page.getByLabel('IP address', { exact: true }).fill(address);
  await page.getByRole('button', { name: 'Search', exact: true }).click();
}

test('the search says by what an address is banned, why, and lifts only what this server decided', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/crowdsec');
  await expect(card(page)).toContainText('That list bans 15,000 addresses now.');

  await search(page, '::ffff:198.51.100.23');
  await expect(card(page)).toContainText('198.51.100.23 is banned.');
  const found = card(page).locator('.found');
  await expect(found).toHaveCount(3);
  await expect(found.nth(0)).toContainText('By this server');
  await expect(found.nth(0)).toContainText('Why: Tried many addresses that do not exist');
  await expect(found.nth(0)).toContainText('Ends in 4 hours');
  await expect(found.nth(1)).toContainText('By this server, with the range 198.51.100.0/24');
  await expect(found.nth(2)).toContainText('By the Community list');
  await expect(found.nth(2)).toContainText('Why: http:bruteforce');
  await expect(found.nth(2).getByRole('button')).toHaveCount(0);

  // Lifted from there: the result and the list below follow.
  await found.nth(0).getByRole('button', { name: 'Lift' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: 'Lift the Ban' }).click();
  await dialog.getByRole('button', { name: 'Leave it banned' }).click();
  await expect(found).toHaveCount(2);
  await expect(page.getByRole('button', { name: 'Lift the Ban of 198.51.100.23', exact: true })).toHaveCount(0);

  // Lifted from the list: the result follows too.
  await page.getByRole('button', { name: 'Lift the Ban of 198.51.100.0/24', exact: true }).click();
  await dialog.getByRole('button', { name: 'Lift the Ban' }).click();
  await expect(found).toHaveCount(1);
  await expect(found).toContainText('By the Community list');

  await search(page, '192.0.2.66');
  await expect(card(page)).toContainText('192.0.2.66 is banned.');
  // The Community list is only in the search.
  await expect(page.getByRole('table')).not.toContainText('192.0.2.66');
  await search(page, '192.0.2.1');
  await expect(card(page)).toContainText('192.0.2.1 is not banned.');
  await expect(found).toHaveCount(0);
  expect(problems).toEqual([]);
});

test('an address only the Community list bans can be trusted from the search', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/crowdsec');
  const trust = card(page).getByRole('button', { name: 'Trust this address' });
  // This server bans it too: lifting comes first.
  await search(page, '198.51.100.23');
  await expect(card(page)).toContainText('By the Community list');
  await expect(trust).toHaveCount(0);

  await search(page, '192.0.2.66');
  await expect(card(page)).toContainText('the address would be banned again');
  await trust.click();
  const dialog = page.getByRole('dialog').filter({ hasText: 'Trust an address' });
  await expect(dialog.getByLabel('Address or range')).toHaveValue('192.0.2.66');
  await dialog.getByRole('button', { name: 'Trust this address' }).click();
  await confirmIdentity(page);
  await expect(dialog).toBeHidden();
  await expect(card(page)).toContainText('It is now a Trusted address');
  await expect(trust).toHaveCount(0);
  await expect(async () => {
    await search(page, '192.0.2.66');
    await expect(card(page)).toContainText('192.0.2.66 is not banned.', { timeout: 500 });
  }).toPass();
  expect(problems).toEqual([]);
});

for (const width of [1280, 390]) {
  test(`an address refused without a Ban is told apart, and can only be trusted, at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await page.goto('./#/crowdsec');
    await search(page, '203.0.113.180');
    await expect(card(page)).toContainText('203.0.113.180 is not banned, but CrowdSec refuses it.');
    const found = card(page).locator('.found');
    await expect(found).toHaveCount(1);
    await expect(found).toContainText('Refused in another way than a Ban, such as a captcha');
    await expect(found).toContainText('Why: Looked for which software the server runs');
    await expect(found).toContainText('made outside Marineris, so it cannot be lifted here');
    await expect(found.getByRole('button')).toHaveCount(0);
    await expect(card(page)).not.toContainText('next receives the list');
    await expect(card(page).getByRole('button', { name: 'Trust this address' })).toBeVisible();
    await shot(page, 'search-other');
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  });
}

test('what is not one address is refused with the reason, and no answer stays', async ({ page }) => {
  await page.goto('./#/crowdsec');
  await search(page, '192.0.2.1');
  await expect(card(page)).toContainText('is not banned.');
  await search(page, '192.0.2');
  await expect(card(page).getByRole('alert')).toHaveText('must be an IP address, such as 192.0.2.7 or 2001:db8::7');
  await expect(card(page)).not.toContainText('is not banned.');
  await search(page, '198.51.100.0/24');
  await expect(card(page).getByRole('alert')).toHaveText('must be one IP address, not a range');
});

test('the search and its answer fit the width of a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('./#/crowdsec');
  await search(page, '2001:db8:bad:1:1234:5678:9abc:def0');
  await expect(card(page)).toContainText('is banned.');
  await page.addStyleTag({ content: '* { letter-spacing: 1px }' });
  const box = await card(page).getByRole('button', { name: 'Lift' }).boundingBox();
  expect(box.x + box.width).toBeLessThanOrEqual(390);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
});
