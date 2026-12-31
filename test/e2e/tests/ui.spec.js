import { test, expect } from '@playwright/test';
import { failuresOnThePage, oldComposeOnThePage } from './crowdsec-health.js';
import { alertHistoryByPage, alertSettingsOnThePage, bellOnEveryPage, heartbeatOnThePage, openAlertsOnThePage } from './alerts.js';
import { eachPartLoadsByItself } from './status-parts.js';
import { updatesNeedTheNewCompose } from './updates-old-compose.js';
import { open as openStack, service, updateResults, updateThroughSilence } from './updates-states.js';
import { searchesOnThePage } from './crowdsec-search.js';
import { answersWhileItWrites, coloursOfALine, downloadsALog, noPlaceLeft, oneOfSeveralContainers, refusedInTheMiddle, takesUpAgain } from './live-logs.js';
import { PASSWORD, noUpdates, setupToken, totp, watchConsole } from './helpers.js';
import { otherDisks } from './other-disks.js';
import { portalInFront, visitorsWithoutAuthelia } from './visitors.js';

test.describe.configure({ mode: 'serial' });

let secret = '';
// The cookies of the last sign-in, for the next tests.
let session = null;
// The public listener (serve.sh).
const edge = `http://127.0.0.1:${process.env.E2E_EDGE_PORT || 18180}`;

test('public listener refuses everything before setup', async ({ page }) => {
  await page.goto(`${edge}/`);
  await expect(page.getByRole('heading', { name: 'Setup pending' })).toBeVisible();
  const res = await page.request.get(`${edge}/api/overview`);
  expect(res.status()).toBe(503);
});

test('setup wizard', async ({ page }) => {
  const problems = watchConsole(page);
  await page.goto('/');
  await page.getByLabel('Setup token').fill('wrong-token');
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect(page.getByRole('alert')).toContainText('invalid setup token');

  await page.getByLabel('Setup token').fill(setupToken());
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect(page.getByAltText('TOTP QR code')).toBeVisible();
  await page.locator('details summary').click();
  secret = (await page.locator('details code').textContent()).trim();

  await page.getByLabel('Password', { exact: true }).fill('aaaaaaaaaaaaaa');
  await page.getByLabel('Repeat password').fill('aaaaaaaaaaaaaa');
  await page.getByLabel("E-mail for Let's Encrypt").fill('ops@example.com');
  await page.getByLabel('Code from the authenticator').fill(totp(secret));
  await page.getByRole('button', { name: 'Create administrator' }).click();
  await expect(page.getByRole('alert')).toContainText(/password/i);

  await page.getByLabel('Password', { exact: true }).fill(PASSWORD);
  await page.getByLabel('Repeat password').fill(PASSWORD);
  await page.getByRole('button', { name: 'Create administrator' }).click();
  await expect(page.getByText('The administrator account is ready')).toBeVisible();
  const codes = (await page.locator('pre.codes').textContent()).trim().split('\n');
  expect(codes).toHaveLength(10);
  await expect(page.getByRole('button', { name: 'Open Marineris' })).toBeDisabled();
  await page.getByLabel('I have stored my recovery codes').check();
  await page.getByRole('button', { name: 'Open Marineris' }).click();
  // The hub is the default home page.
  await expect(page.getByRole('heading', { level: 2, name: 'Marineris' })).toBeVisible();
  await expect(page.getByText('No apps yet')).toBeVisible();
  await page.getByRole('link', { name: 'Status dashboard', exact: true }).click();
  await expect(page.getByText(/staging CA/)).toBeVisible();
  // This computer, measured since the server started.
  // The processor and the network take two measurements, ten seconds apart.
  await expect(page.getByRole('region', { name: 'Server', exact: true }).getByText('Processor', { exact: true })).toBeVisible();
  await expect(page.getByRole('img', { name: /^Memory from .* Now: [\d.]+ [KMGT]B\./ })).toBeVisible();
  await expect(page.getByRole('img', { name: /^Disk: Data from .* Now: [\d.]+ [KMGT]B\./ })).toBeVisible();
  // The host's counters are not mounted here, as they are by compose.yml.
  await expect(page.getByText("Only what goes through Marineris's own container")).toBeVisible();
  for (const [name, asked] of [['90 days', '90d'], ['1 hour', '1h']]) {
    const answer = page.waitForResponse((r) => r.url().endsWith(`/api/measurements/server?period=${asked}`));
    await page.getByRole('radio', { name, exact: true }).check();
    expect((await answer).status()).toBe(200);
  }
  await expect(page.getByRole('img', { name: /^Memory from / })).toBeVisible();
  // No Docker here: no service is measured.
  await expect(page.getByRole('region', { name: 'Services using the most' })).toContainText('No service was measured during this time.');
  await otherDisks(page);
  expect(problems).toEqual([]);
});

