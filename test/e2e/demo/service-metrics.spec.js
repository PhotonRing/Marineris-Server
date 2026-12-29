import { test, expect } from '@playwright/test';
import { confirmIdentity, shot, watch } from './helpers.js';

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
      await expect(img(page, /^Network from .* In: now [\d.]+ [KM]B\/s.* Out: now [\d.]+ [KM]B\/s/)).toBeVisible();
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
  await expect(page.getByText('Nothing was measured during this time.')).toHaveCount(3);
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

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    test(`a service that uses another's network says so, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.goto('./#/stacks/documents/services/scanner/metrics');
      await expect(page.getByRole('heading', { name: 'scanner' })).toBeVisible();
      await page.getByRole('radio', { name: '24 hours', exact: true }).check(); // it no longer runs
      await expect(graph(page, 'Network')).toContainText('No figures of its own: it uses the network of paperless.');
      await expect(graph(page, 'Network').getByRole('img')).toHaveCount(0);
      await expect(img(page, /^Processor from /)).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      await shot(page, `service-network-elsewhere-${theme}`);
      await graph(page, 'Network').getByRole('button', { name: 'paperless', exact: true }).press('Enter');
      await expect(page.getByRole('heading', { name: 'paperless' })).toBeVisible();
      await expect(page.getByRole('tab', { name: 'Metrics', exact: true })).toBeFocused();
      await expect(img(page, /^Network from /)).toBeVisible();
      expect(problems).toEqual([]);
    });
  }
}

test('each service without a network of its own leads to where its traffic is', async ({ page }) => {
  await page.goto('./#/stacks');
  await page.getByRole('button', { name: 'New stack' }).click();
  await page.getByLabel('Name', { exact: true }).fill('borrowers');
  await page.getByLabel('compose.yaml').fill(`services:
  on-the-server:
    image: a:1
    network_mode: host
  closed:
    image: a:1
    network_mode: none
  through-jellyfin:
    image: a:1
    network_mode: container:jellyfin
  through-whoami:
    image: a:1
    network_mode: container:whoami
  through-nothing:
    image: a:1
    network_mode: container:gone
`);
  await page.getByRole('button', { name: 'Save & deploy' }).click();
  await page.getByRole('button', { name: 'Accept and deploy' }).click();
  await confirmIdentity(page);
  await expect(page.getByText('unsafe, accepted')).toBeVisible();
  // No zero for what is counted elsewhere.
  const total = page.getByRole('group', { name: 'What the stack uses now' });
  await expect(total).toContainText('Network no figures of its own');
  await expect(total).toContainText('Without the traffic of on-the-server, through-jellyfin, through-nothing, through-whoami: no network of their own');
  await shot(page, 'stack-total-elsewhere');
  const at = async (service, sentence) => {
    await page.goto(`./#/stacks/borrowers/services/${service}/metrics`);
    await expect(graph(page, 'Network')).toContainText(sentence);
  };
  await at('closed', 'It has no network.');
  await at('through-nothing', 'the network of a container that is no longer there.');
  await at('through-whoami', 'the network of the container whoami.');
  await graph(page, 'Network').getByRole('link', { name: 'whoami' }).click();
  await expect(page.getByRole('dialog').getByRole('heading', { name: 'Metrics · whoami' })).toBeVisible();
  await at('on-the-server', "it uses the server's network.");
  await graph(page, 'Network').getByRole('link', { name: "the server's graphs" }).click();
  await expect(graph(page, 'Network')).toBeVisible();
  await expect(page.getByRole('heading', { level: 1, name: 'Status dashboard' })).toBeVisible();
  await at('through-jellyfin', 'the network of jellyfin, in the stack media.');
  await graph(page, 'Network').getByRole('link', { name: 'jellyfin' }).click();
  await expect(page.getByRole('heading', { name: 'jellyfin' })).toBeVisible();
  await expect(img(page, /^Network from /)).toBeVisible();
});
