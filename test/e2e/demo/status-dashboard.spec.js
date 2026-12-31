// The Status dashboard but its graphs, and the page as home.
import { test, expect } from '@playwright/test';
import { call, changeSettings, confirmIdentity, shot, watch } from './helpers.js';

const alerts = (page) => page.getByRole('region', { name: 'Alerts' });
const suggestions = (page) => page.getByRole('region', { name: 'Suggestions' });
const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
// Every page reads its data when it opens.
const reopen = async (page) => {
  await page.goto('./#/audit');
  await expect(page.getByRole('heading', { level: 1, name: 'Audit log' })).toBeVisible();
  await page.goto('./#/dashboard');
  await expect(alerts(page)).toBeVisible();
};

for (const width of [1280, 390]) {
  test(`what is wrong comes first, then what could be better, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/dashboard');
    await expect(page.getByRole('heading', { level: 1, name: 'Status dashboard' })).toBeVisible();
    await expect(alerts(page).getByRole('listitem')).toContainText([/Critical.*"scanner" of "documents" restarts in a loop/s, /Critical.*"frigate" of "cameras" could not start: the Network share "cameras_recordings"/s, /Warning.*The Authelia Override is suspended/s, /Warning.*documents/s, /Warning.*Muted by admin.*The disk "Backup" is 91 % full/s]);
    await expect(suggestions(page).getByRole('listitem')).toHaveCount(2);

    await changeSettings(page, { acme_staging: true });
    await reopen(page);
    const staging = suggestions(page).getByRole('listitem').filter({ hasText: 'staging CA' });
    await expect(staging).toBeVisible();
    const below = (await suggestions(page).boundingBox()).y - (await alerts(page).boundingBox()).y;
    expect(below).toBeGreaterThan(0);
    await fits(page);
    for (const theme of ['dark', 'light']) {
      await shot(page, `status-${theme}`);
      await page.getByRole('button', { name: 'Toggle theme' }).click();
    }
    await staging.getByRole('link', { name: 'open' }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Settings' })).toBeVisible();

    // Nothing left to tell.
    await changeSettings(page, { acme_staging: false });
    await page.goto('./#/dashboard');
    await suggestions(page).getByRole('button', { name: 'Hide until the next version' }).click();
    await expect(suggestions(page).getByRole('listitem')).toHaveCount(1);
    await call(page, 'DELETE', '/api/dns/profiles/2');
    await reopen(page);
    await expect(suggestions(page)).toHaveCount(0);
    await alerts(page).getByRole('button', { name: 'Close', exact: true }).click();
    await expect(alerts(page).getByRole('listitem')).toHaveCount(4);
    await call(page, 'DELETE', '/api/config/overrides/authelia');
    await call(page, 'POST', '/api/stacks/documents/services/scanner/stop');
    await call(page, 'DELETE', '/api/stacks/cameras');
    await call(page, 'POST', '/api/auth/reauth');
    await call(page, 'PUT', '/api/alerts/settings', { disk_percent: 95 });
    await reopen(page);
    await expect(alerts(page)).toContainText('Nothing is wrong');
    await shot(page, 'status-nothing');
    expect(problems).toEqual([]);
  });
}

for (const width of [1280, 390]) {
  test(`certificates, CrowdSec and the counters come below the graphs, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/dashboard');
    const part = (name) => page.getByRole('region', { name, exact: true });
    const [certificates, crowdsec, counters] = ['Certificates', 'CrowdSec', 'Counters'].map(part);
    await expect(certificates).toContainText(/\d+ \/ \d+\s*hosts with a certificate that is fine/);
    await expect(certificates.getByRole('listitem')).toHaveCount(0);
    await expect(crowdsec).toContainText('4 Bans in force, without the downloaded lists');
    await expect(crowdsec).toContainText('4 Detections in the last 24 hours');
    await expect(counters.getByRole('listitem')).toHaveCount(8);
    await expect(part('Server').getByRole('img').first()).toBeVisible();
    const box = async (region) => region.boundingBox();
    const [server, left, right, last] = await Promise.all([part('Server'), certificates, crowdsec, counters].map(box));
    expect(left.y).toBeGreaterThanOrEqual(server.y + server.height);
    expect(last.y).toBeGreaterThanOrEqual(Math.max(left.y + left.height, right.y + right.height));
    if (width === 1280) {
      expect(right.y).toBe(left.y);
      expect(last.height).toBeLessThan(30); // one line, also in the CI, whose font is wider
    } else expect(right.y).toBeGreaterThan(left.y);
    await fits(page);

    for (const theme of ['dark', 'light']) {
      await shot(page, `cards-${theme}`);
      await page.getByRole('button', { name: 'Toggle theme' }).click();
    }

    for (const [link, title] of [['Open Domains & certificates', 'Domains & certificates'], ['Open CrowdSec', 'CrowdSec'], [/containers up$/, 'Containers'], [/ stacks$/, 'Stacks'], [/routes on$/, 'Routes'], [/ domains$/, 'Domains & certificates'], [/DNS profiles?$/, 'DNS profiles']]) {
      await page.goto('./#/dashboard');
      await page.getByRole('main').getByRole('link', { name: link }).click();
      await expect(page.getByRole('heading', { level: 1, name: title })).toBeVisible();
    }
    expect(problems).toEqual([]);
  });
}

