import { test, expect } from '@playwright/test';
import { call, shot, watch } from './helpers.js';

const log = (page, name) => page.getByRole('region', { name: `Log of ${name}`, exact: true });
const services = (page) => page.getByRole('navigation', { name: 'Services' });
const pick = (page, name) => services(page).getByRole('button', { name: new RegExp(`^${name}`) }).click();
const tab = (page, name) => page.getByRole('tab', { name, exact: true });
const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
const times = (region) => region.locator('.line time').evaluateAll((all) => all.map((t) => t.getAttribute('datetime')));

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`the live log of a whole stack, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.goto('./#/stacks/media');
      // Just before the file.
      await expect(services(page).getByRole('button').last()).toContainText('compose.yaml');
      await expect(services(page).getByRole('button').nth(-2)).toContainText('Logs · all services');
      await pick(page, 'Logs · all services');
      await expect(page).toHaveURL(/#\/stacks\/media\/logs$/);
      await expect(page.getByRole('heading', { name: 'Logs · all services' })).toBeVisible();
      const region = log(page, 'media, all services');
      await expect(page.getByText('Live', { exact: true })).toBeVisible();
      // Jellyfin and Jellyseerr, each with its name, by time.
      await expect(region.locator('.speaker', { hasText: /^jellyseerr$/ })).not.toHaveCount(0);
      await expect(region.locator('.line', { hasText: /jellyfin jellyfin: request \d+ answered/ })).not.toHaveCount(0);
      const all = await times(region);
      expect(all).toEqual([...all].sort());
      for (const name of await region.locator('.speaker').all().then((some) => some.slice(-5))) {
        expect((await name.boundingBox()).height).toBeLessThan(30); // on one line
      }
      await fits(page);
      await shot(page, `live-log-stack-${theme}`);
      expect(problems).toEqual([]);
    });

    test(`the live log of a service, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.goto('./#/stacks/media');
      await tab(page, 'Logs').click();
      await expect(page).toHaveURL(/#\/stacks\/media\/services\/jellyfin\/logs$/);
      await expect(log(page, 'jellyfin')).toContainText(/request 1 answered/);
      // It has one container: nothing to choose, and no name to say.
      await expect(page.getByRole('combobox', { name: 'Container' })).toHaveCount(0);
      await expect(log(page, 'jellyfin').locator('.speaker')).toHaveCount(0);
      await expect(page.getByRole('button', { name: 'Refresh' })).toHaveCount(0);
      await expect(page.getByText('Follow', { exact: true })).toHaveCount(0);
      await fits(page);
      await shot(page, `live-log-service-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

test('each view has its address, which a reload keeps and the browser goes back to', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 500 });
  await page.goto('./#/stacks/media/logs');
  await expect(log(page, 'media, all services')).toBeVisible();
  await page.reload();
  await expect(log(page, 'media, all services')).toBeVisible();

  // Changing view does not scroll the page.
  await services(page).getByRole('button', { name: /^jellyseerr/ }).scrollIntoViewIfNeeded();
  await page.evaluate(() => window.scrollBy(0, 40));
  const scrolled = await page.evaluate(() => window.scrollY);
  expect(scrolled).toBeGreaterThan(0);
  await pick(page, 'jellyseerr');
  await expect(page).toHaveURL(/#\/stacks\/media\/services\/jellyseerr\/logs$/);
  await expect(log(page, 'jellyseerr')).toBeVisible();
  expect(await page.evaluate(() => window.scrollY)).toBe(scrolled);
  await page.reload();
  await expect(log(page, 'jellyseerr')).toContainText(/request \d+ answered/);

  await tab(page, 'Metrics').click();
  await expect(page).toHaveURL(/#\/stacks\/media\/services\/jellyseerr\/metrics$/);
  await tab(page, 'Environment').click();
  await expect(page).toHaveURL(/#\/stacks\/media$/);
  await page.goBack();
  await expect(tab(page, 'Metrics')).toHaveAttribute('aria-selected', 'true');
  await page.goBack();
  await expect(log(page, 'jellyseerr')).toBeVisible();
  await page.goBack();
  await expect(log(page, 'media, all services')).toBeVisible();
  await pick(page, 'compose.yaml');
  await expect(page).toHaveURL(/#\/stacks\/media$/);
  await expect(page.getByRole('heading', { name: 'compose.yaml' })).toBeVisible();
});

// What is typed in a form stays while one looks at the logs, and goes back.
test('looking at the logs keeps what was not saved', async ({ page }) => {
  await page.goto('./#/stacks/media');
  await page.getByLabel('Image').fill('jellyfin/jellyfin:11');
  await tab(page, 'Logs').click();
  await expect(log(page, 'jellyfin')).toBeVisible();
  await page.goBack();
  await expect(page.getByLabel('Image')).toHaveValue('jellyfin/jellyfin:11');
});

test('a service without a container says so, and its log begins once it is deployed', async ({ page }) => {
  await page.goto('./#/stacks');
  await expect(page.getByRole('link', { name: 'media' }).first()).toBeVisible();
  await call(page, 'POST', '/api/stacks/media/down');
  await page.goto('./#/stacks/media/services/jellyseerr/logs');
  await expect(log(page, 'jellyseerr')).toHaveText('The service jellyseerr has no container: deploy the stack to create it. Its log then comes here.');
  await expect(page.locator('.service-panel').getByText('Stopped', { exact: true })).toBeVisible();
  await shot(page, 'live-log-absent');
  await call(page, 'POST', '/api/stacks/media/deploy');
  await expect(log(page, 'jellyseerr')).toContainText(/request \d+ answered/);
  await expect(page.locator('.service-panel').getByText('Live', { exact: true })).toBeVisible();
  // Never deployed.
  await page.goto('./#/stacks/home/logs');
  await expect(log(page, 'home, all services')).toContainText('This stack has no container');
});

test('a stack deleted meanwhile ends the view, in words', async ({ page }) => {
  // As call, which cannot find the file once the clock is the test's.
  const backend = page.waitForResponse(/\/assets\/backend-[^/]+\.js$/);
  await page.clock.install();
  await page.goto('./#/stacks/media/logs');
  await expect(log(page, 'media, all services')).toContainText(/request \d+ answered/);
  await page.evaluate(async (file) => (await import(file)).handle('DELETE', '/api/stacks/media'), (await backend).url());
  await page.clock.runFor(62_000);
  await expect(page.getByRole('alert').filter({ hasText: 'there is no stack with this name: it was deleted or renamed' })).toBeVisible();
  await expect(log(page, 'media, all services')).toContainText(/request \d+ answered/);
});
