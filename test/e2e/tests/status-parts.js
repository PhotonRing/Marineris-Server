import { expect } from '@playwright/test';
import { shots } from './crowdsec-health.js';

const DAY = 86400000;
const at = (days) => new Date(Date.now() + days * DAY + 3600000).toISOString();
const fine = (host) => ({ host, ok: true, issuer: "Let's Encrypt E6", not_after: at(69), days_left: 69, late: false, staging: false, wildcard: false, trusted: true });

const figures = (current, average, highest) => ({ current, average, highest });
const services = [
  { stack: 'media', name: 'jellyfin', container: 'jellyfin', running: true, system: false, service_page: true, cpu: figures(4.2, 3.1, 9), memory: figures(5e8, 4e8, 6e8), network: { in: 1000, out: 100, elsewhere: null } },
];

const certificates = [
  fine('app.example.com'),
  { ...fine('cloud.example.com'), not_after: at(12), days_left: 12, late: true },
  { host: 'new.example.com', ok: false, not_before: '0001-01-01T00:00:00Z', not_after: '0001-01-01T00:00:00Z', days_left: 0, late: false, staging: false, wildcard: false, trusted: false, error: 'no certificate served: remote error: tls: internal error' },
  { ...fine('old.example.com'), ok: false, not_after: at(-3), days_left: -2, late: true, trusted: false, error: 'certificate expired' },
  fine('photos.example.com'),
];

// Each part of the page: its path, what it shows, what it says when it fails.
const region = (page, name) => page.getByRole('region', { name, exact: true });
const parts = [
  { path: '**/api/overview', shown: [(p) => region(p, 'Alerts').getByText('Nothing is wrong'), (p) => region(p, 'Counters').getByText('Docker OK')],
    failed: [(p) => region(p, 'Alerts').getByText('The Alerts cannot be read'), (p) => region(p, 'Counters').getByText('The counters cannot be read')] },
  { path: '**/api/measurements/server?*', shown: [(p) => region(p, 'Server').getByText('Processor', { exact: true })], failed: [(p) => region(p, 'Server').getByRole('alert')], follows: true },
  { path: '**/api/measurements/services?*', shown: [(p) => region(p, 'Services using the most').getByRole('link', { name: 'Metrics of jellyfin in media' })], failed: [(p) => region(p, 'Services using the most').getByRole('alert')], follows: true },
  { path: '**/api/certificates', shown: [(p) => region(p, 'Certificates').getByText('2 / 5')], failed: [(p) => region(p, 'Certificates').getByText('The certificates cannot be read')] },
  { path: '**/api/crowdsec/status', shown: [(p) => region(p, 'CrowdSec').getByText('Bans are enforced.')], failed: [(p) => region(p, 'CrowdSec').getByText('The state of CrowdSec cannot be read')],
    holds: ['**/api/crowdsec/bans', '**/api/crowdsec/detections'] },
  { path: '**/api/crowdsec/bans', shown: [(p) => region(p, 'CrowdSec').getByText('Ban in force')], failed: [(p) => region(p, 'CrowdSec').getByText('The Bans cannot be read')] },
  { path: '**/api/crowdsec/detections', shown: [(p) => region(p, 'CrowdSec').getByText('Detections in the last 24 hours')], failed: [(p) => region(p, 'CrowdSec').getByText('The Detections cannot be read')] },
];

