import { test, expect } from '@playwright/test';
import { call, progress, shot, update, watch } from './helpers.js';

// The live view goes on from one container to the next.
const log = (page, name) => page.getByRole('region', { name: `Log of ${name}`, exact: true });
const state = (page, word) => page.getByRole('status').getByText(word, { exact: true });
// What the log shows after a text: its marks and its lines, without their times.
const after = (region, text) => region.locator('.line, .mark').evaluateAll((all, text) => {
  const rows = all.map((one) => one.textContent);
  return rows.slice(rows.findLastIndex((row) => row.includes(text)));
}, text);

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`a service that is recreated goes on in the same view, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.goto('./#/stacks/media/services/jellyfin/logs');
      const region = log(page, 'jellyfin');
      await expect(region).toContainText('Slow HTTP Response');
      const first = await region.locator('.line').first().textContent();
      await page.getByRole('button', { name: 'Recreate', exact: true }).click();
      await expect(region).toContainText(/exit code 0.*is a new container.*Startup complete.*Slow HTTP Response/s, { timeout: 15_000 });
      const rows = await after(region, 'stopped');
      expect(rows[0]).toMatch(/^jellyfin stopped, with exit code 0\. \S/);
      expect(rows[1]).toMatch(/^jellyfin is a new container, in place of the one before\. .* gone once you leave this view\. \S/);
      // The lines of the former one are still there.
      expect(await region.locator('.line').first().textContent()).toBe(first);
      await expect(state(page, 'Live')).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      await shot(page, `live-log-replaced-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

test('a container that stops, starts and is removed says so in its log', async ({ page }) => {
  await page.clock.install();
  const backend = page.waitForResponse(/\/assets\/backend-[^/]+\.js$/);
  await page.goto('./#/containers/home-assistant/logs');
  const file = (await backend).url();
  const does = (...args) => page.evaluate(async ([file, args]) => (await (await import(file)).handle(...args)).status, [file, args]);
  const region = log(page, 'home-assistant');
  await expect(region).toContainText(/temperature is now/);
  expect(await does('POST', '/api/containers/home-assistant/stop')).toBe(200);
  await expect(region).toContainText('home-assistant stopped, with exit code 0.');
  await expect(state(page, 'Stopped')).toBeVisible();
  // Each turn says it again: it shows once.
  await page.clock.runFor(130_000);
  await expect(state(page, 'Stopped')).toBeVisible();
  expect(await after(region, 'stopped')).toHaveLength(1);
  expect(await does('POST', '/api/containers/home-assistant/start')).toBe(200);
  await expect(region).toContainText(/home-assistant started\..*Home Assistant initialized.*temperature is now/s, { timeout: 15_000 });
  await expect(state(page, 'Live')).toBeVisible();

  expect(await does('DELETE', '/api/containers/home-assistant')).toBe(200);
  await expect(state(page, 'Stopped')).toBeVisible();
  await page.clock.runFor(62_000);
  await expect(region).toContainText('home-assistant was removed, and its log with it: the lines above are gone once you leave this view.');
  await expect(region).toContainText(/temperature is now/);
  await shot(page, 'live-log-removed');
});

test('the logs open and stay live during an Update', async ({ page }) => {
  await page.goto('./#/stacks/media');
  await update(page);
  await expect(progress(page)).toBeVisible();
  await page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: /^Logs · all services/ }).click();
  const region = log(page, 'media, all services');
  await expect(state(page, 'Live')).toBeVisible();
  await expect(region).toContainText(/jellyfin is a new container/, { timeout: 30_000 });
  await expect(state(page, 'Live')).toBeVisible();
  await shot(page, 'live-log-update');
});

test('a service that is added to the stack joins its view', async ({ page }) => {
  await page.goto('./#/stacks/media/logs');
  const region = log(page, 'media, all services');
  await expect(region).toContainText(/Film \d+,/);
  const { compose, env } = await call(page, 'GET', '/api/stacks/media');
  await call(page, 'PUT', '/api/stacks/media', { compose: compose.replace(/^services:\n/m, 'services:\n  extra:\n    image: traefik/whoami:v1.11\n'), env });
  await call(page, 'POST', '/api/stacks/media/deploy');
  await expect(region).toContainText('media-extra-1 started.');
  await expect(region.locator('.speaker', { hasText: /^extra$/ })).not.toHaveCount(0);
});