test('CrowdSec turned off says so, and nothing else', async ({ page }) => {
  await page.goto('./#/crowdsec');
  await page.getByRole('button', { name: 'Turn off', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Turn CrowdSec off' }).click();
  await confirmIdentity(page);
  await expect(page.getByRole('heading', { name: 'CrowdSec is off' })).toBeVisible();
  await page.goto('./#/dashboard');
  await expect(page.getByRole('region', { name: 'CrowdSec', exact: true })).toHaveText(/^CrowdSec\s*open\s*off Bans are not enforced\.$/);
});

test('whoever chose it as home page lands on it', async ({ page }) => {
  await page.goto('./#/settings');
  await page.getByLabel('Page shown after login').selectOption({ label: "Status dashboard — what is wrong and the server's state" });
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByText('Settings saved and applied')).toBeVisible();
  expect((await call(page, 'GET', '/api/settings')).home_page).toBe('dashboard');
  await page.goto('./#/');
  await expect(page.getByRole('heading', { level: 1, name: 'Status dashboard' })).toBeVisible();
});

test('an Alert that ends goes by itself, without opening the page again', async ({ page }) => {
  // call() finds the backend of the demo through the clock that is replaced here.
  let backend;
  page.on('request', (r) => { if (/\/assets\/backend-[^/]+\.js$/.test(r.url())) backend = r.url(); });
  await page.clock.install();
  await page.goto('./#/dashboard');
  await expect(alerts(page).getByRole('listitem')).toHaveCount(5);
  // Someone else closes it.
  expect(await page.evaluate(async (file) => {
    const { handle } = await import(file);
    const { data } = await handle('GET', '/api/overview');
    return (await handle('POST', '/api/stacks/documents/automatic-failure/close', { started_at: data.alerts.find((a) => a.update).update.started_at })).status;
  }, backend)).toBe(200);
  await expect(alerts(page).getByRole('listitem')).toHaveCount(5);
  await page.clock.runFor(60_000);
  await page.clock.runFor(1000); // the demo answers after a short while
  await expect(alerts(page).getByRole('listitem')).toHaveCount(4);
});

test('the Alerts page has the same Alerts, and closes one', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/dashboard');
  await page.getByRole('link', { name: 'Alerts', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Alerts' })).toBeVisible();
  const open = page.getByRole('region', { name: 'Open Alerts' });
  await expect(open.getByRole('listitem')).toHaveCount(5);
  await expect(open.getByRole('link', { name: 'documents', exact: true })).toBeVisible();
  for (const width of [1280, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await fits(page);
    await shot(page, 'alerts');
  }
  // The bell counts it, until it is closed.
  await expect(page.getByRole('link', { name: '4 open Alerts, 2 critical', exact: true })).toBeVisible();
  await open.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(open.getByRole('listitem')).toHaveCount(4);
  await expect(page.getByRole('link', { name: '3 open Alerts, 2 critical', exact: true })).toBeVisible();
  await page.goto('./#/dashboard');
  await expect(alerts(page).getByRole('listitem')).toHaveCount(4);
  expect(problems).toEqual([]);
});

for (const width of [1280, 390]) {
  test(`an Alert is muted by keyboard, and the history is on its own tab, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/alerts');
    const open = page.getByRole('region', { name: 'Open Alerts' });
    const override = open.getByRole('listitem').filter({ hasText: 'Override is suspended' });
    const bell = (name) => page.getByRole('link', { name, exact: true });
    const themes = async (name) => {
      await fits(page);
      for (const theme of ['dark', 'light']) {
        await shot(page, `${name}-${theme}`);
        await page.getByRole('button', { name: 'Toggle theme' }).click();
      }
    };

    // Only the one about the past has a Close button.
    await expect(open.getByRole('button', { name: 'Close', exact: true })).toHaveCount(1);
    await expect(override.getByRole('button', { name: 'Close', exact: true })).toHaveCount(0);
    await override.getByRole('button', { name: /^Mute: / }).focus();
    await page.keyboard.press('Enter');
    await expect(override).toContainText('Muted by admin');
    await expect(bell('3 open Alerts, 2 critical')).toBeVisible();
    // The same button, still focused, undoes it.
    const unmute = override.getByRole('button', { name: /^Unmute: / });
    await expect(unmute).toBeFocused();
    await themes('alerts-muted');
    await page.goto('./#/dashboard');
    await expect(alerts(page).getByRole('listitem')).toHaveCount(5);
    await expect(alerts(page).getByRole('listitem').filter({ hasText: 'Muted by admin' })).toHaveCount(2);
    await page.goto('./#/alerts');
    await unmute.focus();
    await page.keyboard.press('Enter');
    await expect(override).not.toContainText('Muted by');
    await expect(bell('4 open Alerts, 2 critical')).toBeVisible();

    // A tab is a link, with its own address.
    await open.getByRole('button', { name: 'Close', exact: true }).click();
    await expect(open.getByRole('listitem')).toHaveCount(4);
    const tabs = page.getByRole('navigation', { name: 'Alerts' });
    await tabs.getByRole('link', { name: 'History' }).focus();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/#\/alerts\/history$/);
    await expect(tabs.getByRole('link', { name: 'History' })).toHaveAttribute('aria-current', 'page');
    await expect(page.getByRole('heading', { level: 1, name: 'Alerts' })).toBeVisible();
    const past = page.getByRole('region', { name: 'Alert history' });
    const rows = past.locator('tbody tr');
    await expect(rows).toHaveCount(8);
    await expect(rows.first()).toContainText(/Automatic update failed.*documents.*Warning.*Closed by admin/s);
    await expect(rows.first().getByRole('link', { name: 'documents', exact: true })).toHaveAttribute('href', /\/stacks\/documents$/);
    await expect(rows.last()).toContainText(/wiki.*Ended by itself/s); // deleted since: it leads nowhere
    await expect(rows.last().getByRole('link')).toHaveCount(0);
    await themes('alerts-history');
    await page.goBack();
    await expect(open).toBeVisible();
    expect(problems).toEqual([]);
  });
}

for (const width of [1280, 390]) {
  test(`a stack concerned by an Alert has a mark that leads to it, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    const mark = page.getByRole('main').getByRole('link', { name: /^2 Alerts ?, critical$/ });
    for (const address of ['./#/stacks', './#/stacks/documents']) {
      await page.goto(address);
      await expect(mark).toHaveCount(1);
      await fits(page);
      for (const theme of ['dark', 'light']) {
        await shot(page, `mark-${address.split('/').at(-1)}-${theme}`);
        await page.getByRole('button', { name: 'Toggle theme' }).click();
      }
      await mark.click();
      await expect(page.getByRole('region', { name: 'Open Alerts' }).getByRole('link', { name: 'documents', exact: true })).toBeVisible();
    }
    // Closed on the page of the stack, whose mark follows at once.
    await page.goto('./#/stacks/documents');
    await expect(mark).toHaveCount(1);
    await page.getByRole('group', { name: 'Automatic update of documents' }).getByRole('button', { name: 'Close', exact: true }).click();
    await expect(mark).toHaveCount(0);
    await expect(page.getByRole('main').getByRole('link', { name: /^1 Alert ?, critical$/ })).toHaveCount(1);
    expect(problems).toEqual([]);
  });
}
