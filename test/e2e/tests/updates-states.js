// What the demo does not play of the updates of a stack, from answers made up
// here: serve.sh has no Docker.
import { expect } from '@playwright/test';
import { shots } from './crowdsec-health.js';
import { noUpdates } from './helpers.js';

const when = '2026-12-20T08:00:00Z';
const ago = (minutes) => new Date(Date.now() - minutes * 60000).toISOString();
export const service = (name, extra = {}) => {
  const container = { id: name, name: `media-${name}-1`, image: `example/${name}:2`, state: 'running', status: 'Up 2 minutes', health: 'healthy', created: 0, ports: [], stack: 'media', service: name, networks: ['media_default'], system: false, routable: false };
  return { name, image: container.image, restart: '', environment: [], mounts: [], labels: [], ports: [], networks: [], long_syntax: [], main: name === 'app', icon: '', icon_source: '', state: 'running', containers: [container],
    update_check: { state: 'up_to_date', tag: '2', checked_at: ago(60) }, previous_image: null, automatic: false, pinned: false, ...extra };
};
const base = { services: ['app', 'database'], updated: ['app', 'database'], actor: 'lea', started_at: ago(9) };
const ended = { ...base, ended_at: ago(5) };
const broken = { service: 'database', reason: 'it stopped with exit code 1' };

// Answers for the stack: answer() gives what changes in that of its services.
export async function open(page, answer, address = '/stacks/media') {
  const stack = { name: 'media', created_at: when, updated_at: when, deployed_at: when, reserved: false, locked: false, policy: 'ok' };
  await page.route('**/api/stacks/media', (r) => r.fulfill({ json: { ...stack, compose: 'services: {}\n', env: '', version: '1', images: [], findings: [] } }));
  await page.route('**/api/stacks/media/services', (r) => {
    const given = answer();
    if (typeof given === 'number') return r.fulfill({ status: given, body: '' });
    if (!given) return r.abort();
    return r.fulfill({ json: { main: 'app', icon: '', state: 'running', services: [service('app'), service('database')], volumes: [], shares: [], env_file_readers: [], volume_changes: [], bind_roots: [], pending_changes: false, ...noUpdates, ...given } });
  });
  await page.route(/\/api\/(networks|volumes)$/, (r) => r.fulfill({ json: [] }));
  await page.goto(address);
}

const progress = (page) => page.getByRole('group', { name: 'Last update' });
const fits = async (page) => {
  await page.setViewportSize({ width: 390, height: 900 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
  await page.setViewportSize({ width: 1280, height: 720 });
};

export async function updateResults(page) {
  let given = {};
  await open(page, () => given);
  await page.route('**/api/stacks/media/services/*/logs/live', (r) => {
    const name = r.request().url().match(/services\/(\w+)/)[1];
    const line = { container: `media-${name}-1`, service: name, at: when, output: 'stdout', text: `written by ${name}` };
    return r.fulfill({ contentType: 'text/event-stream', body: `id: p\nevent: lines\ndata: ${JSON.stringify([line])}\n\n` });
  });
  const states = [
    ['waiting', { update: { ...base, updated: [], step: 'waiting' } }, ['Waiting', 'once the update of another stack is over'], []],
    ['returned', { update: { ...ended, outcome: 'returned', failure: broken } },
      ['The update failed: the previous images are back', 'database did not start properly: it stopped with exit code 1.', 'app and database run the images they had before.'], ['database']],
    ['cut-short', { update: { ...ended, outcome: 'returned', failure: { reason: 'Marineris was restarted before the update was over' } } }, ['Marineris was restarted before the update was over.'], []],
    ['return-failed', { update: { ...ended, outcome: 'return_failed', failure: broken, return_failure: { service: 'app', reason: 'it was not healthy after 90 seconds' } } },
      ['The update failed, and so did the return to the previous image', 'With the previous one: app did not start properly: it was not healthy after 90 seconds.', 'Marineris tries nothing else'], ['database', 'app']],
    ['still-failing', { update: { ...ended, outcome: 'updated', still_failing: [broken] } }, ['app and database now have their newer images.', 'database did not work before either, and still does not'], ['database']],
    ['by-hand-failed', { update: { ...ended, return: true, services: ['app'], updated: [], outcome: 'return_failed', return_failure: { service: 'app', reason: 'its healthcheck fails' } } },
      ['The return of app to its previous image failed', 'app did not start properly: its healthcheck fails.'], ['app']],
    ['by-hand-refused', { update: { ...ended, return: true, services: ['app'], updated: [], outcome: 'return_failed', return_failure: { service: 'app', reason: 'updates: the Previous image is no longer on the server' } },
      services: [service('app', { previous_image: { replaced_at: ago(3000), gone: true } }), service('database')] }, ['app: The Previous image is no longer on the server.'], ['app']],
  ];
  for (const [name, answer, words, logs] of states) {
    given = answer;
    await page.reload();
    for (const w of words) await expect(progress(page)).toContainText(w);
    await expect(progress(page)).not.toContainText('updates:');
    await expect(progress(page).getByRole('button')).toHaveText(logs.map((s) => `Logs of ${s}`));
    await fits(page);
    await shots(page, `state-${name}`);
  }
  // The last one: its image is gone.
  await expect(page.getByRole('button', { name: 'Return to previous image' })).toBeDisabled();
  await expect(page.getByText('is no longer on the server: there is nothing to return to.')).toBeVisible();
  await page.getByRole('button', { name: 'Logs of app' }).click();
  await expect(page.getByRole('region', { name: 'Log of app' })).toContainText('written by app');
  await expect(page).toHaveURL(/\/stacks\/media\/services\/app\/logs$/);
  await page.goto('/stacks/media');
  // What a recreation does to the others is said before.
  given = { services: [service('app', { followers: ['database', 'worker'] }), service('database')] };
  await page.reload();
  await expect(page.getByText('restarting app does the same to database and worker, which share its network or its processes.')).toBeVisible();
  await fits(page);
  await shots(page, 'state-followers');
  // A good result is no news after a day.
  given = { update: { ...ended, outcome: 'updated', ended_at: ago(1500) } };
  await page.reload();
  await expect(page.getByRole('button', { name: 'Update app' })).toBeEnabled();
  await expect(progress(page)).toHaveCount(0);
}

export async function updateThroughSilence(page) {
  let given = { update: { ...base, step: 'watching' } };
  await open(page, () => given);
  await expect(progress(page)).toContainText('Watching whether app and database start properly');
  for (const silence of [null, 502]) {
    given = silence;
    await expect(progress(page)).toContainText('Marineris does not answer for the moment.');
    await expect(page.locator('.alert.error')).toHaveCount(0);
    await shots(page, 'state-silence');
    given = { update: { ...base, step: 'watching' } };
    await expect(progress(page)).not.toContainText('does not answer');
  }
  given = { update: { ...ended, outcome: 'updated' } };
  await expect(progress(page)).toContainText('app and database now have their newer images.');

  // The answer to the request is lost: the stack says that the update started.
  await page.route('**/api/stacks/media/update', (r) => {
    given = { update: { ...base, started_at: ago(0), updated: [], step: 'downloading' } };
    return r.abort();
  });
  await page.getByRole('button', { name: 'Update', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Update', exact: true }).click();
  await expect(progress(page)).toContainText('Looking for newer images');
  await expect(page.locator('.toast.error')).toHaveCount(0);
}
