// The Alerts of the demo as a visitor meets them: the bell, what it leads to, and
// what they agree with. The Status dashboard, the settings and the webhooks have
// their own files.
import { test, expect } from '@playwright/test';
import { shot, watch } from './helpers.js';

const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
const bell = (page, name = '4 open Alerts, 2 critical') => page.getByRole('link', { name, exact: true });
const open = (page) => page.getByRole('region', { name: 'Open Alerts' });
const about = (page, text) => open(page).getByRole('listitem').filter({ hasText: text });
const setTheme = (page, theme) => page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
// The background of the bell: by its colour, and by its icon.
const tint = (link) => link.evaluate((a) => getComputedStyle(a).backgroundColor);

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`the bell is on every page, and opens the Alerts by keyboard (${width} px, ${theme})`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await setTheme(page, theme);
      for (const [address, title] of [['./', 'Marineris'], ['./#/stacks', 'Stacks'], ['./#/account', 'Account'], ['./#/webhooks', 'Webhooks']]) {
        await page.goto(address);
        await expect(page.getByRole('heading', { name: title, exact: true }).first()).toBeVisible();
        await expect(bell(page)).toBeVisible();
        await expect(bell(page)).toHaveCount(1);
        await expect(bell(page)).toHaveText('4');
        if (title === 'Stacks') await expect(page.getByRole('row', { name: /documents/ })).toBeVisible();
        await fits(page);
        await shot(page, `bell-${title.toLowerCase()}-${theme}`);
      }

      // Reached with Tab alone.
      await page.evaluate(() => document.activeElement?.blur());
      const focused = () => bell(page).evaluate((a) => a === document.activeElement);
      for (let n = 0; n < 60 && !(await focused()); n++) await page.keyboard.press('Tab');
      await expect(bell(page)).toBeFocused();
      const critical = await tint(bell(page));
      await page.keyboard.press('Enter');
      await expect(page).toHaveURL(/#\/alerts$/);
      await expect(open(page).getByRole('listitem')).toHaveCount(5);
      await expect(bell(page)).toHaveAttribute('aria-current', 'page');
      await shot(page, `alerts-${theme}`);

      // Muting the critical ones takes its colour away.
      for (const one of ['scanner', 'frigate']) await about(page, one).getByRole('button', { name: /^Mute: / }).click();
      await expect(bell(page, '2 open Alerts')).toBeVisible();
      expect(await tint(bell(page, '2 open Alerts'))).not.toBe(critical);
      expect(problems).toEqual([]);
    });
  }
}

