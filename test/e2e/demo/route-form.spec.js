// The route form asks who can open the app and who sees it on the Hub, and
// the list of routes shows both answers.
import { test, expect } from '@playwright/test';
import { changeSettings, shot, watch } from './helpers.js';

// The texts are the spec's, word for word.
const HELP = {
  Public: 'Anyone with the address opens the app, without signing in to Marineris. The app must have its own login, or be meant for everyone.',
  'Signed-in': 'Marineris asks for a sign-in first. Any User gets in.',
  Restricted: 'Marineris asks for a sign-in first. Only the people you choose get in.',
};
const COMBINATIONS = [
  ['Public', 'No one', 'Anyone with the address can open this app. Nobody sees it on the Hub.'],
  ['Public', 'Users', 'Anyone with the address can open this app. Only signed-in Users see it on the Hub.'],
  ['Public', 'Everyone', 'Anyone with the address can open this app. Everyone sees it on the Hub, even without signing in.'],
  ['Signed-in', 'No one', 'Any User can open this app after signing in. Nobody sees it on the Hub.'],
  ['Signed-in', 'Users', 'Any User can open this app after signing in, and sees it on the Hub.'],
  ['Restricted', 'No one', 'Only the people you chose can open this app, after signing in. Nobody sees it on the Hub.'],
  ['Restricted', 'Users', 'Only the people you chose can open this app, after signing in. Only they see it on the Hub.'],
];
const OFF = 'This route is off: nobody can open the app or see it on the Hub.';
const HUB_CLOSED = 'The Hub is not open to people who are not signed in: turn it on in the Settings.';

function routeForm(page) {
  const dialog = page.getByRole('dialog').filter({ has: page.locator('#route-form') });
  const opens = dialog.getByRole('region', { name: 'Who can open the app?' });
  const sees = dialog.getByRole('region', { name: 'Who sees it on the Hub?' });
  return {
    dialog, opens, sees,
    access: (name) => opens.getByRole('radio', { name, exact: true }),
    shown: sees.getByRole('checkbox', { name: 'Show this app on the Hub' }),
    everyone: sees.getByRole('checkbox', { name: 'Also show it to people who are not signed in' }),
    summary: dialog.getByRole('status', { name: 'Summary' }),
    save: dialog.getByRole('button', { name: 'Save & apply' }),
  };
}

const row = (page, host) => page.getByRole('row').filter({ has: page.getByRole('link', { name: host }) });
const slug = (text) => text.toLowerCase().replaceAll(' ', '-');

async function edit(page, host) {
  await page.goto('./#/routes');
  await row(page, host).getByRole('button', { name: 'Edit' }).click();
  return routeForm(page);
}