test('every page renders without errors or CSP violations', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  for (const name of ['Status dashboard', 'Alerts', 'Containers', 'Stacks', 'Volumes & networks', 'Routes', 'OIDC clients', 'Domains & certificates', 'DNS profiles', 'CrowdSec', 'Proxy & SSO', 'Audit log', 'Webhooks', 'Settings', 'Account']) {
    await page.getByRole('link', { name, exact: true }).click();
    await expect(page.getByRole('heading', { level: 1, name })).toBeVisible();
  }
  // Neither a client nor a domain yet, and certificates from the staging CA.
  await page.getByRole('link', { name: 'OIDC clients', exact: true }).click();
  await expect(page.getByText('No OIDC clients yet')).toBeVisible();
  await expect(page.getByText(/staging CA/)).toBeVisible();
  await expect(page.getByRole('button', { name: 'New client' })).toBeDisabled();
  // Hub with its widgets (they poll the metrics endpoint).
  await page.getByRole('link', { name: 'Hub', exact: true }).click();
  await expect(page.getByText('Memory', { exact: true })).toBeVisible();
  expect(problems).toEqual([]);
});

test('a webhook that leads nowhere is added, tested and deleted', async ({ page }) => {
  page.on('dialog', (d) => d.accept());
  await login(page);
  await page.getByRole('link', { name: 'Webhooks', exact: true }).click();
  await page.getByRole('button', { name: 'New webhook' }).click();
  const form = page.getByRole('dialog').filter({ has: page.getByRole('heading', { name: 'New webhook' }) });
  await form.getByLabel('Name').fill('Nowhere');
  await form.getByLabel('Format').selectOption('Generic JSON');
  await form.getByLabel('Address').fill('https://hooks.invalid/in/s3cret');
  await form.getByRole('button', { name: 'Add webhook' }).click();
  await expect(form).toBeHidden();
  await expect(page.getByText('This webhook is not used yet')).toBeVisible();
  const line = page.getByRole('row').filter({ hasText: 'Nowhere' });
  await line.getByRole('button', { name: 'Send a test' }).click();
  await expect(line.getByRole('status')).toHaveText('The test failed: no answer.', { timeout: 20000 });
  await expect(line).toContainText('https://hooks.invalid');
  await expect(line).toContainText('never');
  await line.getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByRole('heading', { name: 'No webhooks yet' })).toBeVisible();
});

test('wrong password and wrong code are refused', async ({ page }) => {
  await page.goto('/');
  await page.getByLabel('Username').fill('admin');
  await page.getByLabel('Password').fill('not-the-password');
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect(page.getByRole('alert')).toContainText('invalid username or password');
  await page.getByLabel('Password').fill(PASSWORD);
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByLabel('Authenticator code').fill('000000');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('alert')).toContainText('invalid code');
});

test('passkey registration and passwordless login', async ({ page, context }) => {
  const cdp = await context.newCDPSession(page);
  await cdp.send('WebAuthn.enable');
  await cdp.send('WebAuthn.addVirtualAuthenticator', {
    options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true },
  });
  await login(page);
  await page.getByRole('link', { name: 'Account', exact: true }).click();
  await page.getByPlaceholder(/Name, e.g./).fill('Virtual key');
  await page.getByRole('button', { name: 'Add passkey' }).click();
  await expect(page.getByRole('cell', { name: 'Virtual key' })).toBeVisible();

  await page.getByRole('button', { name: 'Log out', exact: true }).click();
  await page.getByRole('button', { name: /Sign in with a passkey/ }).click();
  await expect(page.getByRole('link', { name: 'Hub', exact: true })).toBeVisible();
  // Logging out ended the session of the tests before.
  session = await context.cookies();
});

