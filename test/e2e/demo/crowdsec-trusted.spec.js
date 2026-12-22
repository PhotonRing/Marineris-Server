import { test, expect } from '@playwright/test';
import { watch } from './helpers.js';

const SHOTS = process.env.E2E_SHOTS; // a folder: keep pictures of the tab
const shot = (page, name) => SHOTS && page.screenshot({ path: `${SHOTS}/${name}-${page.viewportSize().width}.png`, fullPage: true });

const line = (page, address) => page.getByRole('row').filter({ has: page.getByRole('button', { name: `Change ${address}`, exact: true }) });
const dialog = (page, name) => page.getByRole('dialog').filter({ has: page.getByRole('heading', { name }) });
const adding = (page) => dialog(page, 'Trust an address');

async function openTab(page) {
  await page.goto('./#/crowdsec');
  await page.getByRole('tab', { name: 'Trusted addresses' }).click();
  await expect(line(page, '192.0.2.32/28')).toBeVisible();
}

async function confirmIdentity(page) {
  const stepUp = dialog(page, "Confirm it's you");
  await stepUp.getByLabel('Password').fill('anything');
  await stepUp.getByLabel('Authenticator code').fill('123456');
  await stepUp.getByRole('button', { name: 'Confirm' }).click();
}

// inDays is the value of a date field.
const inDays = (page, n) => page.evaluate((days) => {
  const d = new Date();
  d.setDate(d.getDate() + days);
  return [d.getFullYear(), String(d.getMonth() + 1).padStart(2, '0'), String(d.getDate()).padStart(2, '0')].join('-');
}, n);

test('trusting an address names the Bans it lifts, asks for a step-up, then waits to be applied', async ({ page }) => {
  const problems = watch(page);
  await openTab(page);
  await expect(line(page, '192.0.2.32/28')).toContainText(/Office.*never.*admin.*applied/);
  await expect(line(page, '2001:db8:40:1::/64')).toContainText('in 21 days');
  await shot(page, 'list');

  await page.getByRole('button', { name: 'Trust an address' }).click();
  const form = adding(page);
  const save = form.getByRole('button', { name: 'Trust this address' });
  await expect(form).toContainText('The rate limit, the sign-in and the Login ban still apply to it');
  await expect(save).toBeDisabled();
  await form.getByLabel('Address or range').fill('198.51.100.23');
  await expect(form.getByRole('status')).toContainText('Trusting 198.51.100.23 lifts 2 Bans of this server: 198.51.100.23, 198.51.100.0/24.');
  await expect(form.getByRole('status')).toContainText('198.51.100.0/24 is a banned range, lifted whole');
  await shot(page, 'add-lifts');
  await form.getByLabel('Note').fill('My phone');
  await save.click();
  await confirmIdentity(page);
  await expect(page.locator('.toast')).toContainText('Caddy can need 15 more seconds');
  await expect(form).toBeHidden();
  await expect(line(page, '198.51.100.23')).toContainText(/My phone.*waiting/);
  await shot(page, 'waiting');
  await expect(line(page, '198.51.100.23')).toContainText('applied', { timeout: 10000 });

  await page.getByRole('tab', { name: 'Bans' }).click();
  await expect(page.getByRole('button', { name: /^Lift the Ban of/ })).toHaveCount(2);
  await page.getByRole('link', { name: 'Audit log', exact: true }).click();
  await expect(page.getByRole('row').filter({ hasText: 'trusted_address.add' })).toContainText('198.51.100.23');
  expect(problems).toEqual([]);
});

test('an address that cannot be trusted is refused before saving, with the reason', async ({ page }) => {
  await openTab(page);
  await page.getByRole('button', { name: 'Trust an address' }).click();
  const form = adding(page);
  for (const [typed, why] of [['198.51.100', 'must be an IP address'], ['198.0.0.0/8', 'is too wide: at most a /16'], ['::ffff:192.0.2.40/124', '192.0.2.32/28 is already a Trusted address']]) {
    await form.getByLabel('Address or range').fill(typed);
    await expect(form.locator('#trusted-address-error')).toContainText(why);
    await expect(form.getByRole('button', { name: 'Trust this address' })).toBeDisabled();
  }
  await form.getByLabel('Address or range').fill('203.0.113.99');
  await expect(form.getByRole('status')).toContainText('No Ban of this server covers 203.0.113.99.');
  await expect(form.getByRole('status')).toContainText('If the Community list bans it, that Ban is lifted too.');
  await expect(form.locator('#trusted-address-error')).toBeEmpty();
});

test('"Use my current address" proposes it for 30 days', async ({ page }) => {
  await openTab(page);
  await page.getByRole('button', { name: 'Trust an address' }).click();
  const form = adding(page);
  await form.getByRole('button', { name: 'Use my current address' }).click();
  await expect(form.getByLabel('Address or range')).toHaveValue('203.0.113.24');
  await expect(form.getByLabel('Trusted until')).toHaveValue(await inDays(page, 30));
  await expect(form).toContainText('your provider may give this address to someone else later');
  await expect(form.getByRole('status')).toContainText('No Ban of this server');
  await shot(page, 'current');
});

test('an earlier end needs no step-up, a later or removed one does', async ({ page }) => {
  await openTab(page);
  const address = '2001:db8:40:1::/64';
  const form = dialog(page, 'Change a Trusted address');
  await page.getByRole('button', { name: `Change ${address}` }).click();
  await expect(form).toContainText('The address cannot change');
  await form.getByLabel('Note').fill('Home, until we move');
  await form.getByLabel('Trusted until').fill(await inDays(page, 10));
  await form.getByRole('button', { name: 'Save' }).click();
  await expect(form).toBeHidden();
  await expect(line(page, address)).toContainText(/Home, until we move.*in (10|11) days/);

  await page.getByRole('button', { name: `Change ${address}` }).click();
  await form.getByLabel('Trusted until').fill('');
  await expect(form).toContainText('Removing the end asks you to confirm your identity.');
  await shot(page, 'change');
  await form.getByRole('button', { name: 'Save' }).click();
  await confirmIdentity(page);
  await expect(form).toBeHidden();
  await expect(line(page, address)).toContainText('never');
});

test('a Trusted address is removed; those managed outside Marineris are only shown', async ({ page }) => {
  await openTab(page);
  await page.getByRole('button', { name: 'Remove 192.0.2.32/28' }).click();
  await dialog(page, 'Remove a Trusted address').getByRole('button', { name: 'Remove', exact: true }).click();
  await expect(page.locator('.toast')).toHaveText('192.0.2.32/28 is no longer trusted.');
  await expect(line(page, '192.0.2.32/28')).toHaveCount(0);
  const outside = page.locator('.card').filter({ has: page.getByRole('heading', { name: 'Managed outside Marineris' }) });
  await expect(outside).toContainText('192.0.2.200');
  await expect(outside).toContainText('uptime-monitor');
  await expect(outside.getByRole('button')).toHaveCount(0);
});

test('the Trusted addresses fit the width of a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openTab(page);
  await shot(page, 'list');
  const fits = async () => expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await fits();
  const box = await page.getByRole('button', { name: 'Remove 2001:db8:40:1::/64' }).boundingBox();
  expect(box.x + box.width).toBeLessThanOrEqual(390);
  await page.getByRole('button', { name: 'Trust an address' }).click();
  await adding(page).getByLabel('Address or range').fill('198.51.100.23');
  await expect(adding(page).getByRole('status')).toContainText('lifted whole');
  await shot(page, 'add-lifts');
  await fits();
});
