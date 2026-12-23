// The Hub is opened to people who are not signed in from the Settings, and the
// Proxy & SSO page says that it is.
import { test, expect } from '@playwright/test';
import { changeSettings, shot, watch } from './helpers.js';

const HELP = 'They see the apps you show to everyone on the Routes page, and a Sign in button. The rest of Marineris still asks for a sign-in.';
const NO_EFFECT = 'This has no effect until the Marineris web interface has a public hostname (below).';
const OPEN = 'The Hub is open to people who are not signed in.';

const box = (page) => page.getByRole('checkbox', { name: 'Open the Hub to people who are not signed in' });

async function save(page) {
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByText('Settings saved and applied')).toBeVisible();
}

for (const width of [1280, 390]) {
  test.describe(`${width} px wide`, () => {
    test.use({ viewport: { width, height: 900 } });

    test('an Administrator closes and opens the Hub, and the Proxy & SSO page follows', async ({ page }) => {
      const problems = watch(page);
      const site = page.getByRole('row').filter({ hasText: 'Marineris web interface' }).filter({ has: page.getByRole('link', { name: 'Edit' }) });
      const rule = page.getByRole('row').filter({ hasText: 'no login' });

      await page.goto('./#/settings');
      await expect(box(page)).toBeChecked();
      await expect(box(page)).toHaveAccessibleDescription(HELP);
      await expect(page.getByText(NO_EFFECT)).toHaveCount(0);
      await expect(page.locator('form').first()).not.toContainText(/visitor/i);
      await shot(page, 'settings-open');

      await page.goto('./#/proxy');
      await expect(site).toContainText(OPEN);
      await expect(page.getByText(OPEN)).toHaveCount(1);
      await shot(page, 'sites-open');
      await page.getByRole('button', { name: /^Authelia — single sign-on/ }).click();
      // Not wider than it is: reading only.
      await expect(rule.getByRole('cell').nth(3)).toHaveText('GET, HEAD');
      await expect(rule).toContainText('^/branding/(theme');
      await expect(page.getByRole('row').filter({ hasText: 'two-factor login' }).first().getByRole('cell').nth(3)).toHaveText('all');
      await shot(page, 'rules-open');

      await page.goto('./#/settings');
      await box(page).uncheck();
      await save(page);
      await expect(box(page)).not.toBeChecked();
      await page.goto('./#/audit');
      await expect(page.getByRole('row', { name: /settings\.update.*Hub: closed to Visitors/ })).toBeVisible();
      await page.goto('./#/proxy');
      await expect(site).toBeVisible();
      await expect(page.getByText(OPEN)).toHaveCount(0);
      await page.getByRole('button', { name: /^Authelia — single sign-on/ }).click();
      await expect(page.getByText('two-factor login').first()).toBeVisible();
      await expect(rule).toHaveCount(0);
      expect(problems).toEqual([]);
    });

    test('without a public hostname, the setting says that it has no effect', async ({ page }) => {
      await page.goto('./#/settings');
      await page.getByLabel('Public hostname').fill('');
      await expect(page.getByText(NO_EFFECT)).toBeVisible();
      await save(page);
      await expect(page.getByText(NO_EFFECT)).toBeVisible();
      await shot(page, 'settings-no-hostname');
      await page.getByLabel('Public hostname').fill('mars.example');
      await expect(page.getByText(NO_EFFECT)).toHaveCount(0);
    });
  });
}

test('saving another setting leaves the Hub as someone else set it meanwhile', async ({ page }) => {
  await page.goto('./#/settings');
  await expect(box(page)).toBeChecked();
  await changeSettings(page, { hub_open_to_visitors: false });
  await page.getByLabel('Hub title').fill('Home');
  await save(page);
  await expect(box(page)).not.toBeChecked();
});