test('branding: name, accent colour and header icon from the settings', async ({ page, browser }) => {
  const problems = watchConsole(page);
  await login(page);
  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await page.getByLabel('Name', { exact: true }).fill('Olympus');
  await page.getByLabel('Accent colour (hex)').fill('#3b82f6');
  await page.getByRole('button', { name: 'Save branding' }).click();
  await expect(page.locator('.brand-name')).toHaveText('Olympus');
  await expect(page).toHaveTitle('Olympus');
  expect(await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--accent').trim())).toBe('#3b82f6');
  // A 1×1 PNG as the header icon: served by Marineris, shown in the sidebar.
  const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==', 'base64');
  await page.locator('.brand-image').filter({ hasText: 'Header icon' }).locator('input[type=file]').setInputFiles({ name: 'icon.png', mimeType: 'image/png', buffer: png });
  await expect(page.locator('.sidebar .brand img')).toHaveAttribute('src', /^\/api\/branding\/logo\?v=/);
  // The login page uses it too.
  const visitor = await browser.newContext();
  const signIn = await visitor.newPage();
  await signIn.goto('/');
  await expect(signIn.locator('.auth-brand')).toContainText('Olympus');
  await visitor.close();
  // Back to the defaults for the other tests.
  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await page.locator('.brand-image').filter({ hasText: 'Header icon' }).getByRole('button', { name: 'Use default' }).click();
  await page.getByLabel('Name', { exact: true }).fill('');
  await page.getByRole('button', { name: 'Default', exact: true }).click();
  await page.getByRole('button', { name: 'Save branding' }).click();
  await expect(page.locator('.sidebar .wordmark')).toBeVisible();
  expect(problems).toEqual([]);
});

test('opening the Hub: a refusal shows its reason and unticks the box, and other settings leave it alone', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  const sent = [];
  await page.route('**/api/settings', async (route) => {
    if (route.request().method() !== 'PUT') return route.continue();
    sent.push(route.request().postDataJSON());
    await route.fulfill({ status: 502, json: { code: 'apply_failed', error: 'Authelia is not healthy with the new configuration' } });
  });
  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  const box = page.getByRole('checkbox', { name: 'Open the Hub to people who are not signed in' });
  await expect(box).not.toBeChecked();
  await box.check();
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByRole('alert')).toHaveText('Authelia is not healthy with the new configuration');
  await expect(box).not.toBeChecked();
  await page.getByLabel('Hub title').fill('Home');
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect.poll(() => sent.length).toBe(2);
  expect(sent[0].hub_open_to_visitors).toBe(true);
  expect(sent[1]).not.toHaveProperty('hub_open_to_visitors');
  expect(problems).toEqual([]);
});

