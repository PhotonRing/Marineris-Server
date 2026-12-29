import { test, expect } from '@playwright/test';
import { shot, watch } from './helpers.js';

const graph = (page, title) => page.locator('figure').filter({ has: page.getByText(title, { exact: true }) });
const img = (page, name) => page.getByRole('img', { name });
const dialog = (page) => page.getByRole('dialog');
const metrics = (page, container) =>
  page.getByRole('row').filter({ has: page.getByRole('button', { name: container, exact: true }) }).getByRole('button', { name: 'Metrics', exact: true });

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`the metrics of a container outside the stacks, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.goto('./#/containers');
      await expect(page.getByRole('row')).toHaveCount(17);
      await expect(page.getByRole('button', { name: 'Metrics', exact: true })).toHaveCount(16);
      // The buttons of a container are on one line, in the page's width on a computer.
      const [first, last] = await Promise.all(['Restart', 'Metrics'].map((name) => page.getByRole('row', { name: /documents-database-1/ }).getByRole('button', { name, exact: true }).boundingBox()));
      expect(last.y).toBe(first.y);
      if (width === 1280) expect(last.x + last.width).toBeLessThan(width);
      await shot(page, `containers-${theme}`);
      await metrics(page, 'marineris').click();
      await expect(dialog(page).getByRole('heading', { name: 'Metrics · marineris' })).toBeVisible();
      await expect(img(page, /^Processor from .* Now: [\d.]+ %\. Average: [\d.]+ %\. Highest: [\d.]+ %\.$/)).toBeVisible();
      await expect(img(page, /^Memory from .* Limit: 512\.0 MB\.$/)).toBeVisible();
      await expect(img(page, /^Network from .* In: now [\d.]+ [KM]?B\/s/)).toBeVisible();
      await expect(dialog(page)).not.toContainText('added up');
      await expect(page).toHaveURL(/#\/containers\/marineris\/metrics$/);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      expect(await dialog(page).evaluate((d) => d.scrollWidth <= d.clientWidth)).toBe(true);
      await shot(page, `container-metrics-${theme}`);
      expect(problems).toEqual([]);
    });
  }

  test(`an address leads to the graphs of a service made outside Marineris, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/containers/photos-worker-2/metrics');
    await expect(dialog(page)).toContainText('The 2 containers of the service worker, in the Compose project photos, added up: photos-worker-1, photos-worker-2.');
    await expect(img(page, /^Memory from /)).toBeVisible();
    await shot(page, 'container-metrics-project');
    // The two ends of the axis stay side by side, dates included.
    await dialog(page).getByRole('radio', { name: '24 hours', exact: true }).check();
    const ends = graph(page, 'Memory').locator('.graph-times span');
    await expect(ends.first()).toContainText(/\d+, /);
    const [from, to] = await Promise.all([ends.first(), ends.last()].map((end) => end.boundingBox()));
    expect(to.y).toBe(from.y);
    expect(to.x).toBeGreaterThan(from.x + from.width);
    await page.goto('./#/containers/home-assistant/metrics');
    await expect(graph(page, 'Network')).toContainText("No figures of its own: it uses the server's network.");
    await expect(img(page, /^Processor from /)).toBeVisible();
    await shot(page, 'container-metrics-server-network');
    await graph(page, 'Network').getByRole('link', { name: "the server's graphs" }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Status dashboard' })).toBeVisible();
    expect(problems).toEqual([]);
  });
}

test('a container of a stack leads to the Metrics tab of its service', async ({ page }) => {
  await page.goto('./#/containers');
  await metrics(page, 'jellyseerr').click();
  await expect(page.getByRole('heading', { name: 'jellyseerr' })).toBeVisible();
  await expect(page.getByRole('tab', { name: 'Metrics', exact: true })).toHaveAttribute('aria-selected', 'true');
  await expect(img(page, /^Memory from /)).toBeVisible();
  await page.goBack();
  await expect(page.getByRole('heading', { level: 1, name: 'Containers' })).toBeVisible();
  // By its address too, which does not stay in the history.
  await page.goto('./#/containers/jellyfin/metrics');
  await expect(page.getByRole('heading', { name: 'jellyfin' })).toBeVisible();
  await expect(page).toHaveURL(/#\/stacks\/media\/services\/jellyfin\/metrics$/);
});

test('the graphs close with the page as it was', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 400 });
  await page.goto('./#/containers');
  await metrics(page, 'whoami').scrollIntoViewIfNeeded();
  const scrolled = await page.evaluate(() => window.scrollY);
  expect(scrolled).toBeGreaterThan(0);
  await metrics(page, 'whoami').click();
  // Stopped: nothing is made up.
  await expect(dialog(page).getByText('Nothing was measured during this time.')).toHaveCount(3);
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveCount(0);
  // The address follows just after: the browser tells later that a dialog closed.
  await expect(page).toHaveURL(/#\/containers$/);
  await expect(metrics(page, 'whoami')).toBeFocused();
  expect(await page.evaluate(() => window.scrollY)).toBe(scrolled);

  // The browser's own buttons open and close them.
  await page.goBack();
  await expect(dialog(page)).toBeVisible();
  await page.goBack();
  await expect(dialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/#\/containers$/);
  await metrics(page, 'marineris-caddy').click();
  await dialog(page).getByRole('button', { name: 'Close' }).click();
  await expect(dialog(page)).toHaveCount(0);
  await metrics(page, 'marineris-caddy').click();
  await expect(dialog(page)).toBeVisible();
});

test('the period is the one of the other graphs', async ({ page }) => {
  await page.goto('./#/dashboard');
  await page.getByRole('radio', { name: '7 days', exact: true }).check();
  await page.goto('./#/containers/marineris-crowdsec/metrics');
  await expect(dialog(page).getByRole('radio', { name: '7 days', exact: true })).toBeChecked();
  await expect(graph(page, 'Processor')).toContainText('Highest average');
});

test('the address of a container that is not there says so', async ({ page }) => {
  await page.goto('./#/containers/gone/metrics');
  await expect(dialog(page).getByRole('alert')).toContainText('there is no container with this name');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('row')).toHaveCount(17);
});
