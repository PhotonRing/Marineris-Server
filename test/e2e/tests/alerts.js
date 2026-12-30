import { expect } from '@playwright/test';
import { shots } from './crowdsec-health.js';

const ago = (minutes) => new Date(Date.now() - minutes * 60000).toISOString();
// The open Alerts, from answers made up here: the disks of this computer are what they are.
export async function openAlertsOnThePage(page) {
  // Made now: the ages would grow with the tests that run before this one.
  const films = { id: 'b', level: 'warning', message: 'The disk "films" is 91 % full.', link: '/dashboard', opened_at: ago(3 * 1440) };
  const data = { id: 'a', level: 'critical', message: "The disk of Marineris's data is 96 % full.", link: '/storage', opened_at: ago(20) };
  const job = { id: 'c', level: 'critical', message: 'The container "job" stopped by itself, with exit code 3.', link: '/containers', logs: '/containers/job/logs', opened_at: ago(5) };
  let alerts = [data, films, job];
  const overview = await (await page.request.get('/api/overview')).json();
  await page.route('**/api/alerts', (r) => r.fulfill({ json: { alerts } }));
  await page.route('**/api/overview', (r) => r.fulfill({ json: { ...overview, alerts } }));

  await page.clock.install();
  await page.goto('/dashboard');
  const onDashboard = page.getByRole('region', { name: 'Alerts' }).getByRole('listitem');
  await expect(onDashboard).toHaveText([/Critical.*data is 96 % full\. *open.*Opened 20 minutes ago/s, /Warning.*"films" is 91 % full\..*Opened 3 days ago/s, /"job" stopped by itself.*open.*Logs/s]);
  // It is already there.
  await expect(onDashboard.nth(1).getByRole('link')).toHaveCount(0);
  await shots(page, 'dashboard-alerts');

  await page.getByRole('link', { name: 'Alerts', exact: true }).click();
  const open = page.getByRole('region', { name: 'Open Alerts' });
  const lines = open.getByRole('listitem');
  await expect(lines).toHaveText([/Critical.*data is 96 % full/s, /Warning.*"films" is 91 % full/s, /"job" stopped by itself/]);
  await expect(open.getByRole('link', { name: 'Logs of job', exact: true })).toHaveAttribute('href', /\/containers\/job\/logs$/);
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
  await expect(lines).toHaveCount(3);
  alerts = [];
  await page.clock.runFor(61_000);
  await expect(open).toHaveText('No Alert is open');
  await shots(page, 'alerts-none');
  await page.unrouteAll();
}

const bell = (page) => page.getByRole('link', { name: /open Alerts?(, \d+ critical)?$/ });

// The bell of every page, from figures made up here.
export async function bellOnEveryPage(page) {
  let figures = { count: 0, critical: 0 };
  const administrator = { administrator: true, proxy_admin: false, owner: true };
  let rights = administrator;
  await page.route('**/api/auth/session', async (r) => {
    const response = await r.fetch();
    await r.fulfill({ response, json: { ...(await response.json()), rights, open_alerts: figures } });
  });
  await page.goto('/hub');
  await expect(bell(page)).toHaveAccessibleName('No open Alerts');
  await expect(bell(page)).toHaveText('');
  await shots(page, 'bell-none');

  // Read again when a page opens.
  figures = { count: 1, critical: 0 };
  await page.getByRole('link', { name: 'Audit log', exact: true }).click();
  await expect(bell(page)).toHaveAccessibleName('1 open Alert');
  await expect(bell(page)).toHaveText('1');
  const colour = () => bell(page).evaluate((e) => getComputedStyle(e).color);
  const drawing = () => bell(page).locator('svg').innerHTML();
  const [calm, still] = [await colour(), await drawing()];
  await shots(page, 'bell-warning');
  // And after a change.
  figures = { count: 3, critical: 1 };
  await page.goto('/settings');
  await expect(bell(page)).toHaveAccessibleName('3 open Alerts, 1 critical');
  figures = { count: 2, critical: 1 };
  await page.getByRole('button', { name: 'Save branding' }).click();
  await expect(bell(page)).toHaveAccessibleName('2 open Alerts, 1 critical');
  expect(await colour()).not.toBe(calm);
  expect(await drawing()).not.toBe(still);

  // On a phone, it is in sight as soon as a page opens.
  figures = { count: 13, critical: 2 };
  const size = page.viewportSize();
  await page.setViewportSize({ width: 390, height: 900 });
  const places = await page.locator('.nav a').evaluateAll((all) => all.map((a) => a.getAttribute('href')));
  expect(places.length).toBeGreaterThan(14);
  for (const place of places) {
    await page.goto(place);
    await expect(bell(page)).toHaveAccessibleName('13 open Alerts, 2 critical');
    await expect(bell(page)).toBeInViewport({ ratio: 1 });
  }
  await page.setViewportSize(size);
  for (const [name, place] of [['hub', '/hub'], ['certificates', '/domains'], ['alerts', '/alerts']]) {
    await page.goto(place);
    await expect(bell(page)).toBeVisible();
    for (const theme of ['one', 'other']) {
      await shots(page, `bell-${name}-${theme}`);
      await page.getByRole('button', { name: 'Toggle theme' }).click();
    }
  }

  // By keyboard.
  await page.goto('/hub');
  await bell(page).focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { level: 1, name: 'Alerts' })).toBeVisible();

  // A page left open asks for nothing: a forgotten tab still signs out.
  await page.clock.install();
  await page.goto('/audit');
  await expect(bell(page)).toBeVisible();
  await page.waitForLoadState('networkidle');
  const asked = [];
  page.on('request', (r) => asked.push(r.url()));
  await page.clock.runFor(2 * 3600_000);
  await page.evaluate(() => fetch('/api/meta')); // what was asked before is known by now
  expect(asked.filter((url) => !url.endsWith('/api/meta'))).toEqual([]);

  // For Administrators only, whatever the answer holds.
  rights = { administrator: false, proxy_admin: true, owner: false };
  await page.goto('/hub');
  await expect(page.getByRole('button', { name: 'Log out' })).toBeVisible();
  await expect(bell(page)).toHaveCount(0);
  await page.unrouteAll();
}