// Such a stack can no longer be created: the answers describe one stored by an
// earlier version.
test('a stack named like the project of Marineris can only be read and deleted', async ({ page }) => {
  const problems = watchConsole(page);
  const at = '2026-01-02T03:04:05Z';
  const compose = 'services:\n  app:\n    image: nginx\n';
  const container = { id: 'a', name: 'marineris', image: 'nginx', state: 'running', status: 'Up', ports: [], networks: [], system: true };
  const service = { name: 'app', image: 'nginx', restart: '', environment: [], mounts: [], labels: [], ports: [], networks: [], long_syntax: [], main: true, icon: '', icon_source: '', state: 'running', containers: [container] };
  let stored = true;
  let deleted = '';
  await page.route('**/api/stacks', (r) =>
    r.fulfill({ json: stored ? [{ name: 'marineris', reserved: true, state: 'running', running: 1, containers: 1, services: 1, icon: '', main: 'app', pending_changes: true, deployed_at: at }] : [] }),
  );
  await page.route('**/api/stacks/marineris/services', (r) =>
    r.fulfill({ json: { main: 'app', icon: '', state: 'running', services: [service], volumes: [], shares: [], env_file_readers: [], volume_changes: [], bind_roots: [], pending_changes: false, ...noUpdates } }),
  );
  await page.route(/\/api\/stacks\/marineris(\?.*)?$/, (r) => {
    if (r.request().method() === 'DELETE') {
      stored = false;
      deleted = new URL(r.request().url()).search;
      return r.fulfill({ json: { ok: true } });
    }
    return r.fulfill({ json: { name: 'marineris', compose, env: '', reserved: true, deployed_at: at } });
  });
  await login(page);
  await page.getByRole('link', { name: 'Stacks', exact: true }).click();
  const row = page.getByRole('row', { name: /marineris/ });
  await expect(row.getByText('reserved name')).toBeVisible();
  await expect(row.getByRole('button')).toHaveText(['Open', 'Delete']);

  await row.getByRole('button', { name: 'Open' }).click();
  await expect(page.getByText(/can only be read and deleted/)).toBeVisible();
  await expect(page.getByLabel('compose.yaml')).toHaveValue(compose);
  await expect(page.getByLabel('compose.yaml')).not.toBeEditable();
  await expect(page.getByLabel(/^\.env/)).not.toBeEditable();
  await expect(page.locator('.stack').first().getByRole('button')).toHaveText(['Delete']);

  await page.locator('.stack').first().getByRole('button', { name: 'Delete' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByText('No container or volume is touched.')).toBeVisible();
  await expect(dialog.getByRole('checkbox')).toHaveCount(0);
  await dialog.getByLabel('Type the stack name to confirm').fill('marineris');
  await dialog.getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByText('No stacks yet.')).toBeVisible();
  expect(deleted).toBe('?volumes=false');
  expect(problems).toEqual([]);
});

test('a list says that it is empty only once it is known', async ({ page }) => {
  await login(page);
  for (const [address, api, empty] of [['/stacks', '**/api/stacks', 'No stacks yet.'], ['/domains', '**/api/domains', 'No domains yet.']]) {
    let answer;
    const asked = new Promise((resolve) => (answer = resolve));
    await page.route(api, async (r) => {
      await asked;
      await r.fulfill({ json: [] });
    });
    await page.goto(address);
    await expect(page.getByRole('cell', { name: 'Loading…' })).toBeVisible();
    await expect(page.getByText(empty)).toHaveCount(0);
    answer();
    await expect(page.getByText(empty)).toBeVisible();
    await expect(page.getByRole('cell', { name: 'Loading…' })).toHaveCount(0);
    await page.unroute(api);
  }
});

