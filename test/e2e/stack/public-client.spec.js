// The same app as a Public client that keeps its Users signed in (refresh
// tokens), on the real stack (playwright.stack.config.js). See oidc.js.
import { test, expect, PORTAL, autheliaFirstFactor, newUser, openSignIn, ownerAPI, waitServed } from './helpers.js';
import { APP, LEA, accept, signIn, startApp, stopApp, whoami } from './oidc.js';

test.describe.configure({ mode: 'serial' });

let publicClient;
let other;
let lea; // the secret of LEA's authenticator

test.beforeAll(async ({ browser }) => {
  test.setTimeout(10 * 60_000);
  await startApp(browser, async (call, domain) => {
    lea = await newUser(browser, call, LEA);
    publicClient = await call('POST', '/api/oidc-clients', {
      client_id: 'e2e-public', name: 'Test phone app', domain_id: domain.id, callback_addresses: [`${APP}/callback`],
      auth: 'authelia', public: true, id_token_claims: true, refresh_tokens: true,
    });
    // Without a client that is on, the portal has no OIDC provider at all:
    // another one stays on while this one is turned off.
    other = await call('POST', '/api/oidc-clients', {
      client_id: 'e2e-other', name: 'Another app', domain_id: domain.id, callback_addresses: [`${APP}/other`], auth: 'authelia',
    });
    return publicClient;
  });
});

test.afterAll(() => stopApp(publicClient, other));

test('a Public client signs in with PKCE only, and keeps its User signed in', async ({ browser }) => {
  expect(publicClient).not.toHaveProperty('client_secret');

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
