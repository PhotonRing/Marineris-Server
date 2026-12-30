import { readFile } from 'node:fs/promises';
import { test, expect } from '@playwright/test';
import { shot, watch } from './helpers.js';

const button = (page, name) => page.getByRole('button', { name });
const region = (page) => page.getByRole('region', { name: /^Log of/ });
const today = () => new Date().toISOString().slice(0, 10);
const saved = async (page, name) => {
  const [file] = await Promise.all([page.waitForEvent('download'), button(page, name).press('Enter')]);
  return { name: file.suggestedFilename(), lines: (await readFile(await file.path(), 'utf8')).split('\n') };
};
const TIME = String.raw`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d+Z `;

test('the whole log of a container is a file, without its colours', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/containers/jellyseerr/logs');
  await expect(region(page).locator('.line')).not.toHaveCount(0);
  await expect(page.getByText('May contain secrets: read it before sharing it.')).toBeVisible();
  await expect(button(page, 'Download the lines shown here')).toHaveCount(0);
  const { name, lines } = await saved(page, 'Download the whole log');
  expect(name).toBe(`jellyseerr_${today()}.log`);
  expect(lines.length).toBeGreaterThan(7000); // 500 are on screen
  expect(lines.pop()).toBe('');
  for (const line of lines) expect(line).toMatch(new RegExp(`${TIME}\\S+ \\[(debug|info|error)\\]\\[`));
  expect(lines.some((line) => line.endsWith(': 429 Too Many Requests, trying again later'))).toBe(true);
  expect(problems).toEqual([]);
});

test('the lines shown of a stack are a file, whatever the filter', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks/media/logs');
  await expect(region(page).locator('.line')).not.toHaveCount(0);
  await expect(button(page, 'Download the whole log')).toHaveCount(0);
  await page.getByRole('searchbox', { name: 'Filter the lines' }).fill('no line has this');
  await expect(region(page).locator('.line')).toHaveCount(0);
  const { name, lines } = await saved(page, 'Download the lines shown here');
  expect(name).toBe(`media-all-services_${today()}.log`);
  expect(lines.length).toBeGreaterThan(100);
  expect(lines[0]).toMatch(new RegExp(`${TIME}[a-z]+ `));
  expect(problems).toEqual([]);
});

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`the downloads fit, ${theme}, at ${width} px`, async ({ page }) => {
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.setViewportSize({ width, height: 900 });
      const fits = () => expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
      for (const [address, name] of [['containers/jellyseerr/logs', 'whole log'], ['stacks/media/services/jellyfin/logs', 'whole log'], ['stacks/media/logs', 'lines shown here']]) {
        await page.goto(`./#/${address}`);
        await button(page, `Download the ${name}`).scrollIntoViewIfNeeded();
        await expect(button(page, `Download the ${name}`)).toBeInViewport({ ratio: 1 });
        await fits();
        await shot(page, `download-${address.replaceAll('/', '-')}-${theme}`);
      }
    });
  }
}