// The history, from answers made up here: two pages, and one that cannot be read.
export async function alertHistoryByPage(page) {
  const line = (i) => ({ id: `${i}`, type: 'disk_full', title: 'Disk nearly full', subject: `disk ${i}`, level: i % 2 ? 'warning' : 'critical', opened_at: ago(100 + i), closed_at: ago(i), why: 'ended', link: '/dashboard' });
  let broken = false;
  await page.route('**/api/alerts/history?*', (r) => {
    if (broken) return r.fulfill({ status: 500, json: { error: 'internal error', code: 'internal' } });
    const asked = +new URL(r.request().url()).searchParams.get('page');
    return r.fulfill({ json: { alerts: asked === 1 ? [line(1), line(2)] : [line(3)], total: 3, page: asked, pages: 2 } });
  });
  // Its address opens it.
  await page.goto('/alerts/history');
  const past = page.getByRole('region', { name: 'Alert history' });
  await expect(past.locator('tbody tr')).toContainText([/disk 1.*Warning.*Ended by itself/s, /disk 2.*Critical/s]);
  await expect(past.getByRole('status')).toHaveText('3 Alerts, page 1 of 2');
  await expect(past.getByRole('button', { name: 'Newer' })).toBeDisabled();
  await past.getByRole('button', { name: 'Older' }).click();
  await expect(past.locator('tbody tr')).toContainText([/disk 3/]);
  await expect(past.getByRole('button', { name: 'Older' })).toBeDisabled();
  broken = true;
  await past.getByRole('button', { name: 'Newer' }).click();
  await expect(past.getByRole('alert')).toContainText('The history cannot be read: internal error');
  broken = false;
  await past.getByRole('button', { name: 'Try again' }).click();
  await expect(past.getByRole('status')).toHaveText('3 Alerts, page 2 of 2');
  await page.unrouteAll();
}

// The settings, saved on the server, then without Docker.
export async function alertSettingsOnThePage(page) {
  await page.goto('/alerts/settings');
  const form = page.getByRole('form', { name: 'Alert settings' });
  const dns = form.getByRole('checkbox', { name: 'DNS profile test failed' });
  await expect(dns).toBeChecked();
  await dns.uncheck();
  await form.locator('#al-disk_percent').fill('80');
  const warnings = form.getByRole('list', { name: 'Chosen: Warnings' });
  await form.getByRole('group', { name: 'Warnings' }).getByRole('button', { name: 'Remove E-mail' }).click();
  await form.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText('Alert settings saved')).toBeVisible();
  await page.reload();
  await expect(dns).not.toBeChecked();
  await expect(form.locator('#al-disk_percent')).toHaveValue('80');
  await expect(form.getByRole('list', { name: 'Chosen: Critical Alerts' })).toContainText('E-mail');
  await expect(warnings).toHaveCount(0);
  await form.getByRole('combobox', { name: 'Warnings' }).fill('E-mail');
  await form.getByRole('combobox', { name: 'Warnings' }).press('Enter');
  await form.getByRole('combobox', { name: 'Warnings' }).press('Escape');
  await expect(warnings).toContainText('E-mail');
  await dns.check();
  await form.locator('#al-disk_percent').fill('90');
  await form.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText('Alert settings saved')).toBeVisible();

  const answer = await (await page.request.get('/api/alerts/settings')).json();
  const wiki = { id: 'wiki/db', stack: 'wiki', name: 'db', gone: false };
  await page.route('**/api/alerts/settings', (r) => r.fulfill({ json: { ...answer, left_out: [wiki.id], services: [wiki], services_known: false } }));
  await page.reload();
  await expect(form).toContainText('Docker does not answer: only the services already left out are listed.');
  await expect(form.getByRole('list', { name: 'Chosen: Services left out' })).toContainText('db of wiki');
  await page.unrouteAll();
}

// The Heartbeat of a real server: an address is judged there, and how the calls
// went is shown (made-up answers).
export async function heartbeatOnThePage(page) {
  await page.goto('/alerts/settings');
  const beat = page.getByRole('region', { name: 'Heartbeat' });
  await expect(beat.getByText('Off', { exact: true })).toBeVisible();
  await beat.getByRole('textbox').fill('https://127.0.0.1/s3cret');
  await beat.getByRole('button', { name: 'Save and call' }).click();
  await expect(beat.getByRole('alert').filter({ hasText: 'must be on the internet: not this server nor a local network' })).toBeVisible();

  const answer = { on: true, scheme: 'https', host: 'hc-ping.com', place: 'internet', last_success_at: null, last_failure: { at: new Date().toISOString(), status: 404 }, watching: false };
  await page.route('**/api/alerts/heartbeat', (r) => r.fulfill({ json: answer }));
  await page.reload();
  await expect(beat).toContainText('https://hc-ping.com');
  await expect(beat).toContainText(/Last success\s*never/);
  await expect(beat).toContainText(/Last failure\s*just now: HTTP 404/);
  await expect(beat).toContainText('No call is made for now: Marineris has not finished checking the server in the last two minutes.');
  Object.assign(answer, { scheme: '', host: '', watching: true });
  await page.reload();
  await expect(beat).toContainText('Nothing is called: enter the address again.');
  await page.unrouteAll();
}
