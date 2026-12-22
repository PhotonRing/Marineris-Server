// node grafana.mjs grafana|marineris: who gives the roles (the step of that name).
import { execFileSync } from 'node:child_process';
import { check, consent, context, createClient, deploy, docker, forApp, here, launch, portal, served, shot, sleep, step, CA_DIR } from './lib.mjs';
const mode = process.argv[2] ?? 'grafana'; forApp(`grafana-${mode}`);
const g = (...a) => JSON.parse(execFileSync(`${here}grafana-api.sh`, a, { encoding: 'utf8' }));
const browser = await launch();
const { steps, url } = await createClient(browser, { preset: 'grafana', id: 'grafana', container: 'trial-grafana', port: 3000 });
const roles = step(steps, 'Choose who gives the roles');
const env = { ...step(steps, 'Set the variables') };
const [SKIP, ROLE] = ['GF_AUTH_GENERIC_OAUTH_SKIP_ORG_ROLE_SYNC', 'GF_AUTH_GENERIC_OAUTH_ROLE_ATTRIBUTE_PATH'];
if (mode === 'grafana') Object.assign(env, { [SKIP]: roles[SKIP] }, step(steps, 'Accounts')); else env[ROLE] = roles[ROLE];
try { docker('rm', '-f', '-v', 'trial-grafana'); } catch {}
await deploy('grafana', `services:
  grafana:
    image: grafana/grafana:13.4.1
    container_name: trial-grafana
    environment:
${Object.entries(env).map(([k, v]) => `      ${k}: "${v}"`).join('\n')}
      # The test only: a real server's certificate is trusted already.
      SSL_CERT_FILE: /ca/ca.pem
    volumes: ['${CA_DIR}:/ca:ro']
    networks: [apps]
networks:
  apps: {external: true, name: marineris-apps}
`);
const up = (p) => served(p, `${url}/login`, (q) => q.getByText('Sign in with Marineris').waitFor({ timeout: 10_000 }).then(() => true, () => false), 6 * 60_000);
{ const p = await (await context(browser)).newPage(); await up(p); await shot(p, '3-login'); }
if (mode === 'grafana') {
  g('POST', '/api/admin/users', JSON.stringify({ name: 'Tom old', login: 'tom', email: 'tom@mars.test', password: 'tomtomtom' }));
  g('PATCH', '/api/org/users/2', '{"role":"Editor"}');
  g('PUT', '/api/users/1', JSON.stringify({ login: 'admin', email: 'owner@mars.test', name: 'admin' }));
}
const list = () => console.log(JSON.stringify(g('GET', '/api/org/users').map((u) => [u.login, u.name, u.email, u.role])));
for (const who of mode === 'grafana' ? ['lea', 'tom', 'admin', 'noa', 'marc'] : ['lea', 'ada', 'admin']) {
  const ctx = await context(browser); const page = await ctx.newPage(); await up(page);
  const go = () => page.getByText('Sign in with Marineris').click();
  await go();
  const how = await portal(page, who);
  if (how === 'code') await consent(page);
  await page.waitForURL((u) => u.href.startsWith(url), { timeout: 30_000 });
  await sleep(3000); await shot(page, `4-${who}`);
  const status = await page.evaluate(async () => (await fetch('/api/user')).status);
  console.log(who, how || 'refused', status, status === 200 ? '' : (await page.locator('body').innerText()).slice(18, 90).replace(/\n+/g, ' / '));
  if (['lea', 'tom', 'ada'].includes(who)) check(status === 200, `${who} is signed in`);
  if (who === 'marc') check(status !== 200 && how !== 'code', 'marc, off the Allow-list, is refused');
  if (who === 'lea') {
    if (mode === 'grafana') console.log(g('PATCH', `/api/org/users/${g('GET', '/api/users/lookup?loginOrEmail=lea').id}`, '{"role":"Editor"}').message);
    await ctx.clearCookies({ domain: 'grafana.mars.test' }); await up(page);
    const t = Date.now(); await go();
    await page.waitForURL((u) => u.href.startsWith(url) && !u.pathname.startsWith('/login'), { timeout: 30_000 });
    console.log('second sign-in', Date.now() - t, 'ms');
  }
  await ctx.close();
}
list();
await browser.close();
