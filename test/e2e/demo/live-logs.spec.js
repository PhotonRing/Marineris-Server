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
      const newest = () => log(page, 'home-assistant').locator('.line time').last().getAttribute('datetime');
      const before = await newest();
      // New lines come by themselves.
      await expect.poll(newest, { timeout: 10_000 }).not.toBe(before);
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
  await expect(region.locator('.line')).not.toHaveCount(0);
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

// jellyseerr writes 8 lines a second, and has written 7,000.
const open = async (page, { width = 1280 } = {}) => {
  await page.setViewportSize({ width, height: 900 });
  await page.goto('./#/containers/jellyseerr/logs');
  await expect(log(page, 'jellyseerr').locator('.line')).not.toHaveCount(0);
  return log(page, 'jellyseerr');
};
const button = (page, name) => dialog(page).getByRole('button', { name });
const fromEnd = (region) => region.evaluate((r) => Math.round(r.scrollHeight - r.scrollTop - r.clientHeight));
const requests = (region) => region.locator('.line').evaluateAll((all) => all.map((one) => Number(/Film (\d+),/.exec(one.textContent)[1])));
const follow = (numbers) => numbers.every((n, i) => !i || n === numbers[i - 1] + 1);
// The first line in sight, or the one that is given, and where it is.
const inSight = (region, text) => region.evaluate((r, text) => {
  const top = r.getBoundingClientRect().top;
  const line = [...r.querySelectorAll('.line')].find((one) => (text ? one.textContent === text : one.getBoundingClientRect().top >= top));
  return [line.textContent, Math.round(line.getBoundingClientRect().top - top)];
}, text);

test('scrolling up keeps the place while lines arrive, and a button goes back to the end', async ({ page }) => {
  const problems = watch(page);
  const region = await open(page);
  await expect(button(page, /new lines?$/)).toHaveCount(0);
  await region.hover();
  await page.mouse.wheel(0, -1500);
  await expect(button(page, /^\d+ new lines?$/)).toBeVisible();
  const place = await inSight(region);
  const top = await region.evaluate((r) => r.scrollTop);
  await expect(button(page, /^[2-9]\d new lines$/)).toBeVisible();
  expect(await inSight(region)).toEqual(place);
  expect(await region.evaluate((r) => r.scrollTop)).toBe(top);
  await expect(dialog(page).getByText('Live', { exact: true })).toBeVisible();
  // By keyboard: the button leaves, and the log has the focus.
  await button(page, /new lines$/).focus();
  await page.keyboard.press('Enter');
  await expect(button(page, /new lines?$/)).toHaveCount(0);
  await expect(region).toBeFocused();
  await expect.poll(() => fromEnd(region)).toBeLessThan(8);
  expect(follow(await requests(region))).toBe(true);
  // The End key does the same, and so does scrolling down.
  await page.keyboard.press('Home');
  await expect(button(page, /new lines?$/)).toBeVisible();
  await page.keyboard.press('End');
  await expect(button(page, /new lines?$/)).toHaveCount(0);
  await region.hover();
  await page.mouse.wheel(0, -300);
  await expect(button(page, /new lines?$/)).toBeVisible();
  await expect(async () => {
    await page.mouse.wheel(0, 400);
    await expect(button(page, /new lines?$/)).toHaveCount(0, { timeout: 200 });
  }).toPass();
  expect(problems).toEqual([]);
});

test('Pause freezes the log, and resuming takes up with what came', async ({ page }) => {
  const region = await open(page);
  await button(page, 'Pause').focus();
  await page.keyboard.press('Enter');
  await expect(dialog(page).getByText('Paused', { exact: true })).toBeVisible();
  await expect(button(page, 'Resume')).toBeFocused();
  const before = await requests(region);
  await expect(button(page, /^\d\d new lines$/)).toBeVisible();
  expect(await requests(region)).toEqual(before);
  await page.keyboard.press('Enter');
  await expect(dialog(page).getByText('Live', { exact: true })).toBeVisible();
  await expect(button(page, /new lines?$/)).toHaveCount(0);
  await expect.poll(async () => (await requests(region)).at(-1)).toBeGreaterThan(before.at(-1) + 10);
  expect(follow(await requests(region))).toBe(true);
  await expect.poll(() => fromEnd(region)).toBeLessThan(8);
});

