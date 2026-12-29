import { expect } from '@playwright/test';
import { shot } from '../demo/helpers.js';

export async function shots(page, name) {
  if (!process.env.E2E_SHOTS) return;
  const before = page.viewportSize();
  for (const width of [1280, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await shot(page, name);
  }
  await page.setViewportSize(before);
}

const answers = (page, status) => page.route('**/api/crowdsec/status', (r) => r.fulfill({ json: { community_count: null, sharing: true, sharing_applied: true, answering: false, ...status } }));

// serve.sh starts no CrowdSec: the Status dashboard has an Alert and leads to the page. The
// other failures come from answers made up here.
export async function failuresOnThePage(page) {
  await expect(async () => {
    const { alerts } = await (await page.request.get('/api/alerts')).json();
    expect(alerts.map((a) => a.message).join()).toContain('CrowdSec does not answer');
  }).toPass({ timeout: 30_000 });
  await page.goto('/dashboard');
  const alert = page.getByRole('region', { name: 'Alerts' }).getByRole('listitem').filter({ hasText: 'CrowdSec does not answer. Your routes still work' });
  await expect(alert).toContainText('Critical');
  await shots(page, 'dashboard-down');
  await alert.getByRole('link').click();
  await expect(page.getByRole('status').filter({ hasText: 'CrowdSec does not answer.' })).toBeVisible();
  await shots(page, 'page-down');
  await page.getByRole('tab', { name: 'Trusted addresses' }).click();
  await expect(page.getByRole('button', { name: 'Trust an address' })).toBeVisible();
  await shots(page, 'trusted-down');
  for (const [problem, words] of [
    ['crowdsec_slow', 'CrowdSec takes too long to answer.'],
    ['crowdsec_refused', "CrowdSec refuses Marineris's account."],
    ['crowdsec_failed', 'CrowdSec answers with an error.'],
  ]) {
    await answers(page, { enabled: true, problem });
    await page.reload();
    await expect(page.getByRole('status').filter({ hasText: words })).toBeVisible();
    await page.unroute('**/api/crowdsec/status');
  }
}

// An old compose.yml: what to update, and nothing offered that cannot work.
export async function oldComposeOnThePage(page) {
  const overview = await (await page.request.get('/api/overview')).json();
  const says = 'compose.yml is older than this version of Marineris. Everything runs as before, but the CrowdSec page needs the new one.';
  overview.alerts = [];
  overview.suggestions = [...overview.suggestions, { level: 'info', message: says, link: '/crowdsec', code: 'old_compose' }];
  await page.route('**/api/overview', (r) => r.fulfill({ json: overview }));
  const old = { status: 409, json: { code: 'old_compose', error: 'compose.yml is older than this version of Marineris' } };
  await page.route('**/api/crowdsec/bans', (r) => r.fulfill(old));
  await page.route('**/api/crowdsec/detections*', (r) => r.fulfill(old));
  await page.route('**/api/crowdsec/trusted-addresses', (r) => r.fulfill({ json: { addresses: [], outside: [], problem: 'old_compose' } }));
  await page.route('**/api/crowdsec/sharing', (r) => r.fulfill({ json: { sharing: false, sharing_applied: false } }));
  await answers(page, { enabled: true, problem: 'old_compose' });

  await page.goto('/dashboard');
  await expect(page.getByRole('region', { name: 'Alerts' })).toContainText('Nothing is wrong');
  const suggestion = page.getByRole('region', { name: 'Suggestions' }).getByRole('listitem').filter({ hasText: says });
  await expect(suggestion).toContainText('replace compose.yml');
  await shots(page, 'dashboard-old');
  await suggestion.getByRole('link', { name: 'open' }).click();
  const notice = page.getByRole('status').filter({ hasText: 'Update compose.yml to use this page.' });
  await expect(notice).toContainText('docker compose up -d');
  await expect(page.getByText('does not answer')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Turn off', exact: true })).toBeEnabled();

  const panel = page.getByRole('tabpanel');
  await expect(panel).toHaveText('Bans cannot be seen, made or lifted here until compose.yml is updated.');
  await shots(page, 'page-old');
  await page.getByRole('tab', { name: 'Detections' }).click();
  await expect(panel).toHaveText('Detections cannot be seen here until compose.yml is updated.');
  await page.getByRole('tab', { name: 'Trusted addresses' }).click();
  await expect(panel).toContainText('An address can be trusted once compose.yml is updated.');
  await expect(panel.getByRole('button')).toHaveCount(0);

  await page.getByLabel('Share detected attacks with CrowdSec').uncheck();
  const sharing = page.getByRole('region', { name: 'Sharing' });
  await expect(sharing).toContainText('Waiting: your choice is saved');
  await expect(sharing).toContainText('once compose.yml is updated');
  await expect(sharing.getByRole('button')).toHaveCount(0);
  await shots(page, 'trusted-old');
}
