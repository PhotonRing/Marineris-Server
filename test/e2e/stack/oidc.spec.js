// An app that signs people in through Marineris, on the real stack
// (playwright.stack.config.js): oidc-app/app.mjs runs in a container that is
// only on the apps network, so its requests to the portal go through the
// aliases Marineris gives Caddy, and trust only the stack's own CA.
import { execFileSync } from 'node:child_process';
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import { DOMAIN, PASSWORD, PORTAL, autheliaFirstFactor, autheliaSecondFactor, freshCode, openSignIn, owner, ownerAPI, waitServed } from './helpers.js';

test.describe.configure({ mode: 'serial' });

const NAME = 'e2e-oidc-app';
const APP = `https://app.${DOMAIN}`;
const here = (path) => fileURLToPath(new URL(path, import.meta.url));
const docker = (...args) => execFileSync('docker', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
const removeApp = () => docker('rm', '-f', NAME);
const caddyNames = () => JSON.parse(docker('inspect', '-f', '{{json (index .NetworkSettings.Networks "marineris-apps").Aliases}}', 'marineris-caddy'));
const startedAt = () => docker('inspect', '-f', '{{.State.StartedAt}}', 'marineris-caddy');

let ca = ''; // folder with the certificate of Caddy's local CA
let client;
let route;
let before;

test.beforeAll(async ({ browser }) => {
  test.setTimeout(10 * 60_000);
  before = { names: caddyNames(), started: startedAt() };
  const { ctx, call } = await ownerAPI();
  const domain = (await call('GET', '/api/domains')).find((d) => d.name === DOMAIN);
  route = await call('POST', '/api/routes', {
    name: 'app', host: `app.${DOMAIN}`, kind: 'container', target: { container: NAME, port: 3000 }, auth: 'none', enabled: true,
  });
  await call('POST', '/api/auth/reauth', { password: PASSWORD, code: await freshCode(owner.secret) });
  client = await call('POST', '/api/oidc-clients', {
    client_id: 'e2e-app', name: 'Test app', domain_id: domain.id, callback_addresses: [`${APP}/callback`],
  });
  await ctx.dispose();

  ca = mkdtempSync(join(tmpdir(), 'marineris-e2e-ca-'));
  chmodSync(ca, 0o755);
  writeFileSync(join(ca, 'ca.pem'), docker('exec', 'marineris-caddy', 'cat', '/data/caddy/pki/authorities/local/root.crt'));
  removeApp();
  // The image that builds the UI: pinned and kept up to date there.
  const image = /node:\S+@sha256:[0-9a-f]+/.exec(readFileSync(here('../../../Dockerfile'), 'utf8'))[0];
  docker('run', '-d', '--name', NAME, '--network', 'marineris-apps', '--user', '65532:65532', '--read-only', '--cap-drop', 'ALL',
    '-v', `${here('oidc-app/app.mjs')}:/app.mjs:ro`, '-v', `${ca}:/ca:ro`,
    '-e', 'NODE_EXTRA_CA_CERTS=/ca/ca.pem', '-e', `ISSUER=${client.issuer}`, '-e', `BASE_URL=${APP}`,
    '-e', `CLIENT_ID=${client.client_id}`, '-e', `CLIENT_SECRET=${client.client_secret}`, image, 'node', '/app.mjs');

  const page = await (await browser.newContext()).newPage();
  await waitServed(page, APP, async (p, res) => res?.status() === 200);
  await page.context().close();
});

// The suite's other files find the stack as it was, without clients.
test.afterAll(async () => {
  removeApp();
  if (ca) rmSync(ca, { recursive: true });
  const { ctx, call } = await ownerAPI();
  await call('POST', '/api/auth/reauth', { password: PASSWORD, code: await freshCode(owner.secret) });
  if (client) await call('DELETE', `/api/oidc-clients/${client.id}`);
  if (route) await call('DELETE', `/api/routes/${route.id}`);
  await ctx.dispose();
});

// Signs the Owner in to the app, up to where the portal sends them. The app's
// container has just started, and Chromium drops what it is loading when the
// network interfaces of this computer change: the password may be typed twice.
async function signIn(page) {
  await expect(async () => {
    await openSignIn(page, `${APP}/login`);
    await autheliaFirstFactor(page, 'admin', PASSWORD);
    await expect(page.locator('#one-time-password-method')).toBeVisible({ timeout: 10_000 });
  }).toPass({ timeout: 2 * 60_000 });
  await autheliaSecondFactor(page, owner.secret);
}

// Who the app says is signed in.
const whoami = async (page) => JSON.parse(await page.locator('body').textContent());

test('the portal answers on the apps network under its own name', () => {
  expect(client.issuer).toBe(PORTAL);
  const names = caddyNames();
  expect(names).toEqual(expect.arrayContaining([...before.names, `auth.${DOMAIN}`]));
  expect(names).toHaveLength(before.names.length + 1);
  expect(startedAt()).toBe(before.started);
});

test('a User signs in to the app, consents once, and is not asked again', async ({ browser }) => {
  const page = await (await browser.newContext()).newPage();
  await signIn(page);

  // Authelia asks, naming the app, and remembers the answer when told to.
  await expect(page.getByText('Test app')).toBeVisible();
  await page.getByRole('switch', { name: 'Remember Consent' }).click();
  await page.getByRole('button', { name: 'Accept' }).click();
  await page.waitForURL(`${APP}/`);
  const { user, idToken } = await whoami(page);
  expect(user).toMatchObject({ preferred_username: 'admin', name: 'admin', email: 'e2e@example.com', email_verified: true, groups: ['admins'] });
  expect(idToken.sub).toBe(user.sub);

  // Again in the same browser, then in another one: straight back to the app.
  await page.goto(`${APP}/login`);
  await page.waitForURL(`${APP}/`);
  const other = await (await browser.newContext()).newPage();
  await signIn(other);
  await other.waitForURL(`${APP}/`);
  expect((await whoami(other)).user.sub).toBe(user.sub);

  // An address that is not one of the client's: the User stays on the portal.
  await other.goto(`${APP}/login?callback=/elsewhere`);
  await expect(other.getByText("does not match any of the OAuth 2.0 Client's pre-registered", { exact: false })).toBeVisible();
  expect(other.url().startsWith(PORTAL)).toBe(true);
  await page.context().close();
  await other.context().close();
});
