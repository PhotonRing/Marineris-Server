// Shared by the trials (see README.md).
import { createRequire } from 'node:module';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { homedir } from 'node:os';

const require = createRequire(new URL('../e2e/package.json', import.meta.url));
export const { chromium, expect, request } = require('@playwright/test');
const { totp } = await import('../e2e/tests/helpers.js');

export const here = new URL('.', import.meta.url).pathname;
const OUT = `${here}out/`; // screenshots, logs and state: ignored by git
mkdirSync(`${OUT}shots`, { recursive: true });
export const LOCAL = 'http://localhost:8081';
export const DOMAIN = 'mars.test';
export const PORTAL = `https://auth.${DOMAIN}`;
export const CA_DIR = `${homedir()}/.marineris-trial/ca`;

const FILE = `${OUT}state.json`; // test passwords and keys
export const state = existsSync(FILE) ? JSON.parse(readFileSync(FILE, 'utf8')) : { used: {}, users: {} };
export const keep = () => writeFileSync(FILE, JSON.stringify(state, null, 2));
export const docker = (...args) => execFileSync('docker', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// A code is accepted once: wait for the next one when it was used.
export async function code(secret) {
  for (;;) {
    const step = Math.floor(Date.now() / 30000);
    if (state.used[secret] !== step) { state.used[secret] = step; keep(); return totp(secret); }
    await sleep(30_500 - (Date.now() % 30_000));
  }
}

export async function launch() {
  return chromium.launch({ args: [`--host-resolver-rules=MAP *.${DOMAIN} 127.0.0.1, MAP ${DOMAIN} 127.0.0.1`] });
}
export const context = (browser, more = {}) => browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1280, height: 900 }, ...more });

// The Owner's API on the local listener.
export async function api() {
  const ctx = await request.newContext({ baseURL: LOCAL, extraHTTPHeaders: { Origin: LOCAL } });
  let csrf = '';
  const call = async (method, path, data) => {
    const res = await ctx.fetch(path, { method, data, headers: csrf ? { 'X-CSRF-Token': csrf } : {}, timeout: 10 * 60_000 });
    const body = await res.json().catch(() => ({}));
    if (!res.ok()) throw new Error(`${method} ${path}: HTTP ${res.status()}: ${JSON.stringify(body)}`);
    if (body.csrf_token) csrf = body.csrf_token;
    return body;
  };
  const admin = state.users.admin;
  if (admin) {
    const { mfa_token } = await call('POST', '/api/auth/login', { username: 'admin', password: admin.password });
    await call('POST', '/api/auth/login/mfa', { mfa_token, code: await code(admin.secret) });
    await call('GET', '/api/auth/session');
  }
  return { call, ctx, cookies: async () => (await ctx.storageState()).cookies };
}

export async function served(page, url, check, timeout = 3 * 60_000) {
  const end = Date.now() + timeout;
  let last = '';
  while (Date.now() < end) {
    try {
      const res = await page.goto(url, { timeout: 15_000 });
      if (await check(page, res)) return;
      last = `HTTP ${res?.status()} at ${page.url()}`;
    } catch (e) { last = e.message; }
    await sleep(3000);
  }
  throw new Error(`${url} not served as expected: ${last}`);
}

// On the portal: password, then a code. An open session skips them.
export async function portal(page, who) {
  const u = state.users[who];
  await page.getByRole('textbox', { name: 'Username' }).fill(who);
  await page.getByRole('textbox', { name: 'Password' }).fill(u.password);
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  const otp = page.locator('#one-time-password-method input').first();
  const refused = page.waitForURL((x) => x.search.includes('access_denied'), { timeout: 30_000 }).then(() => 'refused', () => '');
  const first = await Promise.race([otp.waitFor({ timeout: 30_000 }).then(() => 'code', () => ''), refused]);
  if (first !== 'code') return first;
  await otp.click();
  await page.keyboard.type(await code(u.secret));
  return 'code';
}
export async function consent(page, remember = true) {
  const accept = page.getByRole('button', { name: 'Accept' });
  await accept.waitFor({ timeout: 30_000 });
  if (remember) await page.getByRole('switch', { name: 'Remember Consent' }).click();
  await accept.click();
}

