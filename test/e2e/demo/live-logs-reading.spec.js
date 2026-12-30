import { test, expect } from '@playwright/test';
import { shot, watch } from './helpers.js';

// jellyseerr writes 8 lines a second and has written 7,000; one in ten is an error, on
// its error output and in colour.
const region = (page) => page.getByRole('region', { name: /^Log of/ });
const lines = (page) => region(page).locator('.line');
const filter = (page) => page.getByRole('searchbox', { name: 'Filter the lines' });
const box = (page, name) => page.getByRole('checkbox', { name, exact: true });
const button = (page, name) => page.getByRole('button', { name });
const count = (page) => page.locator('.match', { hasText: /^[\d,]+ of [\d,]+ lines$/ });
const fromEnd = (page) => region(page).evaluate((r) => Math.round(r.scrollHeight - r.scrollTop - r.clientHeight));
// The first line in sight, or the one that is given, and where it is.
const inSight = (page, text) => region(page).evaluate((r, text) => {
  const top = r.getBoundingClientRect().top;
  const line = [...r.querySelectorAll('.line')].find((one) => (text ? one.textContent === text : one.getBoundingClientRect().bottom > top));
  return [line.textContent, Math.round(line.getBoundingClientRect().top - top)];
}, text);
const open = async (page, address = 'containers/jellyseerr/logs', width = 1280) => {
  await page.setViewportSize({ width, height: 900 });
  await page.goto(`./#/${address}`);
  await expect(lines(page)).not.toHaveCount(0);
};

test('the filter keeps the lines that match, new ones too', async ({ page }) => {
  const problems = watch(page);
  await open(page);
  await expect(count(page)).toHaveCount(0);
  await filter(page).fill('error');
  await expect(count(page)).toHaveText(/^\d\d of \d{3} lines$/);
  const all = await lines(page).allTextContents();
  expect(all.length).toBeLessThan(100);
  expect(all.every((text) => text.includes('[error]'))).toBe(true);
  await expect.poll(() => fromEnd(page)).toBeLessThan(8);
  // One that matches comes within two seconds or so.
  await expect.poll(() => lines(page).count()).toBeGreaterThan(all.length + 1);
  await expect.poll(() => fromEnd(page)).toBeLessThan(8);
  // Escape empties it, without closing the window.
  await filter(page).press('Escape');
  await expect(filter(page)).toHaveValue('');
  await expect(page.getByRole('dialog')).toBeVisible();
  await expect.poll(() => lines(page).count()).toBeGreaterThan(500);
  await filter(page).press('Escape');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  expect(problems).toEqual([]);
});

test('a filter that nothing matches says so, and earlier lines can still be asked for by keyboard', async ({ page }) => {
  await open(page);
  await filter(page).fill('no line has this');
  await expect(region(page)).toContainText('No line has this text.');
  await expect(count(page)).toHaveText(/^0 of \d{3} lines$/);
  await region(page).focus();
  await page.keyboard.press('Tab');
  await expect(button(page, 'Load earlier lines')).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(count(page)).toHaveText(/^0 of 2,\d{3} lines$/);
  await filter(page).fill('');
  await expect.poll(() => lines(page).count()).toBeGreaterThan(2000);
});

test('markers stay whatever the filter', async ({ page }) => {
  await open(page, 'containers/whoami/logs');
  await filter(page).fill('STARTING');
  await expect(lines(page)).toHaveCount(1);
  await expect(region(page)).toContainText('whoami stopped, with exit code 0.');
});

test('in the view of a stack, the filter also looks at the name of the service', async ({ page }) => {
  await open(page, 'stacks/media/logs');
  await expect(region(page).locator('.speaker', { hasText: /^jellyseerr$/ })).not.toHaveCount(0);
  await filter(page).fill('JELLYSEERR');
  await expect(region(page).locator('.speaker', { hasText: /^jellyfin$/ })).toHaveCount(0);
  await expect(region(page).locator('.speaker', { hasText: /^jellyseerr$/ })).not.toHaveCount(0);
});

test('with a filter, the new lines are all counted, and those that match apart', async ({ page }) => {
  await open(page);
  await filter(page).fill('error');
  await button(page, 'Pause').click();
  const before = await lines(page).count();
  await expect(button(page, /^[2-9] of [2-9]\d new lines$/)).toBeVisible();
  expect(await lines(page).count()).toBe(before);
  await button(page, 'Resume').click();
  await expect(button(page, /new lines?/)).toHaveCount(0);
  await expect.poll(() => lines(page).count()).toBeGreaterThan(before + 1);
});

