// The Hub open to people who are not signed in, without Authelia in front of
// the web interface (behind it: ../stack/visitors.spec.js).
import path from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { expect } from '@playwright/test';
import { totp } from './helpers.js';

const UI = 'https://home.example.com';
const PORTAL = 'https://auth.example.com';
const NAME = 'dave';
const DAVE_PASSWORD = 'Noctis-Labyrinthus-E2E-2026!';

// Saving these settings needs Caddy, which these tests do without: they are
// written to the database, which the server reads on every request.
export function serveUI(open) {
  const db = new DatabaseSync(path.join(process.cwd(), '.data', 'marineris.db'));
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    db.exec(`INSERT OR IGNORE INTO domains(name, wildcard, created_at, updated_at) VALUES ('example.com', 1, datetime('now'), datetime('now'))`);
    const { value } = db.prepare(`SELECT value FROM settings WHERE key = 'global'`).get();
    const settings = { ...JSON.parse(value), ui_host: new URL(UI).host, ui_protect_with_authelia: false, auth_subdomain: 'auth', hub_open_to_visitors: open };
    db.prepare(`UPDATE settings SET value = ? WHERE key = 'global'`).run(JSON.stringify(settings));
  } finally {
    db.close();
  }
}

// A browser that finds both hosts on the public listener, as through Caddy.
async function visitor(browser, edge) {
  const context = await browser.newContext();
  await context.route((u) => [UI, PORTAL].includes(u.origin), async (route) => {
    const u = new URL(route.request().url());
    const response = await route.fetch({ url: edge + u.pathname + u.search, maxRedirects: 0 });
    await route.fulfill({ response });
  });
  const page = await context.newPage();
  const problems = [];
  const asked = [];
  page.on('pageerror', (e) => problems.push(`pageerror: ${e.message}`));
  page.on('console', (m) => { if (['error', 'warning'].includes(m.type())) problems.push(m.text()); });
  page.on('request', (r) => asked.push(new URL(r.url()).pathname));
  return { context, page, problems, asked };
}

const visitorsHub = async (page) => {
  await expect(page.getByRole('link', { name: 'Sign in', exact: true })).toBeVisible();
  await expect(page.getByText('No apps to show here. Sign in to see yours.')).toBeVisible();
};
const signInPage = (page) => expect(page.getByLabel('Username')).toBeVisible();
const fullHub = (page) => expect(page.getByRole('button', { name: 'Log out', exact: true })).toBeVisible();

