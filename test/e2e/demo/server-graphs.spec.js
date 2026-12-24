import { test, expect } from '@playwright/test';
import { shot, watch } from './helpers.js';

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`the server's last hour, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.goto('./#/dashboard');
      await expect(page.getByRole('heading', { name: 'Server, last hour' })).toBeVisible();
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