// The answers are made up: without Docker, no stack can be accepted.
test('the Owner accepts what the server shows, and sees it again when it changed', async ({ page }) => {
  const problems = watchConsole(page);
  const service = { name: 'app', image: 'nginx', restart: '', environment: [], mounts: [], labels: [], ports: [], networks: [], long_syntax: [], main: true, icon: '', icon_source: '', state: 'not_deployed', containers: [], update_check: null, previous_image: null };
  const finding = (value) => ({ service: 'app', setting: 'devices', value, message: 'direct access to host devices', level: 'unsafe' });
  const stack = { name: 'home', compose: 'services: {}', env: '', reserved: false, deployed_at: null, version: 'v1', policy: 'waiting', images: [{ service: 'app', image: 'nginx:1' }], findings: [finding('/dev/a:/dev/a:rwm')] };
  const accepted = [];
  await page.route('**/api/stacks/home/services', (r) =>
    r.fulfill({ json: { main: 'app', icon: '', state: 'not_deployed', services: [service], volumes: [], shares: [], env_file_readers: [], volume_changes: [], bind_roots: [], pending_changes: false, ...noUpdates } }),
  );
  await page.route(/\/api\/stacks\/home$/, (r) => r.fulfill({ json: stack }));
  await page.route('**/api/stacks/home/accept', (r) => {
    accepted.push(r.request().postDataJSON());
    if (accepted.length === 1) {
      Object.assign(stack, { version: 'v2', images: [{ service: 'app', image: 'nginx:2' }], findings: [finding('/dev/b:/dev/b:rwm')] });
      return r.fulfill({ status: 409, json: { code: 'stack_changed', error: 'the stack changed' } });
    }
    Object.assign(stack, { policy: 'accepted', findings: stack.findings.map((f) => ({ ...f, accepted: true })) });
    return r.fulfill({ json: stack });
  });
  await login(page);
  await page.goto('/stacks/home');
  await page.getByRole('button', { name: 'Review and accept' }).click();
  const dialog = page.getByRole('dialog', { includeHidden: false });
  await expect(dialog.getByRole('cell', { name: '/dev/a:/dev/a:rwm' })).toBeVisible();
  await dialog.getByRole('button', { name: 'Accept', exact: true }).click();
  await expect(dialog.getByText(/changed since it was shown, and nothing was accepted/)).toBeVisible();
  await expect(dialog.getByRole('cell', { name: '/dev/b:/dev/b:rwm' })).toBeVisible();
  await expect(dialog.getByRole('cell', { name: 'nginx:2' })).toBeVisible();
  await dialog.getByRole('button', { name: 'Accept', exact: true }).click();
  await expect(page.getByText('unsafe, accepted')).toBeVisible();
  expect(accepted).toEqual([
    { version: 'v1', settings: [{ service: 'app', setting: 'devices', value: '/dev/a:/dev/a:rwm' }] },
    { version: 'v2', settings: [{ service: 'app', setting: 'devices', value: '/dev/b:/dev/b:rwm' }] },
  ]);
  expect(problems).toEqual([]);
});

test('a stack the Owner accepted while someone else edits it becomes read-only', async ({ page }) => {
  watchConsole(page);
  const service = { name: 'app', image: 'nginx', restart: '', environment: [], mounts: [], labels: [], ports: [], networks: [], long_syntax: [], main: true, icon: '', icon_source: '', state: 'running', containers: [] };
  const stack = { name: 'home', compose: 'services: {}', env: '', reserved: false, locked: false, deployed_at: null, version: 'v1', policy: 'waiting', findings: [] };
  // The session of an Administrator who is not the Owner.
  await page.route('**/api/auth/session', async (r) => {
    const response = await r.fetch();
    const json = await response.json();
    if (json.rights) json.rights.owner = false;
    await r.fulfill({ response, json });
  });
  await page.route('**/api/stacks/home/services', (r) =>
    r.fulfill({ json: { main: 'app', icon: '', state: 'running', services: [service], volumes: [], shares: [], env_file_readers: [], volume_changes: [], bind_roots: [], pending_changes: false, ...noUpdates } }),
  );
  await page.route('**/api/stacks/home/services/app', (r) => {
    Object.assign(stack, { locked: true, policy: 'accepted' });
    return r.fulfill({ status: 403, json: { code: 'stack_locked', error: 'only the Owner can edit it' } });
  });
  await page.route(/\/api\/stacks\/home$/, (r) => r.fulfill({ json: stack }));
  await login(page);
  await page.goto('/stacks/home');
  await page.getByLabel('Image', { exact: true }).fill('nginx:2');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText('only the Owner can edit it')).toBeVisible();
  await expect(page.getByText(/^Only the Owner can edit, rename or delete this stack/)).toBeVisible();
  await expect(page.getByLabel('Image', { exact: true })).toBeDisabled();
  for (const name of ['Rename', 'Delete']) await expect(page.getByRole('button', { name, exact: true })).toBeDisabled();
});

