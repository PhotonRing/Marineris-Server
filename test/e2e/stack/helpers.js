import { execFileSync } from 'node:child_process';
import { test as base, expect, request } from '@playwright/test';
import { PASSWORD, totp } from '../tests/helpers.js';

export { PASSWORD, totp, expect };

// A container that starts or stops changes the network interfaces of this
// computer, and Chromium then drops what it is loading (ERR_NETWORK_CHANGED).
// In every context of this test's browser, goto and reload try again on that
// error, and on no other. Not covered: a page reached by a click, and the files
// a page loads.
const patient = Symbol('patient');
function retryDropped(page) {
  if (page[patient]) return;
  page[patient] = true;
  for (const name of ['goto', 'reload']) {
    const open = page[name].bind(page);
    page[name] = async (...args) => {
      for (let left = 10; ; left--) {
        try {
          return await open(...args);
        } catch (err) {
          if (!left || !err.message.includes('ERR_NETWORK_CHANGED')) throw err;
          await new Promise((r) => setTimeout(r, 1000));
        }
      }
    };
  }
}

export const test = base.extend({
  browser: [async ({ browser }, use) => {
    const newContext = browser.newContext.bind(browser);
    browser.newContext = async (...args) => {
      const context = await newContext(...args);
      context.on('page', retryDropped);
      return context;
    };
    await use(browser);
    browser.newContext = newContext;
  }, { scope: 'worker' }],
});

// The demo's names (deploy/demo/demo.sh).
export const LOCAL = 'http://localhost:8081';
export const DOMAIN = 'marineris.localhost';
export const UI = `https://${DOMAIN}`;
export const PORTAL = `https://auth.${DOMAIN}`;
export const HELLO = `https://hello.${DOMAIN}/`;
export const OPS = `https://ops.${DOMAIN}/`;

// The first-run setup token, from Marineris' log (as demo.sh token does).
export function setupToken() {
  const logs = execFileSync('docker', ['logs', 'marineris'], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
  const all = [...(logs + '').matchAll(/"setup_token":"([A-Za-z0-9_-]+)"/g)];
  if (!all.length) throw new Error('no setup token in the logs of the marineris container');
  return all[all.length - 1][1];
}

// A code of the authenticator that has not been used yet: Authelia and
// Marineris refuse a code seen before, so a step whose code was used waits
// for the next one.
const used = new Map();

// The Owner made by the first-run setup (setup.js): { secret, cookies }.
export const owner = JSON.parse(process.env.STACK_OWNER ?? '{}');
if (owner.secret) used.set(owner.secret, owner.step);

export async function freshCode(secret) {
  for (;;) {
    const step = Math.floor(Date.now() / 30000);
    if (used.get(secret) !== step) {
      used.set(secret, step);
      return totp(secret);
    }
    await new Promise((r) => setTimeout(r, 30_500 - (Date.now() % 30_000)));
  }
}

// The Owner's API client on the local listener, with the CSRF token.
// Before the setup there is no Owner to be signed in as.
export async function ownerAPI() {
  const ctx = await request.newContext({
    baseURL: LOCAL, extraHTTPHeaders: { Origin: LOCAL },
    ...(owner.cookies ? { storageState: { cookies: owner.cookies, origins: [] } } : {}),
  });
  let csrf = '';
  const call = async (method, path, data) => {
    const res = await ctx.fetch(path, { method, data, headers: csrf ? { 'X-CSRF-Token': csrf } : {} });
    const body = await res.json().catch(() => ({}));
    if (!res.ok()) throw new Error(`${method} ${path}: HTTP ${res.status()}: ${JSON.stringify(body)}`);
    if (body.csrf_token) csrf = body.csrf_token;
    return body;
  };
  if (owner.cookies) await call('GET', '/api/auth/session');
  return { ctx, call };
}

// Signs in on the Authelia portal page the browser is on: password, then a
// code of the authenticator.
export async function autheliaFirstFactor(page, username, password) {
  await page.getByRole('textbox', { name: 'Username' }).fill(username);
  await page.getByRole('textbox', { name: 'Password' }).fill(password);
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
}

export async function autheliaSignIn(page, username, password, secret) {
  await autheliaFirstFactor(page, username, password);
  await autheliaSecondFactor(page, secret);
}

// Types a code of the authenticator on the portal's second-factor page.
export async function autheliaSecondFactor(page, secret) {
  const otp = page.locator('#one-time-password-method input').first();
  await expect(otp).toBeVisible();
  await otp.click();
  await page.keyboard.type(await freshCode(secret));
}

// Opens url until Caddy serves it as expected: routes and certificates take
// a moment after each change, and Authelia restarts.
export async function waitServed(page, url, check, timeout = 3 * 60_000) {
  const deadline = Date.now() + timeout;
  let last = '';
  while (Date.now() < deadline) {
    try {
      const res = await page.goto(url, { timeout: 15_000 });
      if (await check(page, res)) return;
      last = `HTTP ${res?.status()} at ${page.url()}`;
    } catch (err) {
      last = err.message;
    }
    await page.waitForTimeout(3000);
  }
  throw new Error(`${url} not served as expected: ${last}`);
}

// Opens url, which leads to Authelia's sign-in page, until that page shows.
export async function openSignIn(page, url) {
  await waitServed(page, url, async (p) =>
    p.url().startsWith(PORTAL) && p.getByRole('textbox', { name: 'Username' }).waitFor({ timeout: 10_000 }).then(() => true, () => false));
}

// Sends the form of an Invite or a Reset link with its button, until the page
// moves on to the sign-in. Chromium runs on the machine of the containers: it
// drops its requests when one of them starts or stops (net::ERR_NETWORK_CHANGED).
// The page then says so, and the form is sent again, with another code of the
// authenticator. arrived tells whether the request went through all the same.
export async function sendLink(page, button, { secret, arrived = async () => false } = {}) {
  const lost = page.getByRole('status').getByText('Failed to fetch');
  for (let left = 5; ; left--) {
    if (secret) await page.getByLabel('Code').fill(await freshCode(secret));
    await page.getByRole('button', { name: button }).click();
    const sent = await Promise.any([
      page.waitForURL((u) => !u.pathname.startsWith('/marineris-link'), { timeout: 60_000 }).then(() => true),
      lost.waitFor({ timeout: 60_000 }).then(() => false),
    ]).catch((err) => { throw err.errors[0]; });
    if (sent || await arrived()) return;
    if (!left) throw new Error('the form of the link was lost every time');
  }
}

// A new User, arranged with an Invite made by call (the Owner's API client,
// after a step-up) and accepted on the portal. Returns their authenticator's
// secret.
export async function newUser(browser, call, { username, password, groups = [] }) {
  const { url } = await call('POST', '/api/invites', { username, groups });
  const context = await browser.newContext();
  const page = await context.newPage();
  await waitServed(page, url, (p) => p.getByLabel('Choose a password').waitFor({ timeout: 10_000 }).then(() => true, () => false));
  await page.getByLabel('Choose a password').fill(password);
  await page.getByLabel('Type it again').fill(password);
  const secret = (await page.locator('#secret').textContent()).trim();
  await sendLink(page, /^Join /, {
    secret, arrived: async () => (await call('GET', '/api/users')).some((u) => u.username === username),
  });
  await context.close();
  return secret;
}
