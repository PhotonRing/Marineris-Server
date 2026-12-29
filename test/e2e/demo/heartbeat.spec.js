// The Heartbeat, on the Settings tab of the Alerts page.
import { test, expect } from '@playwright/test';
import { call, confirmIdentity, handOver, shot, watch } from './helpers.js';

const SECRET = 'https://hc-ping.example.org/s3cret';
const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
const card = (page) => page.getByRole('region', { name: 'Heartbeat' });

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`the Heartbeat is set, moved to the local network and turned off (${width} px, ${theme})`, async ({ page }) => {
      const problems = watch(page);
      page.on('dialog', (d) => d.accept());
      await page.setViewportSize({ width, height: 900 });
      await page.goto('./#/alerts/settings');
      const beat = card(page);
      await expect(beat.getByText('Off', { exact: true })).toBeVisible();
      if (await page.evaluate(() => document.documentElement.dataset.theme) !== theme) await page.getByRole('button', { name: 'Toggle theme' }).click();
      await shot(page, `heartbeat-off-${theme}`);

      // A route of this server: refused, and why.
      const [{ host }] = await call(page, 'GET', '/api/routes');
      const address = beat.getByRole('textbox');
      const save = beat.getByRole('button', { name: 'Save and call' });
      await address.fill(`https://${host}/api/push/s3cret`);
      await save.click();
      await confirmIdentity(page);
      await expect(address).toHaveAccessibleDescription(/must not be on a route of this server, which stops with it/);
      await expect(address).toHaveAttribute('aria-invalid', 'true');
      await shot(page, `heartbeat-refused-${theme}`);

      await address.fill(SECRET);
      await address.press('Enter');
      await expect(beat.getByRole('status').filter({ hasText: 'The first call worked: the service answered HTTP 200.' })).toBeVisible();
      await expect(beat).toContainText('https://hc-ping.example.org');
      await expect(beat).toContainText(/Last success\s*just now/);
      await expect(beat).toContainText(/Last failure\s*never/);
      await expect(address).toHaveValue('');
      await expect(page.locator('body')).not.toContainText('s3cret');
      await fits(page);
      await shot(page, `heartbeat-on-${theme}`);

      // The local network, with a warning for HTTP.
      await address.fill('http://kuma.lan:3001/api/push/s3cret');
      await beat.getByLabel('On the local network').check();
      await expect(beat.getByText('With HTTP, the address can be read on the network.')).toBeVisible();
      await shot(page, `heartbeat-local-${theme}`);
      await save.click();
      await expect(beat).toContainText('http://kuma.lan:3001');
      await expect(beat).toContainText('(local network, not encrypted)');
      await fits(page);

      await beat.getByRole('button', { name: 'Turn off' }).click();
      await expect(beat.getByText('Off', { exact: true })).toBeVisible();
      const audit = (await call(page, 'GET', '/api/audit')).filter((a) => a.action === 'alert.heartbeat').map((a) => a.details);
      expect(audit).toEqual(['off: kuma.lan:3001', 'hc-ping.example.org → kuma.lan:3001; address changed; now on the local network', 'on: hc-ping.example.org']);
      expect(problems).toEqual([]);
    });
  }
}

test('an Administrator turns off a Heartbeat of the local network, and does not change it', async ({ page }) => {
  await page.goto('./#/alerts/settings');
  const beat = card(page);
  await beat.getByRole('textbox').fill('http://kuma.lan/s3cret');
  await beat.getByLabel('On the local network').check();
  await beat.getByRole('button', { name: 'Save and call' }).click();
  await confirmIdentity(page);
  await expect(beat).toContainText('http://kuma.lan');
  await handOver(page);
  await page.goto('./#/alerts/settings');
  await expect(beat).toContainText('Only the Owner changes this address: it is on the local network.');
  await expect(beat.getByRole('textbox')).toHaveCount(0);
  await beat.getByRole('button', { name: 'Turn off' }).click();
  await expect(beat.getByRole('textbox')).toBeVisible();
  await expect(beat.getByLabel('On the local network')).toHaveCount(0);
});
