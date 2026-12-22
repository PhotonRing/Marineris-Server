// An account that exists already in Paperless-ngx (tom, same e-mail): what the
// sign-in through Marineris does, then the connection from My Profile.
import { consent, context, docker, forApp, launch, portal, shot, sleep } from './lib.mjs';
forApp('paperless-existing');
const url = 'https://paperless.mars.test';
const py = (code) => docker('exec', 'trial-paperless', 'sh', '-c', `cd /usr/src/paperless/src && python3 manage.py shell -c "${code}" 2>/dev/null`);
const list = () => console.log(py("from django.contrib.auth.models import User\nfor u in User.objects.all(): print('USER', u.username, repr(u.email), [s.uid[:6] for s in u.socialaccount_set.all()])").split('\n').filter((l) => l.startsWith('USER')).join('\n'));
py("from django.contrib.auth.models import User\nUser.objects.filter(username__startswith='tom').delete(); User.objects.create_superuser('tom','tom@mars.test','tom-local-1')");
const browser = await launch();
const marineris = (p) => p.getByRole('link', { name: /Marineris/ }).or(p.getByRole('button', { name: /Marineris/ })).first();
let ctx = await context(browser); let page = await ctx.newPage();
await page.goto(`${url}/accounts/login/`); await marineris(page).click();
await portal(page, 'tom'); await consent(page);
await page.waitForURL((u) => u.href.startsWith(url)); await sleep(4000); await shot(page, '1-direct');
console.log('direct', page.url(), (await page.locator('body').innerText()).slice(0, 300).replace(/\n+/g, ' / ')); list();
await ctx.close();
ctx = await context(browser); page = await ctx.newPage();
await page.goto(`${url}/accounts/login/`);
await page.getByLabel(/username/i).or(page.getByPlaceholder(/username/i)).first().fill('tom');
await page.locator('input[type=password]').fill('tom-local-1');
await page.getByRole('button', { name: /sign in/i }).first().click();
await page.waitForURL((u) => !u.pathname.startsWith('/accounts')); await sleep(3000);
await page.locator('pngx-toasts button, .btn-close').first().click({ timeout: 2000 }).catch(() => {});
await page.locator('#userDropdown').click(); await page.getByText('My Profile').click(); await sleep(2000); await shot(page, '2-profile');
console.log((await page.locator('.modal-content').innerText()).replace(/\n+/g, ' / '));
const pop = page.locator('.modal-content').getByText(/Marineris/).last();
const [popup] = await Promise.all([page.waitForEvent('popup', { timeout: 8000 }).catch(() => null), pop.click()]);
const p = popup ?? page; await sleep(2000); console.log('connect at', p.url()); await shot(p, '3-connect');
await p.getByRole('button', { name: /continue/i }).click({ timeout: 3000 }).catch(() => {});
await sleep(2000);
if (p.url().includes('auth.mars.test')) { await portal(p, 'tom'); await p.getByRole('button', { name: 'Accept' }).click({ timeout: 5000 }).catch(() => {}); }
await sleep(4000); console.log('after', p.isClosed() || p.url()); if (!p.isClosed()) await shot(p, '4-after'); list();
await browser.close();
