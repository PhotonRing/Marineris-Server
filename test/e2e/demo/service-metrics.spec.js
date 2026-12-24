import { test, expect } from '@playwright/test';
import { shot, watch } from './helpers.js';

const graph = (page, title) => page.locator('figure').filter({ has: page.getByText(title, { exact: true }) });
const pick = (page, service) => page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: new RegExp(`^${service}`) }).click();
const img = (page, name) => page.getByRole('img', { name });

async function open(page, stack = 'media') {
  await page.goto(`./#/stacks/${stack}`);
  await page.getByRole('tab', { name: 'Metrics', exact: true }).click();
  await expect(graph(page, 'Memory')).toBeVisible();
}

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`the metrics of a service, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await open(page);
      await expect(page.getByRole('tab')).toHaveText([/Overview/, /Logs/, /Metrics/, /Environment/, /Mounts/, /Network/, /Labels/, /Icon/, /Terminal/]);
      await expect(img(page, /^Processor from .* Now: [\d.]+ %\. Average: [\d.]+ %\. Highest: [\d.]+ %\.$/)).toBeVisible();
      await expect(page.getByText('100 % is the whole server')).toBeVisible();
      // Close to its limit: this one is drawn.
      await expect(img(page, /^Memory from .* Now: [\d.]+ MB\. .* Limit: 1\.0 GB\.$/)).toBeVisible();
      await expect(graph(page, 'Memory').locator('.graph-others')).toContainText('Limit 1.0 GB');
      await expect(graph(page, 'Memory').locator('.graph-limit')).toHaveCount(1);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      await shot(page, `service-metrics-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

test('each service has its own metrics', async ({ page }) => {
  await open(page);
  await pick(page, 'jellyseerr');
  // Without a limit, none is written.
  await expect(img(page, /^Memory from .* Highest: [\d.]+ MB\.$/)).toBeVisible();
  await expect(graph(page, 'Memory')).not.toContainText('Limit');
  await pick(page, 'jellyfin');
  await expect(graph(page, 'Memory')).toContainText('Limit');
});

test('a limit far above what is used is written, not drawn', async ({ page }) => {
  await open(page, 'monitoring');
  await expect(graph(page, 'Memory')).toContainText('Limit 512.0 MB');
  await expect(graph(page, 'Memory').locator('.graph-limit')).toHaveCount(0);
});

test('a service that was never deployed has no measurement', async ({ page }) => {
  await open(page, 'home');
  await expect(page.getByText('Nothing was measured during this time.')).toHaveCount(2);
  await shot(page, 'service-metrics-none');
});

test('the period is the one of the Status dashboard', async ({ page }) => {
  await page.goto('./#/dashboard');
  await page.getByRole('radio', { name: '7 days', exact: true }).check();
  await open(page);
  await expect(page.getByRole('radio', { name: '7 days', exact: true })).toBeChecked();
  await expect(graph(page, 'Processor')).toContainText('Highest average');
  await page.getByRole('radio', { name: '24 hours', exact: true }).check();
  await expect(graph(page, 'Processor')).not.toContainText('Highest average');
  await page.goto('./#/dashboard');
  await expect(page.getByRole('radio', { name: '24 hours', exact: true })).toBeChecked();
});

// The page asks for its services every five seconds; the graphs keep their own time.
test('a refresh of the page does not reload the graphs', async ({ page }) => {
  await page.clock.install();
  await open(page);
  const line = () => graph(page, 'Processor').locator('.graph-line').getAttribute('d');
  const first = await line();
  await page.clock.runFor(6000);
  expect(await line()).toBe(first);
  await page.clock.runFor(6000);
  expect(await line()).not.toBe(first);
});
