import { check, consent, context, createClient, deploy, docker, forApp, launch, portal, served, shot, step, yaml, CA_DIR } from './lib.mjs';
forApp('paperless');
const browser = await launch();
const { steps, url } = await createClient(browser, { preset: 'paperless', id: 'paperless', container: 'trial-paperless', port: 8000 });
const env = step(steps, 'Set the variables');
console.log(Object.keys(env));
await deploy('paperless', `services:
  broker:
    image: valkey/valkey:9.2.2-alpine
    networks: [inside]
  paperless:
    image: ghcr.io/paperless-ngx/paperless-ngx:3.6.3
    container_name: trial-paperless
    depends_on: [broker]
    environment:
      PAPERLESS_REDIS: redis://broker:6379
      PAPERLESS_SECRET_KEY: only-for-this-trial-0123456789abcdef
      PAPERLESS_ADMIN_USER: boss
      PAPERLESS_ADMIN_PASSWORD: boss-of-this-trial
${yaml(env)}
      # The test only: a real server's certificate is trusted already.
      REQUESTS_CA_BUNDLE: /ca/ca.pem
      SSL_CERT_FILE: /ca/ca.pem
    volumes: ['${CA_DIR}:/ca:ro']
    networks: [apps, inside]
networks:
  inside: {internal: true}
  apps: {external: true, name: marineris-apps}
`);
const button = (p) => p.getByRole('link', { name: /Marineris/ }).or(p.getByRole('button', { name: /Marineris/ })).first();
const up = (p) => served(p, `${url}/accounts/login/`, (q) => button(q).waitFor({ timeout: 10_000 }).then(() => true, () => false), 8 * 60_000);
for (const who of ['lea', 'noa', 'admin', 'marc']) {
  const ctx = await context(browser); const page = await ctx.newPage(); await up(page);
  if (who === 'lea') await shot(page, '3-login');
  await button(page).click();
  const how = await portal(page, who);
  if (how === 'code') await consent(page).catch((e) => console.log('no consent', page.url()));
  await page.waitForURL((u) => u.href.startsWith(url), { timeout: 30_000 }).catch(() => {});
  await page.waitForTimeout(5000); await shot(page, `4-${who}`);
  console.log(who, how, page.url(), '|', (await page.locator('body').innerText()).slice(0, 300).replace(/\n+/g, ' / '));
  if (who === 'marc') check(how !== 'code', 'marc, off the Allow-list, is refused');
  else if (who !== 'admin') check(page.url().startsWith(url) && !page.url().includes('/accounts/'), `${who} is signed in`);
  if (who === 'lea') {
    await page.goto(`${url}/accounts/logout/`); await page.getByRole('button', { name: /sign out|log ?out/i }).click({ timeout: 4000 }).catch(() => {});
    await up(page); const t = Date.now(); await button(page).click();
    await page.waitForURL((u) => u.href.startsWith(url) && !u.pathname.startsWith('/accounts'), { timeout: 30_000 });
    console.log('second sign-in', Date.now() - t, 'ms', page.url());
  }
  await ctx.close();
}
console.log(docker('exec', 'trial-paperless', 'sh', '-c', `cd /usr/src/paperless/src && python3 manage.py shell -c "from django.contrib.auth.models import User
for u in User.objects.all(): print('USER', u.username, repr(u.email), repr(u.get_full_name()), 'super' if u.is_superuser else '', u.is_active)" 2>/dev/null | grep USER`));
await browser.close();