for (const width of [1280, 390]) {
  test(`an Alert leads to the page where one can act, and closes once it is repaired, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.clock.install({ time: new Date(2026, 5, 20, 15) });
    await page.goto('./#/alerts');
    const scanner = about(page, 'The service "scanner" of "documents" restarts in a loop. It last ended with exit code 1.');
    await expect(scanner).toContainText('Critical');
    await expect(scanner).toContainText('Opened 2 hours ago');
    for (const [text, title] of [['Override is suspended', 'Proxy & SSO'], ['The disk "Backup"', 'Status dashboard']]) {
      await about(page, text).getByRole('link', { name: 'open' }).click();
      await expect(page.getByRole('heading', { level: 1, name: title })).toBeVisible();
      await page.goBack();
    }
    await scanner.getByRole('link', { name: 'open' }).click();
    await expect(page.getByRole('heading', { name: 'documents', exact: true })).toBeVisible();

    // Its logs say why: the scanner has been turned on since, so that it starts.
    await page.getByRole('button', { name: /scanner/ }).first().click();
    await expect(page.getByText(/^Restarting \(1\) (\d+ seconds|About a minute) ago$/)).toBeVisible();
    await fits(page);
    await shot(page, 'looping-service');
    await page.getByRole('tab', { name: 'Logs', exact: true }).click();
    await expect(page.getByText('192.168.1.35 does not answer (is it turned on?), giving up').first()).toBeVisible();
    await shot(page, 'looping-service-logs');
    await page.getByRole('tab', { name: 'Overview', exact: true }).click();
    // It is not stopped: it can be, or restarted.
    const service = page.locator('.service-panel');
    await expect(service.getByText('starting', { exact: true })).toBeVisible();
    await expect(service.getByRole('button', { name: 'Stop', exact: true })).toBeEnabled();
    await expect(page.getByRole('button', { name: 'Start', exact: true })).toHaveCount(0);
    await service.getByRole('button', { name: 'Restart', exact: true }).click();
    await expect(page.getByText(/^Restarting \(1\) (\d+ seconds|About a minute) ago$/)).toHaveCount(0);
    await page.goto('./#/alerts');
    await expect(scanner).toBeVisible(); // it has to run for five minutes
    await page.clock.runFor(6 * 60_000);
    await expect(scanner).toHaveCount(0);
    await page.getByRole('navigation', { name: 'Alerts' }).getByRole('link', { name: 'History' }).click();
    await expect(page.locator('tbody tr').first()).toContainText(/Service restarting in a loop.*scanner of documents.*Critical.*Ended by itself/s);
    expect(problems).toEqual([]);
  });
}

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`the Alert of a service leads straight to its logs, by keyboard (${width} px, ${theme})`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await setTheme(page, theme);
      for (const [address, list] of [['dashboard', page.getByRole('region', { name: 'Alerts', exact: true })], ['alerts', open(page)]]) {
        await page.goto(`./#/${address}`);
        await expect(list.getByRole('listitem')).toHaveCount(5);
        // Only the Alerts about a service have it, and it says which one.
        await expect(list.getByRole('link', { name: /^Logs/ })).toHaveCount(2);
        await expect(list.getByRole('link', { name: 'Logs of frigate of cameras', exact: true })).toBeVisible();
        const logs = list.getByRole('link', { name: 'Logs of scanner of documents', exact: true });
        const [one, other] = [await logs.boundingBox(), await list.getByRole('listitem').filter({ hasText: '"scanner"' }).getByRole('link', { name: 'open' }).boundingBox()];
        expect(Math.abs(one.y - other.y)).toBeLessThan(2);
        await fits(page);
        await shot(page, `alert-logs-${address}-${theme}`);
        await logs.press('Enter');
        await expect(page).toHaveURL(/#\/stacks\/documents\/services\/scanner\/logs$/);
        await expect(page.getByRole('region', { name: 'Log of scanner', exact: true })).toBeVisible();
      }
      expect(problems).toEqual([]);
    });
  }
}

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`the history tells what came back to normal (${width} px, ${theme})`, async ({ page }) => {
      const problems = watch(page);
      await page.setViewportSize({ width, height: 900 });
      await setTheme(page, theme);
      await page.clock.install({ time: new Date(2026, 5, 20, 15) });
      await page.goto('./#/alerts/history');
      const rows = page.getByRole('region', { name: 'Alert history' }).locator('tbody tr');
      await expect(rows).toHaveCount(7);
      await expect(rows.nth(0)).toContainText(/plex of media.*Muted by admin/s);
      await expect(rows.nth(1)).toContainText(/CrowdSec.*Critical/s);
      await expect(rows.nth(4)).toContainText('*.mars.example, mars.example');
      await fits(page);
      await shot(page, `history-${theme}`);

      // The certificate was renewed the day its Alert closed, and its host is fine now.
      await rows.nth(4).getByRole('link').click();
      await expect(page.getByRole('heading', { level: 1, name: 'Domains & certificates' })).toBeVisible();
      const host = page.getByRole('row').filter({ hasText: 'auth.mars.example' });
      await expect(host).toContainText('valid');
      await expect(host).toContainText('(63 days)');
      await expect(page.getByText('renewal late')).toHaveCount(0);
      await fits(page);
      await shot(page, `certificates-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

for (const width of [1280, 390]) {
  test(`a container that restarts in a loop is stopped from the list, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/stacks');
    await expect(page.getByRole('link', { name: '2 Alerts, critical', exact: true })).toBeVisible();
    await page.goto('./#/containers');
    const row = page.getByRole('row').filter({ hasText: 'documents-scanner-1' });
    await expect(row).toContainText('restarting');
    await expect(row.getByRole('button', { name: 'Restart', exact: true })).toBeVisible();
    await expect(row.getByRole('button', { name: 'Start', exact: true })).toHaveCount(0);
    await shot(page, 'looping-container');
    await row.getByRole('button', { name: 'Stop', exact: true }).click();
    await expect(row).toContainText('exited');
    await expect(row.getByRole('button', { name: 'Start', exact: true })).toBeVisible();
    await page.goto('./#/stacks');
    await expect(page.getByRole('link', { name: '1 Alert', exact: true })).toBeVisible();
    expect(problems).toEqual([]);
  });
}

test('the disk is as full on its graph as in its Alert', async ({ page }) => {
  await page.clock.install({ time: new Date(2026, 5, 20, 15) });
  await page.goto('./#/dashboard');
  await page.getByRole('radio', { name: '7 days', exact: true }).check();
  await expect(page.getByText('The disk "Backup" is 91 % full.')).toBeVisible();
  const graph = page.locator('figure').filter({ has: page.getByText('Disk: Backup', { exact: true }) });
  // 91 % of 1863 GB, which is the top of the graph.
  await expect(graph.locator('.graph-now')).toHaveText('1.7 TB');
  await expect(graph.locator('.graph-scale span').first()).toHaveText('1.8 TB');
});