test('filtering, wrapping and hiding the time keep the line being read', async ({ page }) => {
  await open(page, undefined, 390);
  await region(page).hover();
  await page.mouse.wheel(0, -9000);
  await expect(button(page, /new lines?$/)).toBeVisible();
  for (const name of ['Wrap', 'Time', 'Wrap', 'Time']) {
    const [text, top] = await inSight(page);
    await box(page, name).click();
    await expect.poll(async () => Math.abs((await inSight(page, text))[1] - top)).toBeLessThanOrEqual(1);
  }
  await filter(page).fill('error');
  const [found, top] = await inSight(page);
  expect(found).toContain('[error]');
  await filter(page).fill('');
  expect(Math.abs((await inSight(page, found))[1] - top)).toBeLessThanOrEqual(1);
});

test('time and wrap are remembered, and used by keyboard', async ({ page }) => {
  await open(page, undefined, 390);
  const time = lines(page).last().locator('time');
  await expect(time).toBeVisible();
  // The time of this browser, and the date when hovering.
  const shown = await time.evaluate((t) => [t.textContent, new Date(t.getAttribute('datetime')).toTimeString().slice(0, 8), t.title, String(new Date().getFullYear())]);
  expect(shown[0]).toBe(shown[1]);
  expect(shown[2]).toContain(shown[3]);
  const wide = () => region(page).evaluate((r) => r.scrollWidth > r.clientWidth);
  expect(await wide()).toBe(false);
  await filter(page).focus();
  await page.keyboard.press('Tab');
  await expect(box(page, 'Time')).toBeFocused();
  await page.keyboard.press('Space');
  await page.keyboard.press('Tab');
  await expect(box(page, 'Wrap')).toBeFocused();
  await page.keyboard.press('Space');
  await expect(time).toBeHidden();
  expect(await wide()).toBe(true);
  await expect.poll(() => fromEnd(page)).toBeLessThan(8);
  await page.reload();
  await expect(lines(page)).not.toHaveCount(0);
  await expect(box(page, 'Time')).not.toBeChecked();
  await expect(box(page, 'Wrap')).not.toBeChecked();
  await expect(lines(page).last().locator('time')).toBeHidden();
  expect(await wide()).toBe(true);
});

test('the times are those of the time zone of the browser', async ({ browser }) => {
  const seen = [];
  for (const timezoneId of ['Asia/Kolkata', 'UTC']) {
    const context = await browser.newContext({ timezoneId, baseURL: test.info().project.use.baseURL });
    const page = await context.newPage();
    await open(page, 'containers/home-assistant/logs');
    seen.push(await lines(page).first().locator('time').evaluate((t) => [t.textContent, t.getAttribute('datetime').slice(11, 19)]));
    await context.close();
  }
  expect(seen[1][0]).toBe(seen[1][1]);
  expect(seen[0][0]).not.toBe(seen[0][1]);
  expect(seen[0][0].slice(6)).toBe(seen[0][1].slice(6));
});

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`the reading tools, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await open(page, undefined, width);
      const failed = lines(page).filter({ hasText: '[error]' }).last();
      await expect(failed.locator('.sign')).toBeVisible();
      await expect(failed).toContainText('error output:');
      await expect(failed.locator('.ansi-red.bold')).toHaveText('error');
      await expect(lines(page).filter({ hasNotText: '[error]' }).locator('.sign')).toHaveCount(0);
      const fits = async () => {
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
        expect(await page.getByRole('dialog').evaluate((d) => d.scrollWidth <= d.clientWidth)).toBe(true);
      };
      await fits();
      await shot(page, `reading-${theme}`);
      await box(page, 'Wrap').click();
      await box(page, 'Time').click();
      await filter(page).fill('error');
      await button(page, 'Pause').click();
      await expect(button(page, /^\d of \d\d new lines$/)).toBeVisible();
      await fits();
      await shot(page, `reading-filter-${theme}`);
      await open(page, 'stacks/media/logs', width);
      await filter(page).fill('now available');
      await expect(count(page)).toBeVisible();
      await shot(page, `reading-stack-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}
