import { test, expect } from '@playwright/test';
import { shot, watch } from './helpers.js';

const graph = (page, title) => page.locator('figure').filter({ has: page.getByText(title, { exact: true }) });
const readout = (page, title) => graph(page, title).locator('.graph-readout');

async function open(page) {
  await page.goto('./#/dashboard');
  await expect(page.getByRole('slider', { name: 'Processor, value by value' })).toBeVisible();
  // The notices push the graphs down when they come.
  await expect(page.getByRole('region', { name: 'Suggestions' })).toBeVisible();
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
        [/^Disk: Backup from .* Now: [\d.]+ TB\. Average: [\d.]+ TB\. Highest: [\d.]+ TB\.$/, 1],
      ]) {
        const paths = page.getByRole('img', { name }).locator('path');
        await expect(paths).toHaveCount(lines);
        // Nothing is drawn across the time without measurements.
        for (const path of await paths.all()) expect((await path.getAttribute('d')).match(/M/g)).toHaveLength(2);
      }
      await expect(graph(page, 'Processor').locator('.graph-scale')).toHaveText('100 %50 %0 %');
      await expect(graph(page, 'Memory').locator('.graph-scale')).toHaveText('32 GB16 GB0 GB');
      await expect(graph(page, 'Disk: Data').locator('.graph-scale')).toHaveText('480 GB240 GB0 GB');
      await expect(graph(page, 'Disk: Backup').locator('.graph-scale')).toHaveText('1.8 TB0.9 TB0 TB');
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

test('a value and its time are read under the pointer, in the time zone of the browser', async ({ browser }) => {
  // Half an hour off every server's zone.
  const context = await browser.newContext({ timezoneId: 'Asia/Kolkata', locale: 'en-GB' });
  const page = await context.newPage();
  await open(page);
  const slider = graph(page, 'Processor').getByRole('slider');
  await slider.scrollIntoViewIfNeeded();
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
  await page.getByRole('heading', { name: 'Server', exact: true }).tap();
  await expect(readout(page, 'Processor')).toHaveCount(0);
  await context.close();
});

// The demo draws a new point every 10 seconds, halfway between two tens. Two answers
// 10 seconds apart may draw the same ones when asked for at that moment: start far from it.
const FAR = '2026-12-30T12:00:00Z';

// The demo answers after a short while, on the clock of the page.
async function refresh(page) {
  await page.clock.runFor(10_000);
  await page.clock.runFor(1000);
}

test('a refresh does not disturb a reading with the pointer', async ({ page }) => {
  await page.clock.install({ time: FAR });
  await open(page);
  await graph(page, 'Processor').getByRole('slider').scrollIntoViewIfNeeded();
  const box = await graph(page, 'Processor').getByRole('slider').boundingBox();
  await page.mouse.move(box.x + box.width / 4, box.y + 20);
  const cross = graph(page, 'Processor').locator('.graph-cross');
  const place = await cross.getAttribute('style');
  const [read, drawn] = [await readout(page, 'Processor').innerText(), await line(page)];
  await refresh(page);
  // The curve moved on under a pointer that did not move.
  await expect.poll(() => line(page)).not.toBe(drawn);
  expect(await cross.getAttribute('style')).toBe(place);
  await expect(readout(page, 'Processor')).toHaveText(/[\d.]+ %/);
  expect(await readout(page, 'Processor').innerText()).not.toBe(read);
});

test('a refresh does not disturb a reading with the keyboard', async ({ page }) => {
  await page.clock.install({ time: FAR });
  await open(page);
  const slider = page.getByRole('slider', { name: 'Processor, value by value' });
  await page.getByRole('radio', { name: '1 hour', exact: true }).focus();
  await page.keyboard.press('Tab');
  await expect(slider).toBeFocused();
  for (let i = 0; i < 5; i++) await page.keyboard.press('ArrowLeft');
  await expect(slider).toHaveAttribute('aria-valuenow', '354');
  const [read, drawn] = [await slider.getAttribute('aria-valuetext'), await line(page)];
  await refresh(page);
  // The moment chosen is followed: same time, same value, one point earlier.
  await expect.poll(() => line(page)).not.toBe(drawn);
  await expect(slider).toBeFocused();
  await expect(slider).toHaveAttribute('aria-valuenow', '353');
  await expect(slider).toHaveAttribute('aria-valuetext', read);
  await expect(readout(page, 'Processor')).toBeVisible();
  await page.keyboard.press('ArrowRight');
  await expect(slider).toHaveAttribute('aria-valuenow', '354');
});
