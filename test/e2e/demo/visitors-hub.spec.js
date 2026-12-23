// The Hub of someone who is not signed in, as the demo shows it after "Log out".
import { test, expect } from '@playwright/test';
import { changeSettings, shot, watch } from './helpers.js';

const NONE = 'No apps to show here. Sign in to see yours.';
const NO_MATCH = 'No app matches your search.';
const LONG = 'The apps of the Valles Marineris observatory and of all its crew';

const signIn = (page) => page.getByRole('link', { name: 'Sign in', exact: true });
const tiles = (page) => page.locator('a.tile');
const search = (page) => page.getByRole('searchbox', { name: 'Search apps' });

// Calls the demo's own backend, which the page holds (see changeSettings).
const call = (page, ...args) => page.evaluate(async (args) => {
  const file = performance.getEntriesByType('resource').find((r) => /\/assets\/backend-[^/]+\.js$/.test(r.name)).name;
  const { status, data } = await (await import(file)).handle(...args);
  if (status !== 200) throw new Error(`${args.slice(0, 2).join(' ')}: ${status} ${data.error}`);
  return data;
}, args);

// Opens the demo, signed in, changes what the test needs, then logs out.
async function visit(page, prepare = async () => {}) {
  await page.goto('./');
  await expect(tiles(page).first()).toBeVisible();
  await prepare();
  await page.getByRole('button', { name: 'Log out' }).click();
  await expect(signIn(page)).toBeVisible();
}