test('accepting access to Docker has its own warning', async ({ page }) => {
  const problems = watchConsole(page);
  const service = { name: 'manager', image: 'x', restart: '', environment: [], mounts: [], labels: [], ports: [], networks: [], long_syntax: [], main: true, icon: '', icon_source: '', state: 'not_deployed', containers: [], update_check: null, previous_image: null };
  const socket = { service: 'manager', setting: 'use_api_socket', value: 'true', message: 'gives access to Docker: the container will control the whole server, Marineris included', level: 'unsafe', docker_access: true };
  const device = { service: 'manager', setting: 'devices', value: '/dev/a:/dev/a:rwm', message: 'direct access to host devices', level: 'unsafe' };
  const stack = { name: 'manager', compose: 'services: {}', env: '', reserved: false, deployed_at: null, version: 'v1', policy: 'waiting', findings: [device] };
  await page.route('**/api/stacks/manager/services', (r) =>
    r.fulfill({ json: { main: 'manager', icon: '', state: 'not_deployed', services: [service], volumes: [], shares: [], env_file_readers: [], volume_changes: [], bind_roots: [], pending_changes: false, ...noUpdates } }),
  );
  await page.route(/\/api\/stacks\/manager$/, (r) => r.fulfill({ json: stack }));
  await login(page);
  await page.goto('/stacks/manager');
  const dialog = page.getByRole('dialog', { includeHidden: false });
  const warning = dialog.getByRole('alert');
  await page.getByRole('button', { name: 'Review and accept' }).click();
  await expect(dialog.getByRole('cell', { name: '/dev/a:/dev/a:rwm' })).toBeVisible();
  await expect(warning).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  stack.findings = [device, socket];
  await page.reload();
  await page.getByRole('button', { name: 'Review and accept' }).click();
  await expect(warning).toContainText('full control of the whole server, Marineris included');
  await expect(warning).toContainText('The containers of manager will');
  expect(problems).toEqual([]);
});

