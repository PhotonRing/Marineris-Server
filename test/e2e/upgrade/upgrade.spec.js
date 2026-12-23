// Upgrades the running stack to this checkout, as an Administrator does: a new
// compose file and new images, on the same data. Run by test/upgrade/run.sh.
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { DOMAIN, HELLO, PASSWORD, UI, autheliaSignIn, expect, openSignIn, owner, ownerAPI, test, waitServed } from '../stack/helpers.js';

const demo = fileURLToPath(new URL('../../../deploy/demo/demo.sh', import.meta.url));
const image = () => execFileSync('docker', ['inspect', '-f', '{{.Image}}', 'marineris'], { encoding: 'utf8' }).trim();

// What a route is, in the fields every version has.
const routes = async (call) => (await call('GET', '/api/routes'))
  .map(({ name, host, kind, auth, enabled }) => ({ name, host, kind, auth, enabled }));

test('an upgrade keeps the routes, the settings and the open sessions', async ({ browser }) => {
  let { ctx, call } = await ownerAPI();
  for (const [name, auth] of [['hello', 'authelia'], ['open', 'none']]) {
    await call('POST', '/api/routes', { name, host: `${name}.${DOMAIN}`, kind: 'container', target: { container: 'demo-hello', port: 80 }, auth, enabled: true });
  }
  const before = { image: image(), routes: await routes(call), settings: await call('GET', '/api/settings') };
  await ctx.dispose();
  const page = await (await browser.newContext()).newPage();
  await openSignIn(page, UI);
  await autheliaSignIn(page, 'admin', PASSWORD, owner.secret);
  await expect(page.getByRole('button', { name: 'Log out' })).toBeVisible();

  execFileSync(demo, ['up'], { stdio: ['ignore', 'ignore', 'inherit'] });
  expect(image()).not.toBe(before.image);

  ({ ctx, call } = await ownerAPI());
  expect(await routes(call)).toEqual(before.routes);
  // Settings may be added, not changed.
  expect(await call('GET', '/api/settings')).toMatchObject(before.settings);
  await ctx.dispose();
  const greets = (name) => async (p) => (await p.locator('body').textContent()).includes(`Signed in as: ${name}`);
  await waitServed(page, HELLO, greets('admin'));
  await waitServed(page, `https://open.${DOMAIN}/`, greets(''));
  await waitServed(page, `${UI}/hub`, (p) => p.getByRole('button', { name: 'Log out' }).waitFor({ timeout: 10_000 }).then(() => true, () => false));
  await page.context().close();
});