// Prints what was seen; a wrong one makes the trial fail once it is over.
export function check(ok, what) {
  console.log(ok ? 'ok  ' : 'FAIL', what);
  if (!ok) process.exitCode = 1;
}

let app = 'app';
export const forApp = (name) => { app = name; };
export async function shot(page, name) {
  await page.screenshot({ path: `${OUT}shots/${app}-${name}.png` });
}

// Creates the route and the client as an Administrator would, in the page, from
// the preset, and reads back what the page says to paste.
export async function createClient(browser, { preset, id, container, port, allow = ['crew', 'admin'] }) {
  const { call, cookies } = await api();
  const host = `${id}.${DOMAIN}`;
  let route = (await call('GET', '/api/routes')).find((r) => r.host === host);
  route ??= await call('POST', '/api/routes', { name: id, host, kind: 'container', target: { container, port }, auth: 'none', enabled: true });
  const old = (await call('GET', '/api/oidc-clients')).find((c) => c.route?.id === route.id);
  if (old) { await call('POST', '/api/auth/reauth', { password: state.users.admin.password, code: await code(state.users.admin.secret) }); await call('DELETE', `/api/oidc-clients/${old.id}`); }

  const ctx = await context(browser);
  await ctx.addCookies(await cookies());
  const page = await ctx.newPage();
  await page.goto(`${LOCAL}/oidc-clients`);
  await page.getByRole('button', { name: 'New client' }).click();
  await page.getByLabel('Preset').selectOption(preset);
  await page.getByLabel('Route of the app').selectOption(String(route.id));
  await page.getByLabel('Who may sign in').selectOption('restricted');
  const pick = page.getByRole('combobox', { name: 'Allow-list' });
  for (const name of allow) { await pick.fill(name); await page.getByRole('option', { name }).first().click(); }
  await shot(page, '1-form');
  await page.getByRole('button', { name: 'Create client' }).click();
  const again = page.getByRole('dialog').filter({ hasText: "Confirm it's you" });
  const setUp = page.getByRole('dialog').filter({ hasText: 'Copy the Client secret now' });
  await again.or(setUp).first().waitFor({ timeout: 60_000 });
  if (await again.isVisible()) {
    await again.getByLabel('Password').fill(state.users.admin.password);
    await again.getByLabel('Authenticator code').fill(await code(state.users.admin.secret));
    await again.getByRole('button', { name: 'Confirm' }).click();
  }
  await setUp.waitFor({ timeout: 120_000 });
  const steps = await setUp.locator('ol > li').evaluateAll((all) => all.map((li) => ({
    title: li.querySelector('h3').textContent, text: li.querySelector('p')?.textContent ?? '',
    fields: Object.fromEntries([...li.querySelectorAll('.field')].map((f) => [f.querySelector('label').textContent, f.querySelector('input').value])),
  })));
  await shot(page, '2-instructions');
  await ctx.close();
  state[id] = { steps }; keep();
  return { steps, url: `https://${host}` };
}
export const step = (steps, title) => {
  const s = steps.find((x) => x.title === title);
  if (!s) throw new Error(`no step “${title}” among ${steps.map((x) => x.title).join(' | ')}`);
  return s.fields;
};

// Values are pasted in single quotes, as the page says for a compose file.
export const yaml = (env, indent = '      ') => Object.entries(env).map(([k, v]) => `${indent}${k}: '${v}'`).join('\n');

export async function deploy(name, compose) {
  const { call } = await api();
  const full = `trial-${name}`;
  const old = (await call('GET', '/api/stacks')).some?.((s) => s.name === full) || (await call('GET', '/api/stacks')).stacks?.some((s) => s.name === full);
  if (old) {
    const s = await call('GET', `/api/stacks/${full}`);
    await call('PUT', `/api/stacks/${full}`, { compose, env: '', version: s.version });
  } else await call('POST', '/api/stacks', { name: full, compose });
  await call('POST', `/api/stacks/${full}/deploy`);
}
