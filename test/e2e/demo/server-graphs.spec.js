import { test, expect } from '@playwright/test';
import { shot, watch } from './helpers.js';

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`the server's last hour, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.goto('./#/dashboard');
      await expect(page.getByRole('heading', { name: 'Server', exact: true })).toBeVisible();
      for (const name of [/^Processor from .* Now: [\d.]+ %\.$/, /^Memory from .* Now: [\d.]+ GB\.$/]) {
        const graph = page.getByRole('img', { name });
        await expect(graph).toBeVisible();
        // Nothing is drawn across the time without measurements.
        expect((await graph.locator('path').getAttribute('d')).match(/M/g)).toHaveLength(2);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      await shot(page, `server-graphs-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

const period = (page, name) => page.getByRole('radiogroup', { name: 'Period of the graphs' }).getByRole('radio', { name, exact: true });
const line = (page) => page.getByRole('img', { name: /^Processor from / }).locator('path').getAttribute('d');

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`the period of the graphs, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.goto('./#/dashboard');
      await expect(period(page, '1 hour')).toBeChecked();
      for (const name of ['24 hours', '7 days', '90 days']) {
        const before = await line(page);
        await period(page, name).check();
        await expect.poll(() => line(page)).not.toBe(before);
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
        await shot(page, `period-${name.replace(' ', '-')}-${theme}`);
      }
      expect(problems).toEqual([]);
    });
  }
}

test('the period is remembered, and changes with the keyboard', async ({ page }) => {
  await page.goto('./#/dashboard');
  await period(page, '1 hour').focus();
  await page.keyboard.press('ArrowRight');
  await expect(period(page, '24 hours')).toBeChecked();
  await page.keyboard.press('ArrowRight');
  await page.reload();
  await expect(period(page, '7 days')).toBeChecked();
  await expect(period(page, '1 hour')).not.toBeChecked();
});

test('the graphs follow by themselves, but not while the page is hidden', async ({ page }) => {
  await page.clock.install();
  await page.goto('./#/dashboard');
  await expect(page.getByRole('img', { name: /^Processor from / })).toBeVisible();
  // The demo answers after a short while, on the same clock.
  const after = async (ms) => {
    await page.clock.runFor(ms);
    await page.clock.runFor(1000);
    return line(page);
  };
  const first = await line(page);
  const second = await after(11_000);
  expect(second).not.toBe(first);

  const show = (visible) => page.evaluate((hidden) => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
    document.dispatchEvent(new Event('visibilitychange'));
  }, !visible);
  await show(false);
  expect(await after(120_000)).toBe(second);
  await show(true);
  expect(await after(1000)).not.toBe(second);
});
