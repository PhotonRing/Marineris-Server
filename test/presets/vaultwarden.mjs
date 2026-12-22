// An account made in Vaultwarden before Marineris (tom), then the sign-ins.
import { execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { put } from './vaultwarden-deploy.mjs';
import { check, consent, context, docker, forApp, portal, served, shot, sleep, step } from './lib.mjs';
forApp('vaultwarden');
const MASTER = 'Master-Of-The-Trial-2026!';
const text = async (p) => (await p.locator('body').innerText()).replace(/\n+/g, ' / ').slice(0, 330);
const mail = (p) => p.locator('input[type=email]:visible').first();
const open = async (p) => { await served(p, `${url}/`, () => mail(p).waitFor({ timeout: 15_000 }).then(() => true, () => false)); };
const sso = async (p, email) => { await open(p); await mail(p).fill(email); await p.getByRole('button', { name: /single sign-on/i }).click(); };
const users = () => {
  const dir = mkdtempSync(`${tmpdir()}/vw-`);
  for (const f of ['db.sqlite3', 'db.sqlite3-wal']) try { docker('cp', `trial-vaultwarden:/data/${f}`, dir); } catch {}
  console.log(execFileSync('python3', ['-I', '-c', `import sqlite3,sys
c=sqlite3.connect(sys.argv[1]+'/db.sqlite3')
for r in c.execute('select u.email,u.name,length(u.password_hash)>0,s.identifier is not null from users u left join sso_users s on s.user_uuid=u.uuid'): print('USER',r)`, dir], { encoding: 'utf8' })); rmSync(dir, { recursive: true });
};
let { browser, steps, url } = await put({ SIGNUPS_ALLOWED: 'true' });
{ // tom, by Vaultwarden's own sign-up
  const p = await (await context(browser)).newPage(); await open(p);
  await p.getByRole('link', { name: 'Create account' }).click(); await sleep(1500);
  await mail(p).fill('tom@mars.test'); await p.getByLabel(/name/i).first().fill('Tom old');
  await p.getByRole('button', { name: /continue|create/i }).first().click(); await sleep(2500);
  const pw = p.locator('input[type=password]:visible'); await pw.nth(0).fill(MASTER); await pw.nth(1).fill(MASTER);
  await p.locator('input[type=checkbox]:visible').first().uncheck({ timeout: 2000 }).catch(() => {});
  await p.getByRole('button', { name: /create account/i }).click(); await sleep(5000);
  console.log('tom registered', p.url()); users();
}
await browser.close();
({ browser } = await put({}, { fresh: false, client: false })); // now with the values of the page
await sleep(3000);
for (const who of ['lea', 'tom', 'noa', 'marc']) {
  const ctx = await context(browser); const p = await ctx.newPage();
  await sso(p, who === 'noa' ? 'anything@example.org' : `${who}@mars.test`);
  await p.waitForURL((u) => u.host.startsWith('auth.'), { timeout: 30_000 });
  const how = await portal(p, who); if (how === 'code') await consent(p);
  await sleep(2500); await shot(p, `4-${who}-early`); await sleep(3500); await shot(p, `4-${who}`); console.log(who, how, p.url(), '|', await text(p));
  if (who === 'lea') { const pw = p.locator('input[type=password]:visible'); await pw.nth(0).fill(MASTER); await pw.nth(1).fill(MASTER); await p.locator('input[type=checkbox]:visible').first().uncheck({ timeout: 2000 }).catch(() => {}); await p.getByRole('button', { name: /create account/i }).click(); }
  if (who === 'tom') { await p.locator('input[type=password]:visible').first().fill(MASTER); await p.getByRole('button', { name: /unlock|log in|continue/i }).first().click(); }
  if (who === 'lea' || who === 'tom') { await sleep(7000); await shot(p, `5-${who}-vault`); console.log(who, 'vault', p.url(), '|', await text(p)); }
  // Once unlocked, the app proposes its browser extension before the vault.
  if (who === 'lea' || who === 'tom') check(/#\/(vault|setup-extension)/.test(p.url()), `${who} unlocks their vault`);
  if (who === 'marc') check(how !== 'code', 'marc, off the Allow-list, is refused');
  if (who === 'lea') {
    // Again, the portal still open, with another address typed.
    await ctx.clearCookies({ domain: 'vaultwarden.mars.test' }); await p.evaluate(async () => { localStorage.clear(); sessionStorage.clear(); for (const d of await indexedDB.databases()) indexedDB.deleteDatabase(d.name); });
    await sso(p, 'someone@example.org'); const t = Date.now();
    await p.locator('input[type=password]:visible').first().waitFor({ timeout: 30_000 });
    console.log('second sign-in, up to the master password', Date.now() - t, 'ms', p.url()); await shot(p, '6-lea-again');
    await p.locator('input[type=password]:visible').first().fill(MASTER); await p.getByRole('button', { name: /unlock|log in/i }).first().click(); await sleep(5000);
    console.log('lea again', p.url());
  }
  await ctx.close();
}
users();
await browser.close();
({ browser } = await put(step(steps, 'Optional: only this sign-in'), { fresh: false, client: false }));
{ const p = await (await context(browser)).newPage(); await open(p); await shot(p, '7-sso-only'); console.log('SSO_ONLY', await text(p)); }
await browser.close();
