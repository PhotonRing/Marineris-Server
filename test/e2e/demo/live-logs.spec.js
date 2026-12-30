import { test, expect } from '@playwright/test';
import { handOver, shot, watch } from './helpers.js';

const dialog = (page) => page.getByRole('dialog');
const log = (page, name) => page.getByRole('region', { name: `Log of ${name}`, exact: true });
const logs = (page, container) =>
  page.getByRole('row').filter({ has: page.getByRole('button', { name: container, exact: true }) }).getByRole('button', { name: 'Logs', exact: true });

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`the live log of a container, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.goto('./#/containers');
      await logs(page, 'home-assistant').click();
      await expect(page).toHaveURL(/#\/containers\/home-assistant\/logs$/);
      await expect(dialog(page).getByRole('heading', { name: 'Logs · home-assistant' })).toBeVisible();
      await expect(dialog(page).getByText('Live', { exact: true })).toBeVisible();
      await expect(log(page, 'home-assistant')).toContainText('home-assistant: started');
      // New lines come by themselves.
      await expect(log(page, 'home-assistant')).toContainText(/request 1 answered/);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      expect(await dialog(page).evaluate((d) => d.scrollWidth <= d.clientWidth)).toBe(true);
      await shot(page, `live-log-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

test('the log stays at its end, and the keyboard scrolls it', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 300 });
  await page.goto('./#/containers/home-assistant/logs');
  const region = log(page, 'home-assistant');
  const fromEnd = () => region.evaluate((r) => Math.round(r.scrollHeight - r.scrollTop - r.clientHeight));
  await expect(region).toContainText(/request 4 answered/, { timeout: 20_000 });
  expect(await region.evaluate((r) => r.scrollHeight > r.clientHeight)).toBe(true);
  await expect.poll(fromEnd).toBeLessThan(8);
  await region.focus();
  await page.keyboard.press('Home');
  await expect.poll(() => region.evaluate((r) => r.scrollTop)).toBe(0);
  // New lines are not read out one by one.
  await expect(region).not.toHaveAttribute('aria-live');
});

test('the log opens and closes with the page as it was', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 400 });
  await page.goto('./#/containers');
  await logs(page, 'whoami').scrollIntoViewIfNeeded();
  const scrolled = await page.evaluate(() => window.scrollY);
  expect(scrolled).toBeGreaterThan(0);
  await logs(page, 'whoami').click();
  // It does not run.
  await expect(dialog(page).getByText('Stopped', { exact: true })).toBeVisible();
  await expect(log(page, 'whoami')).toContainText('whoami stopped, with exit code 0.');
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(/#\/containers$/);
  await expect(logs(page, 'whoami')).toBeFocused();
  expect(await page.evaluate(() => window.scrollY)).toBe(scrolled);
  await page.goBack();
  await expect(dialog(page)).toBeVisible();
  await page.goBack();
  await expect(dialog(page)).toHaveCount(0);
});

test('the address of a log says why it cannot be read', async ({ page }) => {
  await page.goto('./#/containers/gone/logs');
  await expect(dialog(page).getByRole('alert')).toHaveText('there is no container with this name');
  await expect(dialog(page).getByText('Live', { exact: true })).toHaveCount(0);
  await handOver(page);
  await page.goto('./#/containers/marineris-caddy/logs');
  await expect(dialog(page).getByRole('alert')).toContainText('may quote an Override');
  await expect(page.getByRole('region', { name: /^Log of/ })).toHaveCount(0);
});

test('a hidden tab reads nothing, and goes on when it is shown', async ({ page }) => {
  await page.goto('./#/containers/home-assistant/logs');
  const region = log(page, 'home-assistant');
  await expect(region).toContainText(/request 1 answered/);
  const show = (shown) => page.evaluate((hidden) => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
    document.dispatchEvent(new Event('visibilitychange'));
  }, !shown);
  await show(false);
  const before = await region.textContent();
  await page.waitForTimeout(4000); // a line comes every three seconds at most
  expect(await region.textContent()).toBe(before);
  await show(true);
  await expect.poll(async () => (await region.textContent()).length).toBeGreaterThan(before.length);
  expect((await region.textContent()).startsWith(before)).toBe(true);
  expect((await region.textContent()).match(/home-assistant: started/g)).toHaveLength(before.match(/home-assistant: started/g).length);
  await expect(dialog(page).getByText('Live', { exact: true })).toBeVisible();
});
