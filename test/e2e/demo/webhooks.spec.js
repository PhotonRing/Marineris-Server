import { test, expect } from '@playwright/test';
import { call, confirmIdentity, shot, watch } from './helpers.js';

const SECRET = 'https://hooks.example.com/in/s3cret';
const row = (page, name) => page.getByRole('row').filter({ hasText: name });
const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

async function add(page, name, address = SECRET, token = '') {
  await page.getByRole('button', { name: 'New webhook' }).click();
  const form = page.getByRole('dialog', { includeHidden: false }).filter({ has: page.getByRole('heading', { name: 'New webhook' }) });
  await form.getByLabel('Name').fill(name);
  await form.getByLabel('Address').fill(address);
  if (token) await form.getByLabel('Token (optional)').fill(token);
  await form.getByRole('button', { name: 'Add webhook' }).click();
  return form;
}

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`a webhook is added, tested, changed and deleted (${width} px, ${theme})`, async ({ page }) => {
      const shoot = (name) => shot(page, `${name}-${theme}`);
      await page.setViewportSize({ width, height: 900 });
      const problems = watch(page);
      page.on('dialog', (d) => d.accept());
      await page.goto('./#/audit');
      await expect(page.getByRole('heading', { level: 1, name: 'Audit log' })).toBeVisible();
      if (await page.evaluate(() => document.documentElement.dataset.theme) !== theme) await page.getByRole('button', { name: 'Toggle theme' }).click();
      // Just before Settings.
      const menu = await page.getByRole('navigation').getByRole('link').allTextContents();
      expect(menu.indexOf('Webhooks')).toBe(menu.indexOf('Settings') - 1);
      await page.getByRole('link', { name: 'Webhooks', exact: true }).click();
      await expect(page.getByRole('heading', { name: 'No webhooks yet' })).toBeVisible();
      await shoot('empty');

      const form = await add(page, 'Home script', SECRET, 'tk_s3cret');
      await confirmIdentity(page);
      await expect(form).toBeHidden();
      await expect(page.getByRole('status').filter({ hasText: 'This webhook is not used yet: nothing is sent to it until you choose it as a destination.' })).toBeVisible();
      const line = row(page, 'Home script');
      await expect(line).toContainText(/Not used.*https:\/\/hooks\.example\.com.*with a token.*Generic JSON.*never/);
      await expect(page.locator('body')).not.toContainText('s3cret');

      await line.getByRole('button', { name: 'Send a test' }).click();
      await expect(line.getByRole('status')).toHaveText('Test sent: the webhook answered HTTP 200.');
      await expect(line).toContainText('just now');
      await expect(page.locator('.toast')).toHaveCount(0, { timeout: 15000 });
      await shoot('list');
      await fits(page);

      // Another address asks for the token again.
      await line.getByRole('button', { name: 'Edit' }).click();
      const edit = page.getByRole('dialog').filter({ has: page.getByRole('heading', { name: 'Edit Home script' }) });
      await expect(edit.getByLabel('Address')).toHaveValue('');
      await expect(edit.getByText('Leave empty to keep the current one. Changing the address asks for it again.')).toBeVisible();
      await edit.getByLabel('Address').fill('https://other.example.com/in');
      await edit.getByRole('button', { name: 'Save' }).click();
      await expect(edit.getByRole('alert').filter({ hasText: 'enter the token again' })).toBeVisible();
      await shoot('edit');
      await edit.getByLabel('Remove the token').check();
      await edit.getByRole('button', { name: 'Save' }).click();
      await expect(edit).toBeHidden();
      await expect(line).toContainText('https://other.example.com');
      await expect(line).toContainText('never');
      await expect(line).not.toContainText('with a token');
      await expect(line.getByRole('status')).toBeEmpty();

      await line.getByRole('button', { name: 'Delete' }).click();
      await expect(page.getByRole('heading', { name: 'No webhooks yet' })).toBeVisible();
      await expect(page.getByText('This webhook is not used yet')).toHaveCount(0);

      const audit = JSON.stringify((await call(page, 'GET', '/api/audit')).filter((a) => a.action.startsWith('webhook.')));
      expect(audit).toContain('hooks.example.com');
      expect(audit).not.toContain('s3cret');
      expect(problems).toEqual([]);
    });
  }
}

test('a webhook is refused next to the field that is wrong, and its name is its own', async ({ page }) => {
  await page.goto('./#/webhooks');
  const form = await add(page, 'Script', 'http://hooks.example.com/in');
  await confirmIdentity(page);
  const alert = (text) => form.getByRole('alert').filter({ hasText: text });
  await expect(alert('must start with https://')).toBeVisible();
  await form.getByLabel('Address').fill('https://192.168.1.10/in');
  await form.getByRole('button', { name: 'Add webhook' }).click();
  await expect(alert('must be on the internet: not this server nor a local network')).toBeVisible();
  await form.getByLabel('Address').fill(SECRET);
  await form.getByRole('button', { name: 'Add webhook' }).click();
  await expect(form).toBeHidden();
  const second = await add(page, 'SCRIPT');
  await expect(second.getByRole('alert').filter({ hasText: 'an item with the same name already exists' })).toBeVisible();
});
