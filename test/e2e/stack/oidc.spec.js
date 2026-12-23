// An app that signs people in through Marineris, on the real stack
// (playwright.stack.config.js), as a client with a secret. See oidc.js.
// It runs before public-client.spec.js (files run in the order of their names):
// it needs a stack where no client has given Caddy the portal's name yet.
import { test, expect, DOMAIN, PASSWORD, PORTAL, newUser, ownerAPI, waitServed } from './helpers.js';
import { APP, LEA, accept, docker, reauth, runApp, signIn, startApp, stopApp, typePassword, whoami } from './oidc.js';

test.describe.configure({ mode: 'serial' });

const caddyNames = () => JSON.parse(docker('inspect', '-f', '{{json (index .NetworkSettings.Networks "marineris-apps").Aliases}}', 'marineris-caddy'));
const startedAt = () => docker('inspect', '-f', '{{.State.StartedAt}}', 'marineris-caddy');

let client;
let before;

test.beforeAll(async ({ browser }) => {
  test.setTimeout(10 * 60_000);
  before = { names: caddyNames(), started: startedAt() };
  await startApp(browser, async (call, domain) => {
    client = await call('POST', '/api/oidc-clients', {
      // A dot: Authelia's own names for settings have some too.
      client_id: 'e2e.app', name: 'Test app', domain_id: domain.id, callback_addresses: [`${APP}/callback`], auth: 'authelia',
    });
    return client;
  });
});

test.afterAll(() => stopApp(client));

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
  const lea = await newUser(browser, call, { ...LEA, groups: ['crew'] });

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
