import { test, expect } from '@playwright/test';
import { shot, update, watch } from './helpers.js';

// What the sample server has to show of the live logs.
const region = (page) => page.getByRole('region', { name: /^Log of/ });
const state = (page, word) => page.getByRole('status').getByText(word, { exact: true });
const speakers = (page) => region(page).locator('.speaker').evaluateAll((all) => [...new Set(all.map((one) => one.textContent))].sort());
const open = async (page, address, { width = 1280, theme = 'dark' } = {}) => {
  await page.setViewportSize({ width, height: 900 });
  await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
  await page.goto(`./#/${address}`);
  await expect(region(page)).toBeVisible();
};

for (const width of [1280, 390]) {
  for (const theme of ['dark', 'light']) {
    const looks = { width, theme };
    const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

    test(`a service with two containers shows all or one, and says what it skips, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await open(page, 'stacks/devices/services/probe/logs', looks);
      await expect.poll(() => speakers(page)).toEqual(['probe-1', 'probe-2']);
      await expect(region(page).getByText('182 lines skipped.').first()).toBeAttached({ timeout: 20_000 });
      await region(page).getByText('182 lines skipped.').first().scrollIntoViewIfNeeded();
      await fits(page);
      await shot(page, `believable-all-${theme}`);
      // By keyboard.
      await page.getByRole('combobox', { name: 'Container' }).focus();
      await page.keyboard.press('ArrowDown');
      await expect(region(page).locator('.line')).not.toHaveCount(0);
      await expect(region(page).locator('.speaker')).toHaveCount(0);
      await expect(region(page)).not.toContainText('192.168.1.200:');
      await fits(page);
      await shot(page, `believable-one-${theme}`);
      expect(problems).toEqual([]);
    });

    test(`a stack with a service in a loop, and a log that cannot be read, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await open(page, 'stacks/documents/logs', looks);
      await expect(region(page)).toContainText('The log of documents-database-1 cannot be read');
      await expect(region(page)).toContainText('documents-scanner-1 stopped, with exit code 1.');
      await expect(state(page, 'Live')).toBeVisible();
      await expect(region(page)).toContainText(/documents-scanner-1 started\..*does not answer.*documents-scanner-1 stopped, with exit code 1\./s, { timeout: 55_000 });
      await fits(page);
      await shot(page, `believable-loop-${theme}`);
      expect(problems).toEqual([]);
    });

    test(`the log of a container that cannot be read, ${theme}, at ${width} px`, async ({ page }) => {
      const problems = watch(page);
      await open(page, 'containers/documents-database-1/logs', looks);
      await expect(state(page, 'Not readable')).toBeVisible();
      await expect(page.getByRole('button', { name: /^Download/ })).toHaveCount(0);
      await expect(page.getByRole('searchbox', { name: 'Filter the lines' })).toHaveCount(0);
      await fits(page);
      await shot(page, `believable-unreadable-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

test('each log of the sample server opens, live or stopped', async ({ page }) => {
  const problems = watch(page);
  for (const name of ['marineris', 'marineris-caddy', 'marineris-authelia', 'marineris-crowdsec', 'marineris-socket-proxy', 'uptime-kuma', 'backup-restic-1', 'documents-paperless-1', 'photos-worker-2']) {
    await open(page, `containers/${name}/logs`);
    await expect(region(page).locator('.line')).not.toHaveCount(0);
    await expect(state(page, 'Live')).toBeVisible();
    await shot(page, `believable-${name}`);
  }
  expect(problems).toEqual([]);
});

test('restarting and stopping a service show in its log, by keyboard', async ({ page }) => {
  await open(page, 'stacks/media/services/jellyfin/logs');
  const service = page.locator('.service-panel');
  await service.getByRole('button', { name: 'Restart', exact: true }).press('Enter');
  await expect(region(page)).toContainText(/SIGTERM.*exit code 0.*jellyfin started\..*Startup complete/s, { timeout: 15_000 });
  await expect(state(page, 'Live')).toBeVisible();
  await service.getByRole('button', { name: 'Stop', exact: true }).press('Enter');
  await expect(state(page, 'Stopped')).toBeVisible();
  await shot(page, 'believable-stopped');
});

test('an Update that fails says why in the log', async ({ page }) => {
  await open(page, 'stacks/documents/services/paperless/logs');
  await update(page, 'Update paperless');
  await expect(region(page)).toContainText(/The migrations failed.*is a new container.*No migrations to apply/s, { timeout: 30_000 });
  await shot(page, 'believable-update-failed');
});
