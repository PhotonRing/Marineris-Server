// Before the tests of the real stack, through the API (not under test):
// first-run setup, the demo's domain, the UI behind Authelia. The tests find
// the Owner in helpers.js.
import { DOMAIN, PASSWORD, freshCode, ownerAPI, setupToken } from './helpers.js';

export default async function setup() {
  const { ctx, call } = await ownerAPI();
  const token = setupToken();
  const { totp_secret: secret } = await call('POST', '/api/setup/begin', { setup_token: token, username: 'admin' });
  const code = await freshCode(secret);
  const step = Math.floor(Date.now() / 30000);
  await call('POST', '/api/setup/finish', {
    setup_token: token, username: 'admin', password: PASSWORD, totp_code: code, acme_email: 'e2e@example.com',
  });
  await call('POST', '/api/domains', { name: DOMAIN });
  const settings = await call('GET', '/api/settings');
  delete settings.setup_complete;
  await call('PUT', '/api/settings', { ...settings, ui_host: DOMAIN, ui_protect_with_authelia: true });
  // Handed to the processes that run the tests.
  process.env.STACK_OWNER = JSON.stringify({ secret, step, cookies: (await ctx.storageState()).cookies });
  await ctx.dispose();
}
