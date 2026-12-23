// The app that signs people in through Marineris, shared by oidc.spec.js and
// public-client.spec.js:
// oidc-app/app.mjs runs in a container that is only on the apps network, so its
// requests to the portal go through the aliases Marineris gives Caddy, and
// trust only the stack's own CA.
import { execFileSync } from 'node:child_process';
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, DOMAIN, PASSWORD, autheliaFirstFactor, autheliaSecondFactor, freshCode, openSignIn, owner, ownerAPI, waitServed } from './helpers.js';

const NAME = 'e2e-oidc-app';
export const LEA = { username: 'lea', password: 'Arsia-Mons-E2E-2026!' };
export const APP = `https://app.${DOMAIN}`;
const here = (path) => fileURLToPath(new URL(path, import.meta.url));
export const docker = (...args) => execFileSync('docker', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
const removeApp = () => docker('rm', '-f', NAME);

let ca = ''; // folder with the certificate of Caddy's local CA
let route;

export const reauth = async (call) => call('POST', '/api/auth/reauth', { password: PASSWORD, code: await freshCode(owner.secret) });

// Runs the app, or runs it again, as the client c: only the creation of a
// client and the replacement of its secret answer with the secret.
export async function runApp(browser, c) {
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

// Makes the app's route, and calls arrange with the Owner's API client after a
// step-up and the domain: it returns the client the app then runs as.
export async function startApp(browser, arrange) {
  const { ctx, call } = await ownerAPI();
  const domain = (await call('GET', '/api/domains')).find((d) => d.name === DOMAIN);
  route = await call('POST', '/api/routes', {
    name: 'app', host: `app.${DOMAIN}`, kind: 'container', target: { container: NAME, port: 3000 }, auth: 'none', enabled: true,
  });
  await reauth(call);
  const client = await arrange(call, domain);
  await ctx.dispose();

  ca = mkdtempSync(join(tmpdir(), 'marineris-e2e-ca-'));
  chmodSync(ca, 0o755);
  writeFileSync(join(ca, 'ca.pem'), docker('exec', 'marineris-caddy', 'cat', '/data/caddy/pki/authorities/local/root.crt'));
  await runApp(browser, client);
}

// The suite's other files find the stack as it was, without these clients.
export async function stopApp(...clients) {
  removeApp();
  if (ca) rmSync(ca, { recursive: true });
  const { ctx, call } = await ownerAPI();
  await reauth(call);
  for (const c of clients) if (c) await call('DELETE', `/api/oidc-clients/${c.id}`);
  if (route) await call('DELETE', `/api/routes/${route.id}`);
  for (const u of await call('GET', '/api/users')) if (u.username === LEA.username) await call('DELETE', `/api/users/${u.id}`);
  for (const g of await call('GET', '/api/groups')) if (g.name === 'crew') await call('DELETE', '/api/groups/crew');
  await ctx.dispose();
  ca = '';
  route = undefined;
}

// Signs someone in to the app with their password, up to where the portal sends
// them: until() waits for that. The app's container has just started, and
// Chromium drops what it is loading when the network interfaces of this computer
// change: the password may be typed twice.
export async function typePassword(page, username, password, until) {
  await expect(async () => {
    await openSignIn(page, `${APP}/login`);
    await autheliaFirstFactor(page, username, password);
    await until();
  }).toPass({ timeout: 2 * 60_000 });
}

export async function signIn(page, username = 'admin', password = PASSWORD, secret = owner.secret) {
  await typePassword(page, username, password, () => expect(page.locator('#one-time-password-method')).toBeVisible({ timeout: 10_000 }));
  await autheliaSecondFactor(page, secret);
}

// Accepts on the Consent page, up to the app, which then has its User signed in.
// Chromium may drop the way back (see typePassword): then the app is opened
// again, and the session on the portal leads straight to the page.
export async function accept(page) {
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
export const whoami = async (page) => JSON.parse(await page.locator('body').textContent());
