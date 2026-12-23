// The Hub opened to people who are not signed in, on the real stack
// (playwright.stack.config.js): what they see without signing in, and the way
// to the full Hub through Authelia.
import { test, expect } from '@playwright/test';
import { DOMAIN, PASSWORD, PORTAL, UI, autheliaSignIn, freshCode, openSignIn, owner, ownerAPI, waitServed } from './helpers.js';

test.describe.configure({ mode: 'serial' });

const made = [];
// Invited below.
const VERA = 'vera';
const VERA_PASSWORD = 'Ius-Chasma-E2E-2026!';

// Saves the general settings with the Hub open to Visitors, or not.
async function setHub(call, open) {
  await call('POST', '/api/auth/reauth', { password: PASSWORD, code: await freshCode(owner.secret) });
  const settings = await call('GET', '/api/settings');
  delete settings.setup_complete;
  await call('PUT', '/api/settings', { ...settings, hub_open_to_visitors: open });
}

test.beforeAll(async ({ browser }) => {
  test.setTimeout(10 * 60_000);
  const { ctx, call } = await ownerAPI();
  for (const [name, auth, visibility] of [['welcome', 'none', 'everyone'], ['quiet', 'none', 'users'], ['private', 'authelia', 'users']]) {
    made.push(await call('POST', '/api/routes', {
      name, host: `${name}.${DOMAIN}`, kind: 'container', target: { container: 'demo-hello', port: 80 }, auth, enabled: true, hub: { visibility },
    }));
  }
  const svg = '<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48"><circle cx="24" cy="24" r="20" fill="#e8743b"/></svg>';
  for (const r of made) await call('PUT', `/api/routes/${r.id}/icon`, { data: Buffer.from(svg).toString('base64') });
  await setHub(call, true);
  await ctx.dispose();
  const page = await (await browser.newContext()).newPage();
  await waitServed(page, UI, (p) => p.getByRole('link', { name: 'Sign in' }).waitFor({ timeout: 10_000 }).then(() => true, () => false));
  await page.context().close();
});

// The suite's other files find the stack as it was.
test.afterAll(async () => {
  const { ctx, call } = await ownerAPI();
  await setHub(call, false);
  for (const r of made) await call('DELETE', `/api/routes/${r.id}`);
  const vera = (await call('GET', '/api/users')).find((u) => u.username === VERA);
  if (vera) await call('DELETE', `/api/users/${vera.id}`);
  await ctx.dispose();
});

