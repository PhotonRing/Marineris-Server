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
import { DOMAIN, PASSWORD, PORTAL, autheliaFirstFactor, autheliaSecondFactor, freshCode, newUser, openSignIn, owner, ownerAPI, waitServed } from './helpers.js';

test.describe.configure({ mode: 'serial' });

const NAME = 'e2e-oidc-app';
const LEA = { username: 'lea', password: 'Arsia-Mons-E2E-2026!', groups: ['crew'] };
const APP = `https://app.${DOMAIN}`;
const here = (path) => fileURLToPath(new URL(path, import.meta.url));
const docker = (...args) => execFileSync('docker', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
const removeApp = () => docker('rm', '-f', NAME);
const caddyNames = () => JSON.parse(docker('inspect', '-f', '{{json (index .NetworkSettings.Networks "marineris-apps").Aliases}}', 'marineris-caddy'));
const startedAt = () => docker('inspect', '-f', '{{.State.StartedAt}}', 'marineris-caddy');

let ca = ''; // folder with the certificate of Caddy's local CA
let client;
let publicClient;
let domain;
let route;
let lea; // the secret of LEA's authenticator
let before;

const reauth = async (call) => call('POST', '/api/auth/reauth', { password: PASSWORD, code: await freshCode(owner.secret) });

// Runs the app, or runs it again, as the client c: only the creation of a
// client and the replacement of its secret answer with the secret.
async function runApp(browser, c) {
  removeApp();
  // The image that builds the UI: pinned and kept up to date there.
  const image = /node:\S+@sha256:[0-9a-f]+/.exec(readFileSync(here('../../../Dockerfile'), 'utf8'))[0];
  docker('run', '-d', '--name', NAME, '--network', 'marineris-apps', '--user', '65532:65532', '--read-only', '--cap-drop', 'ALL',
    '-v', `${here('oidc-app/app.mjs')}:/app.mjs:ro`, '-v', `${ca}:/ca:ro`,
    '-e', 'NODE_EXTRA_CA_CERTS=/ca/ca.pem', '-e', `ISSUER=${c.issuer}`, '-e', `BASE_URL=${APP}`,
    '-e', `CLIENT_ID=${c.client_id}`, '-e', `CLIENT_SECRET=${c.client_secret ?? ''}`,
    '-e', `SCOPES=openid profile email groups${c.refresh_tokens ? ' offline_access' : ''}`, image, 'node', '/app.mjs');
  const page = await (await browser.newContext()).newPage();
  await waitServed(page, APP, async (p, res) => res?.status() === 200);
  await page.context().close();
}

test.beforeAll(async ({ browser }) => {
  test.setTimeout(10 * 60_000);
  before = { names: caddyNames(), started: startedAt() };
  const { ctx, call } = await ownerAPI();
  domain = (await call('GET', '/api/domains')).find((d) => d.name === DOMAIN);
  route = await call('POST', '/api/routes', {
    name: 'app', host: `app.${DOMAIN}`, kind: 'container', target: { container: NAME, port: 3000 }, auth: 'none', enabled: true,
  });
  await reauth(call);
  client = await call('POST', '/api/oidc-clients', {
    // A dot: Authelia's own names for settings have some too.
    client_id: 'e2e.app', name: 'Test app', domain_id: domain.id, callback_addresses: [`${APP}/callback`], auth: 'authelia',
  });
  await ctx.dispose();

  ca = mkdtempSync(join(tmpdir(), 'marineris-e2e-ca-'));
  chmodSync(ca, 0o755);
  writeFileSync(join(ca, 'ca.pem'), docker('exec', 'marineris-caddy', 'cat', '/data/caddy/pki/authorities/local/root.crt'));
  await runApp(browser, client);
});

// The suite's other files find the stack as it was, without clients.
test.afterAll(async () => {
  removeApp();
  if (ca) rmSync(ca, { recursive: true });
  const { ctx, call } = await ownerAPI();
  await reauth(call);
  for (const c of [client, publicClient]) if (c) await call('DELETE', `/api/oidc-clients/${c.id}`);
  if (route) await call('DELETE', `/api/routes/${route.id}`);
  for (const u of await call('GET', '/api/users')) if (u.username === LEA.username) await call('DELETE', `/api/users/${u.id}`);
  for (const g of await call('GET', '/api/groups')) if (g.name === 'crew') await call('DELETE', '/api/groups/crew');
  await ctx.dispose();
});

// Signs someone in to the app with their password, up to where the portal sends
// them: until() waits for that. The app's container has just started, and
// Chromium drops what it is loading when the network interfaces of this computer
// change: the password may be typed twice.
async function typePassword(page, username, password, until) {
  await expect(async () => {
    await openSignIn(page, `${APP}/login`);
    await autheliaFirstFactor(page, username, password);
    await until();
  }).toPass({ timeout: 2 * 60_000 });
}

async function signIn(page, username = 'admin', password = PASSWORD, secret = owner.secret) {
  await typePassword(page, username, password, () => expect(page.locator('#one-time-password-method')).toBeVisible({ timeout: 10_000 }));
  await autheliaSecondFactor(page, secret);
}

// Accepts on the Consent page, up to the app, which then has its User signed in.
// Chromium may drop the way back (see typePassword): then the app is opened
// again, and the session on the portal leads straight to the page.
async function accept(page) {
  let again = false;
  await expect(async () => {
    if (again) await page.goto(`${APP}/login`);
    if (again && page.url() === `${APP}/`) return; // remembered
    again = true;
    await page.getByRole('button', { name: 'Accept' }).click({ timeout: 10_000 });
    await page.waitForURL(`${APP}/`, { timeout: 20_000 });
  }).toPass({ timeout: 2 * 60_000 });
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
  await accept(page);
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

test('a replaced Client secret is refused, and the new one works', async ({ browser }) => {
  const { ctx, call } = await ownerAPI();
  await reauth(call);
  const replaced = await call('POST', `/api/oidc-clients/${client.id}/secret`);
  await ctx.dispose();
  expect(replaced.client_secret).not.toBe(client.client_secret);

  // The app still has the old one. The Consent is remembered since the test
  // before.
  const page = await (await browser.newContext()).newPage();
  await signIn(page);
  await expect(page.locator('body')).toContainText('HTTP 401');
  await expect(page.locator('body')).toContainText('invalid_client');

  await runApp(browser, replaced);
  await waitServed(page, `${APP}/login`, async (p) => p.url() === `${APP}/`);
  expect((await whoami(page)).user.preferred_username).toBe('admin');
  await page.context().close();
});

// Changes who may sign in; Authelia runs with it when the API answers.
async function restrict(list) {
  const { ctx, call } = await ownerAPI();
  await call('PUT', `/api/oidc-clients/${client.id}`, { name: client.name, domain_id: client.domain_id, auth: 'restricted', allow_list: list });
  await ctx.dispose();
}

// Someone the client does not admit, in a new browser: the portal sends them
// back to the app without signing them in, and says why.
async function expectRefused(browser, username, password) {
  const page = await (await browser.newContext()).newPage();
  await typePassword(page, username, password, () => page.waitForURL((u) => u.href.startsWith(`${APP}/callback`), { timeout: 20_000 }));
  await expect(page.locator('body')).toContainText(/error=access_denied.*The\+user\+was\+denied\+access\+to\+this\+client/);
  await page.goto(APP);
  expect(await whoami(page)).toBeNull();
  await page.context().close();
}

test('a Restricted client signs in the Users on its Allow-list only', async ({ browser }) => {
  const { ctx, call } = await ownerAPI();
  await call('POST', '/api/groups', { name: 'crew' });
  await reauth(call);
  lea = await newUser(browser, call, LEA);

  // Through a Group; the Owner is not on the list, and gets no implicit access.
  await restrict({ groups: ['crew'] });
  const page = await (await browser.newContext()).newPage();
  await signIn(page, LEA.username, LEA.password, lea);
  await accept(page);
  expect((await whoami(page)).user).toMatchObject({ preferred_username: 'lea', groups: ['crew'] });
  await page.context().close();
  await expectRefused(browser, 'admin', PASSWORD);

  // The Owner added as a User, next to the Group: either is enough.
  // Their remembered Consent went with their access: they are asked again.
  const { user } = await call('GET', '/api/auth/session');
  await restrict({ groups: ['crew'], users: [user.id] });
  const mine = await (await browser.newContext()).newPage();
  await signIn(mine);
  await accept(mine);
  expect((await whoami(mine)).user.preferred_username).toBe('admin');
  await mine.context().close();

  // The Allow-list left empty by the deletion of its Group admits nobody.
  await restrict({ groups: ['crew'] });
  await call('DELETE', '/api/groups/crew');
  await expect.poll(async () => (await call('GET', '/api/config/components/authelia/history'))[0], { timeout: 2 * 60_000 })
    .toMatchObject({ reason: 'group crew deleted', status: 'applied' });
  expect(await call('GET', `/api/oidc-clients/${client.id}`)).toMatchObject({ auth: 'restricted', allow_list: { groups: [], users: [] } });
  await ctx.dispose();
  await expectRefused(browser, LEA.username, LEA.password);
});

test('a Public client signs in with PKCE only, and keeps its User signed in', async ({ browser }) => {
  const { ctx, call } = await ownerAPI();
  await reauth(call);
  publicClient = await call('POST', '/api/oidc-clients', {
    client_id: 'e2e-public', name: 'Test phone app', domain_id: domain.id, callback_addresses: [`${APP}/callback`],
    auth: 'authelia', public: true, id_token_claims: true, refresh_tokens: true,
  });
  await ctx.dispose();
  expect(publicClient).not.toHaveProperty('client_secret');
  await runApp(browser, publicClient);

  const page = await (await browser.newContext()).newPage();
  const button = page.getByRole('button', { name: 'Accept' });
  await signIn(page);
  await expect(page.getByText('Test phone app')).toBeVisible();
  // With refresh tokens, the Consent cannot be remembered.
  await expect(button).toBeVisible();
  await expect(page.getByRole('switch', { name: 'Remember Consent' })).toHaveCount(0);
  await accept(page);
  const first = await whoami(page);
  expect(first.refreshable).toBe(true);
  expect(first.idToken).toMatchObject({ preferred_username: 'admin', name: 'admin', email: 'e2e@example.com', email_verified: true, groups: ['admins'] });

  // The refresh token works, and so does the one that replaces it.
  for (let i = 0; i < 2; i++) {
    await page.goto(`${APP}/refresh`);
    const again = await whoami(page);
    expect(again.user).toMatchObject({ sub: first.user.sub, preferred_username: 'admin' });
    expect(again.refreshable).toBe(true);
  }

  // Asked again at the next sign-in. Authelia checks PKCE after the Consent.
  await page.goto(`${APP}/login?pkce=no`);
  await button.click();
  await page.waitForURL((url) => url.href.startsWith(`${APP}/callback`));
  await expect(page.locator('body')).toContainText('error=invalid_request');
  await expect(page.locator('body')).toContainText('code_challenge');
  await page.context().close();
});

// Until Marineris says that the tokens of a User for a client are deleted.
async function accessEnded(call, username) {
  await expect.poll(async () => (await call('GET', '/api/audit')).filter((a) => a.action === 'oidc_client.access_ended').map((a) => a.details).join('\n'), { timeout: 60_000 })
    .toContain(`client ID e2e-public; tokens and Consent of User ${username} deleted`);
}

test('a disabled User is refused, and the app cannot renew their access', async ({ browser }) => {
  const page = await (await browser.newContext()).newPage();
  const mine = await (await browser.newContext()).newPage();
  for (const [p, ...who] of [[page, LEA.username, LEA.password, lea], [mine]]) {
    await signIn(p, ...who);
    await accept(p);
    await p.goto(`${APP}/refresh`);
    expect((await whoami(p)).refreshable).toBe(true);
  }

  const { ctx, call } = await ownerAPI();
  const { id } = (await call('GET', '/api/users')).find((u) => u.username === LEA.username);
  await call('POST', `/api/users/${id}/disable`);
  await accessEnded(call, LEA.username);
  await page.goto(`${APP}/refresh`);
  await expect(page.locator('body')).toContainText('HTTP 400');
  await expect(page.locator('body')).toContainText('invalid_grant');

  // Their open session on the portal is worth nothing either: back to the
  // password, which is refused.
  await openSignIn(page, `${APP}/login`);
  await autheliaFirstFactor(page, LEA.username, LEA.password);
  await expect(page.getByText('Incorrect username or password')).toBeVisible();

  // Nobody else loses anything.
  await mine.goto(`${APP}/refresh`);
  expect((await whoami(mine)).user.preferred_username).toBe('admin');

  await ctx.dispose();
  await page.context().close();
  await mine.context().close();
});

test('nobody signs in through a client that is off', async ({ browser }) => {
  const page = await (await browser.newContext()).newPage();
  await signIn(page);
  await accept(page);

  const { ctx, call } = await ownerAPI();
  await call('POST', `/api/oidc-clients/${publicClient.id}/disable`);
  // Authelia has just restarted: the browser may lose a request (openSignIn).
  await waitServed(page, `${APP}/refresh`, (p) => p.getByText('invalid_client').first().waitFor({ timeout: 10_000 }).then(() => true, () => false));
  await waitServed(page, `${APP}/login`, async (p) => p.url().startsWith(PORTAL)
    && p.getByText('invalid_client').first().waitFor({ timeout: 10_000 }).then(() => true, () => false));

  // On again, sign-ins work, but the token from before is gone.
  await call('POST', `/api/oidc-clients/${publicClient.id}/enable`);
  await ctx.dispose();
  await waitServed(page, `${APP}/refresh`, (p) => p.getByText('invalid_grant').first().waitFor({ timeout: 10_000 }).then(() => true, () => false));
  await waitServed(page, `${APP}/login`, (p) => p.getByRole('button', { name: 'Accept' }).waitFor({ timeout: 10_000 }).then(() => true, () => false));
  await accept(page);
  expect((await whoami(page)).user.preferred_username).toBe('admin');
  await page.context().close();
});
