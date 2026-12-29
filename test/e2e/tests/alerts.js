import { expect } from '@playwright/test';
import { shots } from './crowdsec-health.js';

const ago = (minutes) => new Date(Date.now() - minutes * 60000).toISOString();
// The open Alerts, from answers made up here: the disks of this computer are what they are.
export async function openAlertsOnThePage(page) {
  // Made now: the ages would grow with the tests that run before this one.
  const films = { id: 'b', level: 'warning', message: 'The disk "films" is 91 % full.', link: '/dashboard', opened_at: ago(3 * 1440) };
  const data = { id: 'a', level: 'critical', message: "The disk of Marineris's data is 96 % full.", link: '/storage', opened_at: ago(20) };
  let alerts = [data, films];
  const overview = await (await page.request.get('/api/overview')).json();
  await page.route('**/api/alerts', (r) => r.fulfill({ json: { alerts } }));
  await page.route('**/api/overview', (r) => r.fulfill({ json: { ...overview, alerts } }));

  await page.clock.install();
  await page.goto('/dashboard');
  const onDashboard = page.getByRole('region', { name: 'Alerts' }).getByRole('listitem');
  await expect(onDashboard).toHaveText([/Critical.*data is 96 % full\. *open.*Opened 20 minutes ago/s, /Warning.*"films" is 91 % full\..*Opened 3 days ago/s]);
  // It is already there.
  await expect(onDashboard.nth(1).getByRole('link')).toHaveCount(0);
  await shots(page, 'dashboard-alerts');

  await page.getByRole('link', { name: 'Alerts', exact: true }).click();
  const open = page.getByRole('region', { name: 'Open Alerts' });
  const lines = open.getByRole('listitem');
  await expect(lines).toHaveText([/Critical.*data is 96 % full/s, /Warning.*"films" is 91 % full/s]);
  for (const theme of ['one', 'other']) {
    await shots(page, `alerts-${theme}`);
    await page.getByRole('button', { name: 'Toggle theme' }).click();
  }
  const size = page.viewportSize();
  await page.setViewportSize({ width: 390, height: 900 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
  await page.setViewportSize(size);
  await lines.nth(1).getByRole('link', { name: 'open' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Status dashboard' })).toBeVisible();
  await page.goto('/alerts');
  await lines.nth(0).getByRole('link', { name: 'open' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Volumes & networks' })).toBeVisible();

  // Every minute, by itself.
  await page.goto('/alerts');
  await expect(lines).toHaveCount(2);
  alerts = [];
  await page.clock.runFor(61_000);
  await expect(open).toHaveText('No Alert is open');
  await shots(page, 'alerts-none');
  await page.unrouteAll();
}
