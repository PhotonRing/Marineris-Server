import { expect } from '@playwright/test';
import { shots } from './crowdsec-health.js';
import { noUpdates } from './helpers.js';

const container = { id: 'c1', name: 'jellyfin', image: 'jellyfin/jellyfin:10.11', state: 'running', status: 'Up 2 days', health: 'healthy', created: 0, ports: [8096], stack: 'media', service: 'jellyfin', networks: ['media_default'], system: false, routable: false };
const service = { name: 'jellyfin', image: container.image, restart: 'unless-stopped', environment: [], mounts: [], labels: [], ports: [], networks: [], long_syntax: [], main: true, icon: '', icon_source: '', state: 'running', containers: [container], automatic: false, pinned: false };
const when = '2026-12-20T08:00:00Z';

// An older compose.yml, from answers made up here: serve.sh has no Docker.
export async function updatesNeedTheNewCompose(page) {
  let problem = 'old_compose';
  const overview = await (await page.request.get('/api/overview')).json();
  const says = 'compose.yml is older than this version of Marineris. Everything runs as before, but the Updates of your stacks need the new one.';
  overview.suggestions = [{ level: 'info', message: says, link: '/stacks', code: 'old_compose' }];
  const stack = { name: 'media', created_at: when, updated_at: when, deployed_at: when, reserved: false, locked: false, policy: 'ok' };
  await page.route('**/api/overview', (r) => r.fulfill({ json: overview }));
  await page.route('**/api/stacks', (r) => r.fulfill({ json: [{ ...stack, containers: 1, running: 1, state: 'running', main: 'jellyfin', icon: '', services: 1, pending_changes: false, update_problem: problem }] }));
  await page.route('**/api/stacks/media', (r) => r.fulfill({ json: { ...stack, compose: 'services:\n  jellyfin:\n    image: jellyfin/jellyfin:10.11\n', env: '', version: '1', images: [], findings: [] } }));
  await page.route('**/api/stacks/media/services', (r) => r.fulfill({ json: { main: 'jellyfin', icon: '', state: 'running', services: [service], volumes: [], shares: [], env_file_readers: [], volume_changes: [], bind_roots: [], pending_changes: false, ...noUpdates, update_problem: problem } }));
  await page.route(/\/api\/(networks|volumes)$/, (r) => r.fulfill({ json: [] }));

  const fits = async () => expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
  const saysWhatToDo = async (notice) => {
    await expect(notice).toContainText('replace compose.yml with the one of this version');
    await expect(notice).toContainText('docker compose up -d');
    await expect(notice.getByRole('link', { name: 'upgrade runbook' })).toHaveAttribute('href', /\/docs\/runbooks\/upgrade\.md$/);
  };

  await page.goto('/dashboard');
  const suggestion = page.getByRole('status').filter({ hasText: says });
  await saysWhatToDo(suggestion);
  await shots(page, 'updates-old-dashboard');
  await suggestion.getByRole('link', { name: 'open' }).click();
  const notice = page.getByRole('status').filter({ hasText: 'Update compose.yml to update your stacks.' });
  await saysWhatToDo(notice);
  await shots(page, 'updates-old-stacks');

  await page.getByRole('link', { name: /^media/ }).click();
  const updates = [page.getByRole('button', { name: 'Update', exact: true }), page.getByRole('button', { name: 'Update jellyfin', exact: true })];
  await saysWhatToDo(notice);
  for (const b of updates) await expect(b).toBeDisabled();
  await expect(page.getByRole('button', { name: 'Recreate', exact: true })).toBeEnabled();
  await shots(page, 'updates-old-stack');
  await page.setViewportSize({ width: 390, height: 900 });
  await fits();
  await page.setViewportSize({ width: 1280, height: 720 });

  // Once the file is replaced, the page notices by itself.
  problem = undefined;
  await expect(notice).toHaveCount(0, { timeout: 10_000 });
  for (const b of updates) await expect(b).toBeEnabled();
}