test('the CrowdSec page: off, not answering, a lift that fails, and for Administrators only', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  // Nothing answers here: serve.sh starts no CrowdSec.
  await page.goto('/crowdsec');
  await expect(page.getByRole('status').filter({ hasText: 'CrowdSec does not answer.' })).toContainText('Your routes still work');
  await expect(page.getByRole('alert')).toHaveText('The Bans cannot be listed: CrowdSec does not answer');
  await expect(page.getByText('No address is banned')).toHaveCount(0);
  await searchesOnThePage(page);

  let status = { enabled: false, answering: true, problem: '' };
  await page.route('**/api/crowdsec/status', (r) => r.fulfill({ json: status }));
  await page.route('**/api/crowdsec/bans', (r) =>
    r.fulfill({ json: [{ address: '198.51.100.7', is_range: false, since: '2026-12-22T10:00:00Z', until: new Date(Date.now() + 7200_000).toISOString(), reasons: [{ reason: '<b>typed</b>', source: 'command_line', until: '2026-12-22T12:00:00Z' }] }] }));
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('row', { name: /198\.51\.100\.7/ })).toContainText('<b>typed</b> on the command line');
  await expect(page.getByText('Bans are not enforced')).toBeVisible();
  await expect(page.getByText('CrowdSec does not answer')).toHaveCount(0);

  const stays = 'CrowdSec stays off: caddy: apply failed: Caddy does not answer';
  await page.route('**/api/crowdsec/enable', (r) => r.fulfill({ status: 502, json: { code: 'apply_failed', error: stays } }));
  await page.getByRole('button', { name: 'Turn on', exact: true }).click();
  await expect(page.getByRole('alert')).toHaveText(stays);
  await expect(page.getByText('Bans are not enforced')).toBeVisible();
  await expect(page.locator('.toast')).toHaveCount(0);

  status = { enabled: true, answering: false, problem: 'crowdsec_refused' };
  await page.reload();
  await expect(page.getByText("CrowdSec refuses Marineris's account.")).toBeVisible();
  await expect(page.getByText('Bans are not enforced')).toHaveCount(0);

  const why = '198.51.100.7 is still banned: only 1 of its 2 Bans were lifted: CrowdSec answered with an error; see the log of Marineris';
  await page.route('**/api/crowdsec/bans/lift', (r) => r.fulfill({ status: 502, json: { code: 'crowdsec_failed', error: why } }));
  await page.getByRole('button', { name: 'Lift the Ban of 198.51.100.7' }).click();
  await page.getByRole('button', { name: 'Lift the Ban', exact: true }).click();
  await expect(page.getByRole('dialog').getByRole('alert')).toHaveText(why);
  await expect(page.locator('.toast')).toHaveCount(0);
  // It can be tried again from there.
  await expect(page.getByRole('button', { name: 'Lift the Ban', exact: true })).toBeEnabled();

  // Lifted, but what the downloaded lists say is not known, or is a Ban.
  let still = 'unknown';
  await page.route('**/api/crowdsec/bans/lift', (r) => r.fulfill({ json: { address: '198.51.100.7', still_covered_by: [], still_banned_by: still } }));
  await page.getByRole('button', { name: 'Lift the Ban', exact: true }).click();
  const lifting = page.getByRole('dialog');
  await expect(lifting.getByRole('heading', { name: 'Ban lifted' })).toBeVisible();
  await expect(lifting.getByRole('alert')).toContainText('could not be checked');
  await expect(lifting.getByRole('button', { name: 'Trust this address' })).toHaveCount(0);
  await lifting.getByRole('button', { name: 'Close', exact: true }).last().click();
  still = 'list';
  await page.getByRole('button', { name: 'Lift the Ban of 198.51.100.7' }).click();
  await page.getByRole('button', { name: 'Lift the Ban', exact: true }).click();
  await expect(lifting.getByRole('alert')).toContainText('Another list CrowdSec downloads bans 198.51.100.7');
  await expect(lifting.getByRole('button', { name: 'Trust this address' })).toBeVisible();
  await lifting.getByRole('button', { name: 'Leave it banned' }).click();

  // A User who is not an Administrator has neither the page nor its menu entry.
  await page.route('**/api/auth/session', async (r) => {
    const response = await r.fetch();
    const json = await response.json();
    if (json.rights) json.rights = { administrator: false, proxy_admin: false, owner: false };
    await r.fulfill({ response, json });
  });
  const asked = [];
  page.on('request', (r) => r.url().includes('/api/crowdsec') && asked.push(r.url()));
  await page.reload();
  await expect(page.getByRole('heading', { name: 'You are not allowed to open this page' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Account', exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'CrowdSec', exact: true })).toHaveCount(0);
  expect(asked).toEqual([]);
  expect(problems).toEqual([]);
});

test('Trusted addresses while CrowdSec does not answer: nothing is guessed, and they are saved', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  await page.goto('/crowdsec');
  await page.getByRole('tab', { name: 'Trusted addresses' }).click();
  await expect(page.getByText('No address is trusted')).toBeVisible();
  await expect(page.getByText('Addresses managed outside Marineris cannot be shown')).toBeVisible();
  await page.getByRole('button', { name: 'Trust an address' }).click();
  const form = page.getByRole('dialog').filter({ has: page.getByRole('heading', { name: 'Trust an address' }) });
  const current = form.getByRole('button', { name: 'Use my current address' });
  // The local listener sees no address of the internet.
  await expect(form).toContainText(/Marineris sees you at (127\.0\.0\.1|::1), a private address/);
  await expect(current).toBeDisabled();
  await form.getByLabel('Address or range').fill('198.51.100.7');
  await expect(form).toContainText('Marineris cannot tell which Bans this would lift: CrowdSec does not answer.');
  await expect(form).not.toContainText('No Ban of this server');
  await form.getByRole('button', { name: 'Trust this address' }).click();
  await expect(form).toBeHidden();
  await expect(page.getByRole('row', { name: /198\.51\.100\.7/ })).toContainText('waiting');
  await expect(page.getByText('CrowdSec cannot be asked which addresses it has applied')).toBeVisible();

  await page.route('**/trusted-addresses/current', (r) => r.fulfill({ json: { address: '2001:db8:1:2::7', proposed: '2001:db8:1:2::/64' } }));
  await page.getByRole('button', { name: 'Trust an address' }).click();
  await current.click();
  await expect(form.getByLabel('Address or range')).toHaveValue('2001:db8:1:2::/64');
  await expect(form).toContainText('You are at 2001:db8:1:2::7. Devices change address within their /64');
  await form.getByRole('button', { name: 'Cancel' }).click();
  await page.getByRole('button', { name: 'Remove 198.51.100.7' }).click();
  await page.getByRole('button', { name: 'Remove', exact: true }).click();
  await expect(page.getByText('No address is trusted')).toBeVisible();
  expect(problems).toEqual([]);
});