test('earlier lines come above without moving what is read, up to 5,000', async ({ page }) => {
  const problems = watch(page);
  const region = await open(page);
  // At the end of the log, the keyboard does not jump up to the button.
  await region.focus();
  await page.keyboard.press('Tab');
  await expect(button(page, 'Load earlier lines')).not.toBeFocused();
  await region.focus();
  await page.keyboard.press('Home');
  await expect(button(page, /new lines?$/)).toBeVisible();
  for (const lines of [2000, 5000]) {
    await expect.poll(() => region.evaluate((r) => r.scrollTop)).toBe(0);
    const place = await inSight(region);
    const first = (await requests(region))[0];
    await region.focus();
    await page.keyboard.press('Tab');
    await expect(button(page, 'Load earlier lines')).toBeFocused();
    await page.keyboard.press('Enter');
    await expect.poll(async () => (await requests(region)).length).toBeGreaterThanOrEqual(lines - 50);
    expect(Math.abs((await inSight(region, place[0]))[1] - place[1])).toBeLessThanOrEqual(1);
    const now = await requests(region);
    expect(now[0]).toBeLessThan(first);
    expect(follow(now)).toBe(true);
    await region.focus();
    await page.keyboard.press('Home');
  }
  await expect(button(page, 'Load earlier lines')).toHaveCount(0);
  await expect(region).toContainText('5,000 lines at most are shown here.');
  await expect.poll(() => region.locator('.line').count()).toBe(5000);
  // Higher up they stay, and the new ones are counted; at the end, the oldest leave.
  const [oldest] = await requests(region);
  await page.waitForTimeout(1000);
  expect((await requests(region))[0]).toBe(oldest);
  await button(page, /new lines$/).click();
  await expect(region.locator('.line')).toHaveCount(5000);
  const last = await requests(region);
  expect(last[0]).toBeGreaterThan(oldest);
  expect(follow(last)).toBe(true);
  expect(problems).toEqual([]);
});

test('a long Pause leaves a hole that is said, across several turns', async ({ page }) => {
  await page.clock.install();
  const region = await open(page);
  await button(page, 'Pause').click();
  const before = await requests(region);
  // Eleven minutes: over 5,000 lines, and eleven turns.
  await page.clock.runFor(11 * 60_000);
  await expect(button(page, /^5,\d{3} new lines$/)).toBeVisible();
  expect(await requests(region)).toEqual(before);
  await button(page, 'Resume').click();
  await expect(region.getByText(/^[\d,]+ lines skipped\.$/)).toHaveCount(1);
  const [hole] = /[\d,]+/.exec(await region.getByText(/lines skipped\.$/).textContent());
  const after = await requests(region);
  const at = after.findIndex((n, i) => i && n !== after[i - 1] + 1);
  expect(after[at] - after[at - 1] - 1).toBe(Number(hole.replace(',', '')));
  expect(follow(after.slice(at))).toBe(true);
  expect(after.length).toBeLessThanOrEqual(5000);
});

test('a log that begins on screen has nothing earlier to load', async ({ page }) => {
  await page.goto('./#/containers/whoami/logs');
  await expect(log(page, 'whoami')).toContainText('Starting up on port 80');
  await expect(button(page, 'Load earlier lines')).toHaveCount(0);
});

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`reading in peace, ${theme}, at ${width} px`, async ({ page }) => {
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      const region = await open(page, { width });
      await region.focus();
      await page.keyboard.press('Home');
      await expect(button(page, /^\d\d new lines$/)).toBeVisible();
      await shot(page, `live-log-earlier-${theme}`);
      await button(page, 'Pause').click();
      await expect(dialog(page).getByText('Paused', { exact: true })).toBeVisible();
      expect(await dialog(page).evaluate((d) => d.scrollWidth <= d.clientWidth)).toBe(true);
      await shot(page, `live-log-paused-${theme}`);
    });
  }
}

test('a hidden tab reads nothing, and catches up when it is shown', async ({ page }) => {
  const region = await open(page);
  const show = (shown) => page.evaluate((hidden) => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
    document.dispatchEvent(new Event('visibilitychange'));
    return new Date().toISOString();
  }, !shown);
  const hidden = await show(false);
  // What was received before may show a little later: up to 2 s on a slow page (lib/paced.js).
  await page.waitForTimeout(2500);
  const before = await requests(region);
  const last = await region.locator('.line time').last().getAttribute('datetime');
  expect(new Date(last).getTime()).toBeLessThanOrEqual(new Date(hidden).getTime());
  await page.waitForTimeout(2000); // sixteen lines are written
  expect(await requests(region)).toEqual(before);
  await show(true);
  await expect.poll(async () => (await requests(region)).at(-1)).toBeGreaterThan(before.at(-1) + 20);
  const after = await requests(region);
  expect(after[0]).toBe(before[0]);
  expect(follow(after)).toBe(true);
  await expect(dialog(page).getByText('Live', { exact: true })).toBeVisible();
});