// owner is a page signed in as the Owner on the local listener.
export async function visitorsWithoutAuthelia(browser, owner, edge) {
  serveUI(true);
  const { csrf_token: csrf } = await (await owner.request.get('/api/auth/session')).json();
  const invited = await owner.request.post('/api/invites', {
    data: { username: NAME }, headers: { 'X-CSRF-Token': csrf, Origin: new URL(owner.url()).origin },
  });
  expect(invited.status()).toBe(200);
  const { url } = await invited.json();

  // An Invite ends on the sign-in, not on the Visitors' Hub. Without Authelia's
  // container, the page says that the sign-in is not ready, with a link.
  const { context, page, problems, asked } = await visitor(browser, edge);
  await page.goto(url);
  await page.getByLabel('Choose a password').fill(DAVE_PASSWORD);
  await page.getByLabel('Type it again').fill(DAVE_PASSWORD);
  const secret = (await page.locator('#secret').textContent()).trim();
  await page.getByLabel('Code').fill(totp(secret));
  await page.getByRole('button', { name: /^Join / }).click();
  await page.getByRole('link', { name: 'Go to the sign-in' }).click({ timeout: 30_000 });
  await page.waitForURL(`${UI}/hub`);
  await signInPage(page);

  // The Visitors' Hub, as often as it is reloaded: 20 requests a minute are
  // allowed under /api/auth/, and it makes none.
  problems.length = 0;
  await page.goto(`${UI}/`);
  await visitorsHub(page);
  asked.length = 0;
  for (let i = 0; i < 25; i++) {
    await page.reload();
    await visitorsHub(page);
  }
  expect([...new Set(asked.filter((p) => p.startsWith('/api/')))]).toEqual(['/api/meta', '/api/visitors/hub']);

  // A custom brand comes from the Visitors' addresses only.
  const logo = '/api/branding/logo';
  const headers = { 'X-CSRF-Token': csrf, Origin: new URL(owner.url()).origin };
  const svg = Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><rect width="64" height="64"/></svg>').toString('base64');
  expect((await owner.request.put(logo, { data: { data: svg }, headers })).status()).toBe(200);
  asked.length = 0;
  await page.reload();
  await visitorsHub(page);
  await expect(page.locator('.brand img')).toHaveAttribute('src', /^\/api\/visitors\/brand\/logo\?v=/);
  await page.waitForLoadState('networkidle');
  expect([...new Set(asked.filter((p) => p.startsWith('/api/')))].sort()).toEqual(['/api/meta', '/api/visitors/brand/logo', '/api/visitors/hub']);
  expect((await owner.request.delete(logo, { headers })).status()).toBe(200);

  // Sign in: Marineris's own page, then the full Hub.
  await page.getByRole('link', { name: 'Sign in', exact: true }).click();
  await page.waitForURL(`${UI}/hub`);
  await signIn(page, secret);
  await fullHub(page);
  expect(new URL(page.url()).pathname).toBe('/hub');

  // Signed in, "/" is the full Hub; the Visitors' one is not even asked for.
  asked.length = 0;
  await page.goto(`${UI}/`);
  await fullHub(page);
  expect(asked).not.toContain('/api/visitors/hub');

  // Logging out, from any page, arrives on the Visitors' Hub.
  await page.getByRole('link', { name: 'Account', exact: true }).click();
  await page.getByRole('link', { name: 'Hub', exact: true }).click();
  await page.getByRole('button', { name: 'Log out', exact: true }).click();
  await visitorsHub(page);
  expect(new URL(page.url()).pathname).toBe('/');
  // Going back to a page of before asks for the sign-in.
  await page.goBack();
  expect(new URL(page.url()).pathname).toBe('/account');
  await signInPage(page);

  // Another page asks for the sign-in too, then opens.
  for (const p of ['/settings', '/account']) {
    await page.goto(UI + p);
    await signInPage(page);
  }
  expect(problems).toEqual([]);
  await signIn(page, secret);
  await expect(page.getByRole('heading', { level: 1, name: 'Account' })).toBeVisible();

  // The session ends while a page is open: the sign-in, on that page.
  await context.clearCookies();
  await page.getByRole('link', { name: 'Hub', exact: true }).click();
  await signInPage(page);
  expect(new URL(page.url()).pathname).toBe('/hub');

  // The local listener never shows it.
  const local = await browser.newContext();
  const breakGlass = await local.newPage();
  await breakGlass.goto('/');
  await signInPage(breakGlass);
  await local.close();

  // Closed: "/" is the sign-in, as before.
  serveUI(false);
  await page.goto(`${UI}/`);
  await signInPage(page);
  await context.close();
}

async function signIn(page, secret) {
  await page.getByLabel('Username').fill(NAME);
  await page.getByLabel('Password').fill(DAVE_PASSWORD);
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByLabel('Authenticator code').fill(freshCode(secret));
  await page.getByRole('button', { name: 'Sign in' }).click();
}

// A code works once: forget the last one instead of waiting for the next.
function freshCode(secret) {
  const db = new DatabaseSync(path.join(process.cwd(), '.data', 'marineris.db'));
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    db.prepare('UPDATE users SET totp_last_step = 0 WHERE username = ?').run(NAME);
  } finally {
    db.close();
  }
  return totp(secret);
}

// page is signed in, and the portal starts to answer its requests as when the
// session ends there: with a redirect. The browser then loads a page, which
// would lead to the portal and back; here it only opens.
export async function portalInFront(page) {
  const loads = async (what, act) => {
    await page.route('**/api/**', (r) => r.fulfill({ status: 302, headers: { Location: `${PORTAL}/` } }));
    const load = page.waitForRequest((r) => r.isNavigationRequest());
    await act();
    expect(new URL((await load).url()).pathname).toBe(what);
    await page.unrouteAll({ behavior: 'ignoreErrors' });
  };
  await page.goto('/account');
  await fullHub(page);
  await loads('/users', () => page.getByRole('link', { name: 'Users', exact: true }).click({ noWaitAfter: true }));
  // "/" may be open to people who are not signed in: the page it shows is
  // loaded instead. The Hub asks for its figures by itself.
  await page.goto('/');
  await fullHub(page);
  await loads('/hub', () => {});
}
