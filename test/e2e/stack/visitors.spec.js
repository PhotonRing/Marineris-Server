// The Hub opened to people who are not signed in, on the real stack
// (playwright.stack.config.js): what they see without signing in, and the way
// to the full Hub through Authelia.
import { test, expect } from '@playwright/test';
import { DOMAIN, PASSWORD, PORTAL, UI, autheliaSignIn, freshCode, openSignIn, owner, ownerAPI, waitServed } from './helpers.js';

test.describe.configure({ mode: 'serial' });

const made = [];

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
