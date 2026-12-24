import { test, expect } from '@playwright/test';
import { shot, watch } from './helpers.js';

const graph = (page, title) => page.locator('figure').filter({ has: page.getByText(title, { exact: true }) });
const readout = (page, title) => graph(page, title).locator('.graph-readout');

async function open(page) {
  await page.goto('./#/dashboard');
  await expect(page.getByRole('slider', { name: 'Processor, value by value' })).toBeVisible();
}

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`the server's last hour, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await open(page);
      for (const [name, lines] of [
        [/^Processor from .* Now: [\d.]+ %\. Average: [\d.]+ %\. Highest: [\d.]+ %\.$/, 1],
        [/^Memory from .* Now: [\d.]+ GB\. Average: [\d.]+ GB\. Highest: [\d.]+ GB\.$/, 1],
        [/^Network from .* In: now [\d.]+ [KM]B\/s, average .*, highest .* Out: now [\d.]+ [KM]B\/s, average .*, highest .*$/, 2],
        [/^Disk: Data from .* Now: [\d.]+ GB\. Average: [\d.]+ GB\. Highest: [\d.]+ GB\.$/, 1],
      ]) {
        const paths = page.getByRole('img', { name }).locator('path');
        await expect(paths).toHaveCount(lines);
        // Nothing is drawn across the time without measurements.
        for (const path of await paths.all()) expect((await path.getAttribute('d')).match(/M/g)).toHaveLength(2);
      }
      await expect(graph(page, 'Processor').locator('.graph-scale')).toHaveText('100 %50 %0 %');
      await expect(graph(page, 'Memory').locator('.graph-scale')).toHaveText('32 GB16 GB0 B');
      await expect(graph(page, 'Disk: Data').locator('.graph-scale')).toHaveText('480 GB240 GB0 B');
      // The two lines differ by more than their colour.
      const dashes = await graph(page, 'Network').getByRole('img').locator('path').evaluateAll((l) => l.map((p) => getComputedStyle(p).strokeDasharray));
      expect(dashes[0]).toBe('none');
      expect(dashes[1]).not.toBe('none');
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      await shot(page, `server-graphs-${theme}`);
      await graph(page, 'Network').getByRole('slider').hover({ position: { x: 60, y: 80 } });
      await expect(readout(page, 'Network')).toBeVisible();
      await shot(page, `server-graphs-read-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

test('a value and its time are read under the pointer, in the time zone of the browser', async ({ browser }) => {
  // Half an hour off every server's zone.
  const context = await browser.newContext({ timezoneId: 'Asia/Kolkata', locale: 'en-GB' });
  const page = await context.newPage();
  await open(page);
  const slider = graph(page, 'Processor').getByRole('slider');
  const box = await slider.boundingBox();
  await expect(readout(page, 'Processor')).toHaveCount(0);
  await page.mouse.move(box.x + box.width - 1, box.y + 20);
  await expect(readout(page, 'Processor')).toHaveText(/^\d\d:\d\d:\d\d\s*[\d.]+ %\s*$/);
  const [hours, minutes] = (await readout(page, 'Processor').innerText()).split(':').map(Number);
  const now = new Date(Date.now() + 5.5 * 3600_000);
  const apart = Math.abs(hours * 60 + minutes - now.getUTCHours() * 60 - now.getUTCMinutes());
  expect(Math.min(apart, 1440 - apart)).toBeLessThanOrEqual(2);
  // It stays inside the graph at both ends.
  for (const x of [1, box.width - 1]) {
    await page.mouse.move(box.x + x, box.y + 20);
    const read = await readout(page, 'Processor').boundingBox();
    expect(read.x).toBeGreaterThanOrEqual(box.x);
    expect(read.x + read.width).toBeLessThanOrEqual(box.x + box.width);
  }
  // The time without measurements, 20 minutes after the start.
  await page.mouse.move(box.x + (box.width * 125) / 359, box.y + 20);
  await expect(readout(page, 'Processor')).toContainText('Not measured');
  await page.mouse.move(box.x, box.y - 60);
  await expect(readout(page, 'Processor')).toHaveCount(0);
  await context.close();
});

test('a graph is read with the keyboard', async ({ page }) => {
  await open(page);
  const slider = page.getByRole('slider', { name: 'Network, value by value' });
  await page.getByRole('slider', { name: 'Memory, value by value' }).focus();
  await page.keyboard.press('Tab');
  await expect(slider).toBeFocused();
  await expect(readout(page, 'Network')).toBeVisible();
  await expect(slider).toHaveAttribute('aria-valuenow', '359');
  await expect(slider).toHaveAttribute('aria-valuetext', /: In [\d.]+ [KM]B\/s, Out [\d.]+ [KM]B\/s$/);
  for (const [key, at] of [['ArrowLeft', 358], ['ArrowRight', 359], ['Home', 0], ['PageUp', 36], ['ArrowRight', 37]]) {
    await page.keyboard.press(key);
    await expect(slider).toHaveAttribute('aria-valuenow', String(at));
  }
  for (let i = 0; i < 2; i++) await page.keyboard.press('PageUp');
  for (let i = 0; i < 12; i++) await page.keyboard.press('ArrowRight');
  await expect(slider).toHaveAttribute('aria-valuetext', /: In not measured, Out not measured$/);
  await page.keyboard.press('Escape');
  await expect(readout(page, 'Network')).toHaveCount(0);
  await page.keyboard.press('Home');
  await page.keyboard.press('Tab');
  await expect(readout(page, 'Network')).toHaveCount(0);
});

test('a graph is read by touch, until something else is touched', async ({ browser }) => {
  const context = await browser.newContext({ viewport: { width: 390, height: 800 }, hasTouch: true, isMobile: true });
  const page = await context.newPage();
  await open(page);
  await graph(page, 'Memory').getByRole('slider').tap({ position: { x: 50, y: 60 } });
  await expect(readout(page, 'Memory')).toHaveText(/[\d.]+ GB/);
  await graph(page, 'Processor').getByRole('slider').tap({ position: { x: 200, y: 60 } });
  await expect(readout(page, 'Processor')).toBeVisible();
  await expect(readout(page, 'Memory')).toHaveCount(0);
  await page.getByRole('heading', { name: 'Server, last hour' }).tap();
  await expect(readout(page, 'Processor')).toHaveCount(0);
  await context.close();
});