test('the Status dashboard and the CrowdSec page say why CrowdSec cannot be asked, or that compose.yml is old', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  await failuresOnThePage(page);
  await oldComposeOnThePage(page);
  expect(problems).toEqual([]);
});

test('each part of the Status dashboard loads by itself, with its own error', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  await eachPartLoadsByItself(page);
  expect(problems).toEqual([]);
});

test('the Alerts page shows the open Alerts, and follows them', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  await openAlertsOnThePage(page);
  expect(problems).toEqual([]);
});

test('the history of the Alerts is read by page', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  await alertHistoryByPage(page);
  expect(problems.filter((p) => !/status of 500/.test(p))).toEqual([]);
});

test('the Alert settings are saved', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  await alertSettingsOnThePage(page);
  await heartbeatOnThePage(page);
  expect(problems).toEqual([]);
});

test('the bell counts the open Alerts on every page, for Administrators, and a page left open asks for nothing', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  await bellOnEveryPage(page);
  expect(problems).toEqual([]);
});

test('with an old compose.yml, the Status dashboard and the Stacks pages say what Updates need', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  await updatesNeedTheNewCompose(page);
  expect(problems).toEqual([]);
});

test('a stack says how its last update ended, and which previous image is gone', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  await updateResults(page);
  expect(problems).toEqual([]);
});

test('an update goes on while Marineris does not answer for a moment', async ({ page }) => {
  await login(page);
  await updateThroughSilence(page);
});

test("without Authelia in front, the Visitors' Hub leads to Marineris's own sign-in, and logging out back to it", async ({ page, browser }) => {
  test.setTimeout(120_000);
  await login(page);
  await visitorsWithoutAuthelia(browser, page, edge);
});

test('a session that ends at the portal leads to the sign-in, then to the same page', async ({ page }) => {
  await login(page);
  await portalInFront(page);
});

test('a live log that is cut says so, and goes on from its last line', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  await takesUpAgain(page);
  expect(problems).toEqual([]);
});

test('a service with several containers shows the logs of all, or of one', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  const worker = service('worker');
  worker.containers.push({ ...worker.containers[0], id: 'worker-2', name: 'media-worker-2' });
  await oneOfSeveralContainers(page, (address) => openStack(page, () => ({ services: [service('app'), worker] }), address));
  expect(problems).toEqual([]);
});

test('the colours of a live log are readable in both themes, and what it says is only text', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  await coloursOfALine(page);
  expect(problems).toEqual([]);
});

test('a live log that is refused in the middle says why, and asks for nothing more', async ({ page }) => {
  await login(page);
  await refusedInTheMiddle(page);
});

test('the page answers while a container writes without end', async ({ page }) => {
  const problems = watchConsole(page);
  await login(page);
  await answersWhileItWrites(page);
  expect(problems).toEqual([]);
});

test('a live log past the most there can be says to close a tab', async ({ page }) => {
  await login(page);
  await noPlaceLeft(page);
  await downloadsALog(page);
});

test('session cookie is hardened', async ({ page, context }) => {
  await login(page);
  const cookie = (await context.cookies()).find((c) => c.name === '__Host-marineris_session');
  expect(cookie).toBeTruthy();
  expect(cookie.httpOnly).toBe(true);
  expect(cookie.secure).toBe(true);
  expect(cookie.sameSite).toBe('Strict');
});

// login signs in once, then gives that session to the next tests: a code from
// the authenticator works once, so each sign-in would wait up to 30 seconds.
async function login(page) {
  const hub = page.getByRole('link', { name: 'Hub', exact: true });
  if (session) {
    await page.context().addCookies(session);
    await page.goto('/');
    await expect(hub).toBeVisible();
    return;
  }
  await page.goto('/');
  await page.getByLabel('Username').fill('admin');
  await page.getByLabel('Password').fill(PASSWORD);
  await page.getByRole('button', { name: 'Continue' }).click();
  // The setup used the code of the current window: take the next one.
  await page.getByLabel('Authenticator code').fill(totp(secret, 1));
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(hub).toBeVisible();
  session = await page.context().cookies();
}
