// node gitforge.mjs forgejo|gitea [admins]: both apps have nearly the same pages.
import { check, consent, context, createClient, deploy, docker, forApp, launch, portal, served, shot, sleep, step, yaml, CA_DIR } from './lib.mjs';
const app = process.argv[2]; const admins = process.argv[3] === 'admins'; forApp(app);
const image = { forgejo: 'codeberg.org/forgejo/forgejo:17.0.4', gitea: 'docker.gitea.com/gitea:28.5.0' }[app].replace('docker.gitea.com/', 'gitea/');
const prefix = app.toUpperCase(); const name = `trial-${app}`;
const browser = await launch();
const { steps, url } = await createClient(browser, { preset: app, id: app, container: name, port: 3000 });
try { docker('rm', '-f', '-v', name); } catch {}
await deploy(app, `services:
  ${app}:
    image: ${image}
    container_name: ${name}
    environment:
      ${prefix}__security__INSTALL_LOCK: 'true'
${yaml(step(steps, 'Let Users in without a second account'))}
      # The test only: a real server's certificate is trusted already.
      SSL_CERT_FILE: /ca/ca.pem
    volumes: ['${CA_DIR}:/ca:ro']
    networks: [apps]
networks:
  apps: {external: true, name: marineris-apps}
`);
const cli = (...a) => docker('exec', '-u', 'git', name, app, ...a);
const p0 = await (await context(browser)).newPage();
await served(p0, `${url}/user/login`, (q) => q.locator('#user_name').waitFor({ timeout: 10_000 }).then(() => true, () => false), 6 * 60_000);
const local = (u, more = []) => cli('admin', 'user', 'create', '--username', u, '--password', `${u}-local-Password1`, '--email', `${u}@mars.test`, '--must-change-password=false', ...more);
local('boss', ['--admin']); local('tom');
await p0.fill('#user_name', 'boss'); await p0.fill('#password', 'boss-local-Password1'); await p0.locator('form button').filter({ hasText: /sign in/i }).first().click();
await p0.waitForURL((u) => !u.pathname.startsWith('/user/login'));

// The authentication source, field by field, under the names the page gives.
await p0.goto(`${url}${app === 'gitea' ? '/-' : ''}/admin/auths/new`); 
const fields = { ...step(steps, 'Add the authentication source'), ...(admins ? step(steps, 'Optional: administrators from Marineris') : {}) };
await shot(p0, '3-source-empty');
console.log('page:', (await p0.locator('form').filter({ has: p0.locator('#auth_name') }).locator('label:visible').allInnerTexts()).join(' | '));
for (const [label, value] of Object.entries(fields)) {
  const field = p0.locator('.field:visible, label:visible').filter({ hasText: new RegExp(`^\\s*${label.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*\\*?\\s*`, 'i') }).first();
  if (!(await field.count())) { check(false, `the page has a field “${label}”`); continue; }
  const box = p0.locator('.field:visible:has(> label)').filter({ has: p0.locator('label', { hasText: label }) }).first(); // Forgejo has a second “Claim name providing group names…”, for quotas
  const drop = box.locator('.dropdown');
  if (await drop.count()) { await drop.first().click(); await drop.first().locator('.item').filter({ hasText: new RegExp(`^\\s*${value}\\s*$`) }).first().click(); }
  else await box.locator('input:not([type=hidden])').first().fill(value);
  console.log('ok', label);
}
await shot(p0, '3-source-filled');
await p0.locator('button').filter({ hasText: /add authentication source/i }).click(); await sleep(3000);
console.log('saved at', p0.url(), (await p0.locator('.flash-message, .ui.message').allInnerTexts()).join(' '));
await shot(p0, '3-source-saved');

const start = async (p) => { await p.goto(`${url}/user/login`); await p.getByRole('link', { name: /marineris/i }).or(p.getByRole('button', { name: /marineris/i })).first().click(); };
for (const who of ['lea', 'ada', 'tom', 'noa', 'marc']) {
  const ctx = await context(browser); const page = await ctx.newPage();
  if (who === 'lea') { await page.goto(`${url}/user/login`); await shot(page, '4-login'); }
  await start(page);
  const how = await portal(page, who);
  if (how === 'code') await consent(page).catch(() => console.log('no consent', page.url()));
  await page.waitForURL((u) => u.origin === url, { timeout: 30_000 }).catch(() => {});
  await sleep(2500); await shot(page, `5-${who}`);
  console.log(who, how, page.url(), '|', (await page.locator('body').innerText()).slice(0, 700).replace(/\n+/g, ' / '));
  if (who === 'marc') check(how !== 'code', 'marc, off the Allow-list, is refused');
  if (who === 'tom') {
    const pw = page.locator('input[type=password]:visible').first();
    await pw.fill('tom-local-Password1'); await page.locator('button:visible').filter({ hasText: /link/i }).first().click(); await sleep(2500);
    await shot(page, '5-tom-linked'); console.log('tom linked', page.url());
  }
  if (who === 'lea' || who === 'tom') {
    await ctx.clearCookies({ domain: `${app}.mars.test` });
    const t = Date.now(); await start(page);
    await page.waitForURL((u) => u.origin === url && !u.pathname.startsWith('/user/'), { timeout: 30_000 }).then(() => check(true, `${who} is signed in`), () => check(false, `${who} is signed in (stuck at ${page.url()})`));
    console.log('second sign-in', Date.now() - t, 'ms', page.url());
  }
  await ctx.close();
}
console.log(cli('admin', 'user', 'list'));
for (const u of ['lea', 'tom', 'ada']) { await p0.goto(`${url}/${u}`); console.log(u, '|', (await p0.title())); }
await browser.close();