// The parts of the Status dashboard, one late then failing, from answers made up
// here: serve.sh has neither Docker, CrowdSec nor Caddy.
export async function eachPartLoadsByItself(page) {
  const overview = { ...await (await page.request.get('/api/overview')).json(), alerts: [], docker_ok: true, containers: { running: 12, total: 14 } };
  const answers = {
    '**/api/overview': overview,
    '**/api/measurements/services?*': { services },
    '**/api/certificates': certificates,
    '**/api/crowdsec/status': { enabled: true, answering: true, problem: '', community_count: null, sharing: true, sharing_applied: true },
    '**/api/crowdsec/bans': [{ address: '192.0.2.7', is_range: false, since: at(-1), until: at(1), reasons: [] }],
    '**/api/crowdsec/detections': { detections: [], total: 90, last_day: 61, page: 1, pages: 2 },
  };
  for (const [path, json] of Object.entries(answers)) await page.route(path, (r) => r.fulfill({ json }));

  for (const part of parts) {
    let release;
    const held = new Promise((done) => { release = done; });
    let fails = true;
    const handler = async (route) => {
      await held;
      if (fails) return route.fulfill({ status: 500, json: { code: 'internal', error: 'made up for the test' } });
      return route.fallback();
    };
    await page.route(part.path, handler);
    await page.goto('/dashboard');
    const others = parts.filter((p) => p !== part && !part.holds?.includes(p.path));
    const othersShow = async () => {
      for (const { shown } of others) for (const what of shown) await expect(what(page)).toBeVisible();
    };
    const nothingShows = async () => {
      for (const what of part.shown) await expect(what(page)).toHaveCount(0);
    };
    // Late: it says so, and claims nothing.
    await othersShow();
    await expect(page.getByText('Loading…').first()).toBeVisible();
    await nothingShows();
    release();
    for (const what of part.failed) await expect(what(page)).toBeVisible();
    await othersShow();
    await nothingShows();
    if (part.path.endsWith('overview')) await shots(page, 'parts-overview-failed');
    // Then it answers. The graphs ask again by themselves.
    fails = false;
    if (!part.follows) {
      await page.getByRole('button', { name: /^Try again/ }).first().click();
      for (const what of part.shown) await expect(what(page)).toBeVisible();
      for (const what of part.failed) await expect(what(page)).toHaveCount(0);
    }
    await page.unroute(part.path, handler);
  }

  await page.goto('/dashboard');
  const lines = region(page, 'Certificates').getByRole('listitem');
  await expect(lines).toHaveCount(3);
  await expect(lines.nth(0)).toContainText('no certificate served');
  await expect(lines.nth(0)).not.toContainText('End');
  await expect(lines.nth(1)).toContainText(/old\.example\.com.*problem.*certificate expired.*Ended 3 days ago/s);
  await expect(lines.nth(2)).toContainText(/cloud\.example\.com.*renewal late.*Ends in 12 days/s);
  for (const theme of ['one', 'other']) {
    await shots(page, `parts-${theme}`);
    await page.getByRole('button', { name: 'Toggle theme' }).click();
  }

  await page.setViewportSize({ width: 390, height: 900 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
  await page.setViewportSize({ width: 1280, height: 720 });

  // Domains & certificates agrees on which one is late.
  await page.goto('/domains');
  await expect(page.getByText('renewal late')).toHaveCount(1);
  await expect(page.getByRole('row').filter({ hasText: 'cloud.example.com' })).toContainText('renewal late');
  await shots(page, 'domains-late');
  await page.goto('/dashboard');

  const crowdsec = region(page, 'CrowdSec');
  const status = answers['**/api/crowdsec/status'];
  for (const [change, words] of [
    [{ enabled: false }, /^CrowdSec\s*open\s*off Bans are not enforced\.$/],
    [{ enabled: false, answering: false, problem: 'crowdsec_not_answering' }, /^CrowdSec\s*open\s*off Bans are not enforced\.$/],
    [{ answering: false, problem: 'crowdsec_slow' }, /unavailable\s*Your routes still work, but Bans and Detections cannot be seen\.$/],
    [{ answering: false, problem: 'old_compose' }, /unavailable\s*Bans are enforced as before, but they cannot be seen until compose\.yml is updated\.$/],
  ]) {
    await page.route('**/api/crowdsec/status', (r) => r.fulfill({ json: { ...status, ...change } }));
    await page.goto('/dashboard');
    await expect(crowdsec).toHaveText(words);
  }
  await page.unrouteAll();
}
