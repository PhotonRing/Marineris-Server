// The services that use the most, on the Status dashboard, and the total of a stack.
import { test, expect } from '@playwright/test';
import { call, shot, watch } from './helpers.js';

const part = (page) => page.getByRole('region', { name: 'Services using the most' });
const lines = (page) => part(page).locator('tbody tr');
const total = (page) => page.getByRole('group', { name: 'What the stack uses now' });
const graph = (page, title) => page.locator('figure').filter({ has: page.getByText(title, { exact: true }) });
const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
const averages = async (page) => (await lines(page).locator('td:nth-child(2)').allTextContents()).map(parseFloat);
const falling = (values) => values.toSorted((a, b) => b - a);

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`the services using the most, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      // A film is on: what uses the most depends on the hour.
      await page.clock.install({ time: new Date(2026, 5, 20, 21, 30) });
      await page.goto('./#/dashboard');
      await expect(lines(page)).toHaveCount(5);
      await expect(lines(page).first()).toContainText(/jellyfin\s*media/);
      await expect(part(page)).toContainText('average over the last hour, while they ran');
      await expect(lines(page).first()).toContainText('%');
      expect(await averages(page)).toEqual(falling(await averages(page)));
      await fits(page);
      await shot(page, `most-used-processor-${theme}`);
      await part(page).getByRole('radio', { name: 'Memory' }).check();
      await expect(lines(page).first()).toContainText(/[MG]B/);
      expect(await averages(page)).toEqual(falling(await averages(page)));

      // Over the period of the graphs, with a service removed since.
      await page.getByRole('radio', { name: '7 days', exact: true }).check();
      await expect(part(page)).toContainText('average over the last 7 days');
      const gone = lines(page).filter({ hasText: 'plex' });
      await expect(gone).toContainText('(no longer there)');
      await expect(gone).toContainText('Not running');
      await expect(gone.locator('td').last()).not.toHaveAttribute('data-label');
      await expect(gone.getByRole('link')).toHaveCount(0);
      await fits(page);
      await shot(page, `most-used-memory-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

test('each service leads to its graphs, which say the same', async ({ page }) => {
  // Not at the beginning of a quarter of an hour: the highest average over 90 days
  // is that of a quarter, and the one under way has a single figure then, which moves.
  await page.clock.install({ time: new Date(2026, 5, 20, 21, 40) });
  await page.goto('./#/dashboard');
  // The figures of the last hour move every ten seconds.
  await page.getByRole('radio', { name: '90 days', exact: true }).check();
  await expect(part(page)).toContainText('Highest average');
  const jellyfin = lines(page).filter({ hasText: 'jellyfin' });
  const [average, highest] = await jellyfin.locator('td').allTextContents().then((cells) => cells.slice(1, 3));
  await jellyfin.getByRole('link').click();
  await expect(page.getByRole('heading', { name: 'jellyfin' })).toBeVisible();
  await expect(page.getByRole('tab', { name: 'Metrics', exact: true })).toHaveAttribute('aria-selected', 'true');
  await expect(graph(page, 'Processor')).toContainText(`Average ${average}`);
  await expect(graph(page, 'Processor')).toContainText(`Highest average ${highest}`);

  // A container without a stack, and a service made outside Marineris.
  for (const [name, dialog] of [['home-assistant', 'home-assistant'], ['worker', 'photos-worker-1']]) {
    await page.goto('./#/dashboard');
    await lines(page).getByRole('link', { name: `Metrics of ${name}` }).click();
    await expect(page.getByRole('dialog').getByRole('heading', { name: `Metrics · ${dialog}` })).toBeVisible();
  }
});

for (const width of [1280, 390]) {
  test(`the total of a stack is on its page, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/stacks/media');
    await expect(total(page)).toContainText(/Processor [\d.]+ %\s*Memory [\d.]+ [MG]B\s*Network in [\d.]+ [KM]B\/s, out [\d.]+ [KM]B\/s\s*$/);
    await fits(page);
    await shot(page, 'stack-total');
    // Its scanner uses the network of another of its services: counted once.
    await page.goto('./#/stacks/documents');
    await expect(total(page)).toContainText(/Network in [\d.]+ [KM]?B\/s, out [\d.]+ [KM]?B\/s\s*$/);
    expect(problems).toEqual([]);
  });
}

test('the total of a stack is that of its services', async ({ page }) => {
  await page.goto('./#/stacks');
  await expect(page.getByRole('heading', { level: 1, name: 'Stacks' })).toBeVisible();
  await call(page, 'POST', '/api/stacks/documents/services/scanner/restart'); // it does not run at first
  await page.goto('./#/stacks/documents');
  await expect(total(page)).toContainText('Processor');
  const { services } = await call(page, 'GET', '/api/measurements/services?period=1h');
  const own = services.filter((s) => s.stack === 'documents');
  expect(own.map((s) => s.name).sort()).toEqual(['database', 'paperless', 'scanner']);
  // A round of measurement may pass between the two answers.
  const memory = own.reduce((sum, s) => sum + s.memory.current, 0) / 1024 ** 2;
  const shown = parseFloat((await total(page).textContent()).match(/Memory ([\d.]+) MB/)[1]);
  expect(Math.abs(shown - memory)).toBeLessThan(memory / 50);
});

test('a stack that is stopped uses nothing', async ({ page }) => {
  await page.goto('./#/stacks');
  await expect(page.getByRole('heading', { level: 1, name: 'Stacks' })).toBeVisible();
  await call(page, 'POST', '/api/stacks/media/services/jellyfin/stop');
  await call(page, 'POST', '/api/stacks/media/services/jellyseerr/stop');
  await page.goto('./#/stacks/media');
  await expect(total(page)).toHaveText('No container was running at the last measurement.');
  // Never deployed.
  await page.goto('./#/stacks/home');
  await expect(page.getByRole('heading', { name: 'home', exact: true })).toBeVisible();
  await expect(total(page)).toHaveCount(0);
});
