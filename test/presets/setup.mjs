// First-run setup, the domain, and the Users of the trials.
import { api, code, context, docker, DOMAIN, expect, keep, launch, served, state } from './lib.mjs';
const again = process.argv[2] === 'users'; // the setup went through, the Users did not
if (!again) { state.users = {}; state.used = {}; }
const { call, ctx } = await api();
const password = 'Valles-Marineris-Trial-2026!';
if (!again) {
const token = [...docker('logs', 'marineris').matchAll(/"setup_token":"([A-Za-z0-9_-]+)"/g)].pop()[1];
const { totp_secret: secret } = await call('POST', '/api/setup/begin', { setup_token: token, username: 'admin' });
await call('POST', '/api/setup/finish', { setup_token: token, username: 'admin', password, totp_code: await code(secret), acme_email: `owner@${DOMAIN}` });
state.users.admin = { password, secret }; keep();
const settings = await call('GET', '/api/settings');
delete settings.setup_complete;
await call('PUT', '/api/settings', { ...settings, acme_directory: 'https://pebble:14000/dir', acme_trusted_root_file: '/it-certs/root.pem' });
await call('POST', '/api/crowdsec/disable');
await call('POST', '/api/domains', { name: DOMAIN });
await call('PUT', '/api/settings', { ...(({ setup_complete, ...x }) => x)(await call('GET', '/api/settings')), ui_host: DOMAIN, ui_protect_with_authelia: true });
await call('POST', '/api/groups', { name: 'crew' });
}
const { secret } = state.users.admin;
await call('POST', '/api/auth/reauth', { password, code: await code(secret) });
for (const l of await call('GET', '/api/links')) await call('DELETE', `/api/links/${l.id}`);
const browser = await launch();
const users = ["lea", "noa", "marc", "tom", "ada"];
for (const [username, display_name, email, groups] of [
  ['lea', 'Léa Moreau', `lea@${DOMAIN}`, ['crew']],
  ['noa', 'Noa Petit', '', ['crew']], // no e-mail
  ['marc', 'Marc Roux', `marc@${DOMAIN}`, []], // off the Allow-lists
  ['tom', 'Tom Garnier', `tom@${DOMAIN}`, ['crew']], // has an account in the app already
  ['ada', 'Ada Blanc', `ada@${DOMAIN}`, ['crew']], // an Administrator who is not the Owner
]) {
  if (state.users[username]) continue;
  const { url } = await call('POST', '/api/invites', { username, display_name, email, groups });
  const c = await context(browser);
  const page = await c.newPage();
  await served(page, url, (p) => p.getByLabel('Choose a password').waitFor({ timeout: 10_000 }).then(() => true, () => false));
  const pw = `Arsia-Mons-${users.indexOf(username)}-2026!`;
  await page.getByLabel('Choose a password').fill(pw);
  await page.getByLabel('Type it again').fill(pw);
  const s = (await page.locator('#secret').textContent()).trim();
  await page.getByLabel('Code').fill(await code(s));
  await page.getByRole('button', { name: /^Join / }).click();
  const joined = page.waitForURL((u) => !u.pathname.startsWith('/marineris-link'), { timeout: 60_000 });
  // As in test/e2e/stack/helpers.js: Chromium drops the answer when a container
  // starts or stops meanwhile. The Owner's API knows whether the User joined.
  const lost = page.getByRole('status').getByText('Failed to fetch').waitFor({ timeout: 60_000 }).then(() =>
    expect.poll(async () => (await call('GET', '/api/users')).map((u) => u.username), { message: 'the request to join was lost' }).toContain(username));
  await Promise.any([joined, lost])
    .catch(async (e) => { console.log(await page.locator('body').innerText()); throw e.errors[0]; });
  state.users[username] = { password: pw, secret: s, email, display_name }; keep();
  await c.close();
  console.log('joined', username);
}
// Administrator: only the Owner makes one.
const ada = (await call('GET', '/api/users')).find((u) => u.username === 'ada');
await call('PUT', `/api/groups/admins/members/${ada.id}`);
await browser.close(); await ctx.dispose();