const image = (body) => ({ name: 'image.svg', mimeType: 'image/svg+xml', buffer: Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">${body}</svg>`) });

async function customBrand(page) {
  await page.goto('./#/settings');
  await page.getByLabel('Name', { exact: true }).fill('Olympus');
  await page.getByLabel('Accent colour (hex)').fill('#3b82f6');
  await page.getByRole('button', { name: 'Save branding' }).click();
  await expect(page.locator('.brand-name')).toHaveText('Olympus');
  for (const [label, body] of [['Favicon', '<rect width="64" height="64" fill="#3b82f6"/>'], ['Header icon', '<circle cx="32" cy="32" r="30" fill="#3b82f6"/>'], ['Background', '<rect width="64" height="64" fill="#123a7a"/>']]) {
    const card = page.locator('.brand-image').filter({ has: page.getByText(label) });
    await card.locator('input[type="file"]').setInputFiles(image(body));
    await expect(card.getByRole('button', { name: 'Use default' })).toBeEnabled();
  }
}

const background = (page) => page.evaluate(() => getComputedStyle(document.querySelector('.visitors'), '::before').backgroundImage);
const fits = (page) => page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth);

for (const width of [1280, 390]) {
  test.describe(`${width} px wide`, () => {
    test.use({ viewport: { width, height: 844 }, timezoneId: 'Pacific/Kiritimati' });

    test('it shows the apps for everyone, the local time, and nothing of the server', async ({ page }) => {
      const problems = watch(page);
      await visit(page);
      await expect(page.getByRole('heading', { level: 1, name: 'Marineris' })).toBeVisible();
      await expect(page.locator('.tile-title')).toHaveText(['Blog', 'Documentation']);
      await expect(tiles(page).first()).toHaveAttribute('href', 'https://blog.mars.example/');
      await expect(tiles(page).first().locator('img')).toBeVisible();
      const clock = page.locator('.hub-clock');
      await expect(clock).toHaveText(/^\d\d:\d\d:\d\d$/);
      const hour = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', hourCycle: 'h23', timeZone: 'Pacific/Kiritimati' }).format(new Date());
      expect((await clock.textContent()).slice(0, 2)).toBe(hour);
      const shown = await clock.textContent();
      await expect(clock).not.toHaveText(shown);
      await expect(clock).toHaveAttribute('title', 'Your local time');
      await expect(page.locator('.widget, .hub-host, .nav, .suspended')).toHaveCount(0);
      await expect(page.getByRole('button')).toHaveCount(0);
      expect(await background(page)).toContain('background.webp');
      expect(await fits(page)).toBe(true);
      await shot(page, 'default');

      // By title, subtitle or address; another message when nothing matches.
      await search(page).fill('FAMILY');
      await expect(page.locator('.tile-title')).toHaveText(['Blog']);
      await search(page).fill('nothing like this');
      await expect(tiles(page)).toHaveCount(0);
      await expect(page.getByText(NO_MATCH)).toBeVisible();
      await expect(page.getByText(NONE)).toHaveCount(0);
      await shot(page, 'no-match');
      expect(problems).toEqual([]);
    });

    test('it follows the brand, with or without a background', async ({ page }) => {
      const problems = watch(page);
      await visit(page, async () => {
        await customBrand(page);
        await changeSettings(page, { hub_title: 'Our apps' });
      });
      await expect(page).toHaveTitle('Olympus');
      await expect(page.locator('.brand-name')).toHaveText('Olympus');
      await expect(page.getByRole('heading', { level: 1, name: 'Our apps' })).toBeVisible();
      await expect(page.locator('.brand img')).toHaveAttribute('src', /^data:image\/svg/);
      await expect(page.locator('link[rel="icon"]')).toHaveAttribute('href', /^data:image\/svg/);
      expect(await page.evaluate(() => document.documentElement.style.getPropertyValue('--accent'))).toBe('#3b82f6');
      expect(await background(page)).toContain('data:image/svg');
      await shot(page, 'brand');

      // The sign-in keeps the brand.
      await signIn(page).click();
      await expect(page.getByLabel('Username')).toBeVisible();
      await expect(page.locator('.auth-brand .brand-name')).toHaveText('Olympus');
      expect(problems).toEqual([]);
    });

    test('without a background, the page is plain', async ({ page }) => {
      await visit(page, () => changeSettings(page, { hub_background: false }));
      expect(await background(page)).toBe('none');
      await shot(page, 'plain');
      await page.evaluate(() => { document.documentElement.dataset.theme = 'light'; document.documentElement.removeAttribute('style'); });
      await shot(page, 'plain-light');
    });

    test('without any app, it says to sign in', async ({ page }) => {
      await visit(page, async () => {
        for (const r of await call(page, 'GET', '/api/routes')) if (r.hub.visibility === 'everyone') await call(page, 'DELETE', `/api/routes/${r.id}`);
      });
      await expect(page.getByText(NONE)).toBeVisible();
      await expect(search(page)).toHaveCount(0);
      await expect(page.getByText(NO_MATCH)).toHaveCount(0);
      await shot(page, 'none');
    });

    test('with fifty apps and long names, Sign in stays in sight', async ({ page }) => {
      await visit(page, async () => {
        await call(page, 'PUT', '/api/branding', { name: 'Observatory of Valles Marineris, Mars', accent: '' });
        await changeSettings(page, { hub_title: LONG });
        for (let i = 1; i <= 48; i++) {
          await call(page, 'POST', '/api/routes', {
            name: `app-${i}`, host: `app-${i}.mars.example`, kind: 'external', target: { url: 'http://192.168.1.20:80' }, auth: 'none', enabled: true,
            hub: { visibility: 'everyone', title: i % 5 ? `App ${i}` : `App ${i}, whose name does not fit on its tile`, subtitle: i % 2 ? 'For everyone' : '' },
          });
        }
      });
      await expect(tiles(page)).toHaveCount(50);
      await expect(page.getByRole('heading', { level: 1, name: LONG })).toBeVisible();
      expect(await fits(page)).toBe(true);
      await shot(page, 'many');
      await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
      await expect(tiles(page).last()).toBeInViewport();
      await expect(signIn(page)).toBeInViewport({ ratio: 1 });
      if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/many-bottom-${width}.png` });

      // By keyboard: first on the page; going back up, a tile is never under the bar.
      const bar = await page.locator('.visitors-bar').evaluate((el) => el.getBoundingClientRect().bottom);
      await tiles(page).last().focus();
      for (let i = 0; i < 30; i++) {
        await page.keyboard.press('Shift+Tab');
        expect(await page.evaluate(() => document.activeElement.getBoundingClientRect().top)).toBeGreaterThanOrEqual(bar);
      }
      await page.evaluate(() => document.activeElement.blur());
      await signIn(page).focus();
      await page.keyboard.press('Tab');
      await expect(search(page)).toBeFocused();
      await page.keyboard.press('Shift+Tab');
      await expect(signIn(page)).toBeFocused();
      await page.keyboard.press('Enter');
      await expect(page.getByLabel('Username')).toBeVisible();
    });
  });
}

test('Sign in leads to the full Hub, and closing the Hub in the Settings closes it', async ({ page }) => {
  const problems = watch(page);
  await visit(page);
  await signIn(page).click();
  await page.getByLabel('Username').fill('admin');
  await page.getByLabel('Password').fill('any');
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByLabel('Authenticator code').fill('123456');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('heading', { level: 2, name: 'Marineris' })).toBeVisible();
  await expect(page.locator('.tile-title', { hasText: 'File sharing' })).toBeVisible();

  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await page.getByRole('checkbox', { name: 'Open the Hub to people who are not signed in' }).uncheck();
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByText('Settings saved and applied')).toBeVisible();
  await page.getByRole('button', { name: 'Log out' }).click();
  await expect(page.getByLabel('Username')).toBeVisible();
  await expect(signIn(page)).toHaveCount(0);
  expect(problems).toEqual([]);
});