for (const width of [1280, 390]) {
  test.describe(`${width} px wide`, () => {
    test.use({ viewport: { width, height: 900 } });

    for (const [access, sees, sentence] of COMBINATIONS) {
      test(`${access}, on the Hub: ${sees}`, async ({ page }) => {
        const problems = watch(page);
        const form = await edit(page, 'docs.valles.example');
        await form.access(access).check();
        await expect(form.access(access)).toHaveAccessibleDescription(HELP[access]);
        await form.shown.setChecked(sees !== 'No one');
        // The second box is for a Public route shown on the Hub.
        await expect(form.everyone).toHaveCount(access === 'Public' && sees !== 'No one' ? 1 : 0);
        if (await form.everyone.count()) await form.everyone.setChecked(sees === 'Everyone');
        await expect(form.sees.getByLabel('Title', { exact: true })).toHaveCount(sees === 'No one' ? 0 : 1);
        await expect(form.sees.getByLabel('Icon', { exact: true })).toHaveCount(sees === 'No one' ? 0 : 1);
        if (access === 'Restricted') {
          await form.opens.getByRole('combobox', { name: 'Allow-list' }).fill('family');
          await form.opens.getByRole('option', { name: 'Group family' }).click();
          await form.opens.getByRole('combobox', { name: 'Allow-list' }).press('Escape');
        } else {
          await expect(form.opens.getByRole('combobox')).toHaveCount(0);
        }
        await expect(form.summary).toHaveText(sentence);
        await expect(form.dialog).not.toContainText(/visitor/i);
        await expect(form.dialog).not.toContainText(HUB_CLOSED);
        await shotForm(page, form, `form-${slug(access)}-${slug(sees)}`);
        await form.save.click();
        await expect(form.dialog).toHaveCount(0);
        await expect(row(page, 'docs.valles.example').getByRole('cell').nth(3)).toContainText(access);
        await expect(row(page, 'docs.valles.example').getByRole('cell').nth(4)).toHaveText(sees);
        // Opened again, the form says the same.
        await edit(page, 'docs.valles.example');
        await expect(form.summary).toHaveText(sentence);
        expect(problems).toEqual([]);
      });
    }

    test('the form says that the Hub is closed, with a link to the Settings', async ({ page }) => {
      const problems = watch(page);
      await page.goto('./#/audit');
      await expect(page.getByRole('row').nth(1)).toBeVisible();
      await changeSettings(page, { hub_open_to_visitors: false });
      const form = await edit(page, 'docs.valles.example');
      await expect(form.everyone).toBeChecked();
      await expect(form.sees).toContainText(HUB_CLOSED);
      await expect(form.summary).toHaveText('Anyone with the address can open this app. Only signed-in Users see it on the Hub until you open it in the Settings.');
      await shotForm(page, form, 'form-hub-closed');
      await form.everyone.uncheck();
      await expect(form.sees).not.toContainText(HUB_CLOSED);
      await expect(form.summary).toHaveText(COMBINATIONS[1][2]);
      await form.everyone.check();
      await form.sees.getByRole('link', { name: 'Settings' }).click();
      await expect(page.getByRole('heading', { level: 1, name: 'Settings' })).toBeVisible();
      expect(problems).toEqual([]);
    });

    test('a route that is off: nobody opens or sees it', async ({ page }) => {
      const problems = watch(page);
      const form = await edit(page, 'docs.valles.example');
      await form.dialog.getByRole('checkbox', { name: 'Enabled' }).uncheck();
      await expect(form.summary).toHaveText(OFF);
      await form.access('Signed-in').check();
      await expect(form.summary).toHaveText(OFF);
      await shotForm(page, form, 'form-route-off');
      expect(problems).toEqual([]);
    });

    test('the list of routes shows both answers, without scrolling sideways', async ({ page }) => {
      const problems = watch(page);
      const form = await edit(page, 'status.mars.example');
      await form.shown.uncheck();
      await form.save.click();
      await expect(form.dialog).toHaveCount(0);
      await expect(page.getByRole('columnheader')).toHaveText(['Name', 'Address', 'Target', 'Who can open it', 'On the Hub', 'Actions']);
      for (const [host, access, sees] of [
        ['media.mars.example', 'Restricted admins, family', 'Users'],
        ['status.mars.example', 'Signed-in', 'No one'],
        ['docs.valles.example', 'Public', 'Everyone'],
      ]) {
        await expect(row(page, host).getByRole('cell').nth(3)).toHaveText(access);
        await expect(row(page, host).getByRole('cell').nth(4)).toHaveText(sees);
      }
      const over = await page.locator('.table-wrap').evaluate((e) => e.scrollWidth - e.clientWidth);
      expect(over).toBeLessThanOrEqual(0);
      await shot(page, 'list');
      expect(problems).toEqual([]);
    });

    test('a refusal shows on its field, in sight', async ({ page }) => {
      const form = await edit(page, 'docs.valles.example');
      await form.access('Restricted').check();
      await form.save.click();
      const alert = form.opens.getByRole('alert');
      await expect(alert).toHaveText('a Restricted route admits at least one User or Group');
      await expect(alert).toBeInViewport();
      await expect(form.dialog.getByRole('alert')).toHaveCount(1);
      if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/form-refused-${width}.png` });
    });
  });
}

test('leaving Public in the open form forgets that the app was shown to everyone', async ({ page }) => {
  const problems = watch(page);
  const form = await edit(page, 'docs.valles.example');
  await expect(form.everyone).toBeChecked();
  await form.access('Signed-in').check();
  await expect(form.everyone).toHaveCount(0);
  await form.access('Public').check();
  await expect(form.everyone).not.toBeChecked();
  await form.save.click();
  await expect(form.dialog).toHaveCount(0);
  await expect(row(page, 'docs.valles.example').getByRole('cell').nth(4)).toHaveText('Users');
  expect(problems).toEqual([]);
});

test('a new route is Signed-in and shown to Users; made Public, it is not shown to everyone', async ({ page }) => {
  await page.goto('./#/routes');
  await page.getByRole('button', { name: 'New route' }).click();
  const form = routeForm(page);
  await expect(form.access('Signed-in')).toBeChecked();
  await expect(form.shown).toBeChecked();
  await form.access('Public').check();
  await expect(form.everyone).not.toBeChecked();
});

// The whole form, though its dialog scrolls: on a page high enough for it.
async function shotForm(page, form, name) {
  if (!process.env.E2E_SHOTS) return;
  const { width, height } = page.viewportSize();
  await page.setViewportSize({ width, height: 2000 });
  await form.dialog.screenshot({ path: `${process.env.E2E_SHOTS}/${name}-${width}.png` });
  await page.setViewportSize({ width, height });
}