test('someone who is not signed in sees the apps shown to everyone, then signs in to their full Hub', async ({ browser }) => {
  const context = await browser.newContext();
  const page = await context.newPage();
  const problems = [];
  page.on('pageerror', (e) => problems.push(`pageerror: ${e.message}`));
  page.on('console', (m) => { if (['error', 'warning'].includes(m.type())) problems.push(m.text()); });
  const asked = [];
  page.on('request', (r) => asked.push(new URL(r.url()).pathname));

  // Authelia has just restarted: Chromium may still drop what it is loading
  // (ERR_NETWORK_CHANGED, see openSignIn), and the page is then opened again.
  const visit = (open) => expect(async () => {
    problems.length = asked.length = 0;
    await open();
    await expect(page.locator('a.tile')).toHaveText(['welcome'], { timeout: 3000 });
    await page.waitForLoadState('networkidle');
    expect(problems.filter((p) => p.includes('ERR_NETWORK_CHANGED'))).toEqual([]);
  }).toPass({ timeout: 20_000 });
  await visit(() => page.goto(UI));
  await expect(page.locator('a.tile')).toHaveAttribute('href', `https://welcome.${DOMAIN}/`);
  expect(asked.filter((p) => p.startsWith('/api/'))).toEqual(['/api/meta', '/api/visitors/hub', `/api/visitors/icons/${made[0].id}/image`]);
  expect(await page.locator('a.tile img').evaluateAll((all) => all.map((img) => img.naturalWidth))).toEqual([48]);
  expect(problems).toEqual([]);
  // Reloading often shows the same page: nothing it asks for has the rate limit
  // of the sign-ins (20 a minute).
  for (let i = 0; i < 25; i++) {
    await visit(() => page.reload());
    expect(problems).toEqual([]);
  }

  // Sign in: the portal, two factors, then the full Hub.
  await page.getByRole('link', { name: 'Sign in' }).click();
  await page.waitForURL((u) => u.href.startsWith(PORTAL));
  await autheliaSignIn(page, 'admin', PASSWORD, owner.secret);
  await page.waitForURL(`${UI}/hub`);
  await expect(page.getByRole('button', { name: 'Log out' })).toBeVisible();
  for (const name of ['welcome', 'quiet', 'private']) await expect(page.locator('a.tile', { hasText: name })).toBeVisible();

  // Signed in, the home page is the full Hub.
  problems.length = 0;
  await page.goto(UI);
  await expect(page.locator('a.tile', { hasText: 'private' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Sign in' })).toHaveCount(0);
  expect(problems).toEqual([]);
  await context.close();
});

test('another page goes straight to the sign-in, then opens', async ({ browser }) => {
  const context = await browser.newContext();
  const page = await context.newPage();
  await openSignIn(page, `${UI}/settings`);
  await autheliaSignIn(page, 'admin', PASSWORD, owner.secret);
  await page.waitForURL(`${UI}/settings`);
  await expect(page.getByRole('heading', { name: 'Settings', exact: true })).toBeVisible();
  await context.close();
});

test("a link ends on the sign-in then the full Hub, and logging out on the Visitors' Hub", async ({ browser }) => {
  const { ctx, call } = await ownerAPI();
  await call('POST', '/api/auth/reauth', { password: PASSWORD, code: await freshCode(owner.secret) });
  const { url } = await call('POST', '/api/invites', { username: VERA });
  await ctx.dispose();

  const context = await browser.newContext();
  const page = await context.newPage();
  const problems = [];
  page.on('pageerror', (e) => problems.push(`pageerror: ${e.message}`));
  page.on('console', (m) => { if (['error', 'warning'].includes(m.type())) problems.push(m.text()); });
  const asked = [];
  page.on('request', (r) => asked.push(new URL(r.url()).pathname));
  const signedIn = () => expect(page.getByRole('button', { name: 'Log out', exact: true })).toBeVisible();
  const atPortal = () => page.waitForURL((u) => u.href.startsWith(PORTAL) && !u.pathname.startsWith('/marineris-link'), { timeout: 60_000 });

  await waitServed(page, url, (p) => p.getByLabel('Choose a password').waitFor({ timeout: 10_000 }).then(() => true, () => false));
  await page.getByLabel('Choose a password').fill(VERA_PASSWORD);
  await page.getByLabel('Type it again').fill(VERA_PASSWORD);
  const secret = (await page.locator('#secret').textContent()).trim();
  await page.getByLabel('Code').fill(await freshCode(secret));
  await page.getByRole('button', { name: /^Join / }).click();
  await atPortal();
  await autheliaSignIn(page, VERA, VERA_PASSWORD, secret);
  await page.waitForURL((u) => u.hostname === DOMAIN);
  await signedIn();
  await expect(page.locator('a.tile', { hasText: 'private' })).toBeVisible();

  // Signed in, "/" does not even ask for the Visitors' Hub.
  problems.length = asked.length = 0;
  await page.goto(`${UI}/`);
  await signedIn();
  expect(asked).not.toContain('/api/visitors/hub');

  await page.getByRole('button', { name: 'Log out', exact: true }).click();
  await page.waitForURL(`${UI}/`, { timeout: 30_000 });
  await expect(page.getByRole('link', { name: 'Sign in', exact: true })).toBeVisible();
  await expect(page.locator('a.tile')).toHaveText(['welcome']);
  expect(problems).toEqual([]);

  // Signed in through another app, "/" is the full Hub at once.
  await page.goto(`https://private.${DOMAIN}/`);
  await atPortal();
  await autheliaSignIn(page, VERA, VERA_PASSWORD, secret);
  await page.waitForURL(`https://private.${DOMAIN}/`);
  asked.length = 0;
  await page.goto(`${UI}/`);
  await signedIn();
  expect(asked).not.toContain('/api/visitors/hub');

  // The session ends while a page is open: the sign-in, then the page asked for.
  await context.clearCookies();
  await page.getByRole('link', { name: 'Account', exact: true }).click();
  await atPortal();
  await autheliaSignIn(page, VERA, VERA_PASSWORD, secret);
  await page.waitForURL(`${UI}/account`);
  await signedIn();
  await context.close();
});
