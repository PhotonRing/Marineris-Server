import { test, expect } from '@playwright/test';
import { call, confirmIdentity, handOver, shot, watch } from './helpers.js';

const SECRET = 'https://hooks.example.com/in/s3cret';
const row = (page, name) => page.getByRole('row').filter({ hasText: name });
const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

async function add(page, name, address = SECRET, token = '', format = 'Generic JSON') {
  await page.getByRole('button', { name: 'New webhook' }).click();
  const form = page.getByRole('dialog', { includeHidden: false }).filter({ has: page.getByRole('heading', { name: 'New webhook' }) });
  await form.getByLabel('Name').fill(name);
  await form.getByLabel('Format').selectOption(format);
  await form.getByLabel('Address').fill(address);
  if (token) await form.getByLabel(/^Token/).fill(token);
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
      // Those of the demo: one that gets the Alerts, one that is not used.
      const [discord, mobile] = [row(page, 'Family Discord'), row(page, 'Mobile')];
      await expect(discord).toContainText('Not used');
      await expect(mobile).toContainText('https://ntfy.sh');
      await expect(mobile).not.toContainText('Not used');
      await shoot('first');
      await discord.getByRole('button', { name: 'Send a test' }).click();
      await expect(discord.getByRole('status')).toHaveText('Test sent: the webhook answered HTTP 204.');

      await mobile.getByRole('button', { name: 'Delete' }).click();
      await confirmIdentity(page);
      await expect(mobile).toHaveCount(0);
      await discord.getByRole('button', { name: 'Delete' }).click();
      await expect(page.getByRole('heading', { name: 'No webhooks yet' })).toBeVisible();
      await expect(page.locator('.toast')).toHaveCount(0, { timeout: 15000 });
      await shoot('empty');

      const form = await add(page, 'Home script', SECRET, 'tk_s3cret');
      await expect(form).toBeHidden();
      await expect(page.getByRole('status').filter({ hasText: 'This webhook is not used yet: nothing is sent to it until you choose it as a Destination.' })).toBeVisible();
      const line = row(page, 'Home script');
      await expect(line).toContainText('Not used');
      await expect(line).toContainText('https://hooks.example.com');
      await expect(line).toContainText('with a token');
      await expect(line).toContainText('Generic JSON');
      await expect(line).toContainText('never');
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

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`the form asks for what each format needs (${width} px, ${theme})`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      const problems = watch(page);
      await page.goto('./#/webhooks');
      await expect(row(page, 'Mobile')).toBeVisible();
      if (await page.evaluate(() => document.documentElement.dataset.theme) !== theme) await page.getByRole('button', { name: 'Toggle theme' }).click();
      await page.getByRole('button', { name: 'New webhook' }).click();
      const form = page.getByRole('dialog').filter({ has: page.getByRole('heading', { name: 'New webhook' }) });
      const format = form.getByLabel('Format');
      await expect(format.getByRole('option')).toHaveText(['ntfy', 'Gotify', 'Discord', 'Generic JSON']);
      for (const [name, placeholder, help, token] of [
        ['ntfy', 'https://ntfy.sh/my-topic', 'The address of the topic.', 'Token (optional)'],
        ['Gotify', 'https://gotify.example.com', 'The address of the Gotify server, without /message.', 'Token'],
        ['Discord', 'https://discord.com/api/webhooks/…', 'copy the webhook URL', null],
        ['Generic JSON', 'https://hooks.example.com/path', 'Where your script or your app receives the JSON.', 'Token (optional)'],
      ]) {
        await format.selectOption(name);
        await expect(form.getByLabel('Address')).toHaveAttribute('placeholder', placeholder);
        await expect(form.locator('#wh-address-help')).toContainText(help);
        if (token) await expect(form.getByLabel(token, { exact: true })).toBeVisible();
        else await expect(form.getByLabel(/^Token/)).toHaveCount(0);
        await shot(page, `form-${name.split(' ')[0].toLowerCase()}-${theme}`);
        await fits(page);
      }
      expect(problems).toEqual([]);
    });
  }
}

test('each app has its address and its token checked, and a format without a token forgets it', async ({ page }) => {
  await page.goto('./#/webhooks');
  const form = await add(page, 'Phone', 'https://ntfy.sh', '', 'ntfy');
  await confirmIdentity(page);
  const save = form.getByRole('button', { name: 'Add webhook' });
  const alert = (text) => form.getByRole('alert').filter({ hasText: text });
  await expect(alert('must be that of a topic, like https://ntfy.sh/my-topic')).toBeVisible();
  await form.getByLabel('Format').selectOption('Gotify');
  await form.getByLabel('Address').fill('https://gotify.example.com');
  await save.click();
  await expect(alert('is required')).toBeVisible();
  await form.getByLabel('Token', { exact: true }).fill('A.app-t0ken');
  await save.click();
  await expect(form).toBeHidden();
  const line = row(page, 'Phone');
  await expect(line).toContainText('https://gotify.example.com');
  await expect(line).toContainText('with a token');
  await expect(line).toContainText('Gotify');

  await line.getByRole('button', { name: 'Edit' }).click();
  const edit = page.getByRole('dialog').filter({ has: page.getByRole('heading', { name: 'Edit Phone' }) });
  await expect(edit.getByLabel('Remove the token')).toHaveCount(0);
  await edit.getByLabel('Format').selectOption('Discord');
  await expect(edit.getByText('This format has no token: the current one is removed.')).toBeVisible();
  await edit.getByLabel('Address').fill('https://discord.com/api/webhooks/123/s3cret');
  await edit.getByRole('button', { name: 'Save' }).click();
  await expect(edit).toBeHidden();
  await expect(line).toContainText('https://discord.com');
  await expect(line).toContainText('Discord');
  await expect(line).not.toContainText('with a token');
});

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`a webhook leads to a route of this server, or to the local network (${width} px, ${theme})`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      const problems = watch(page);
      await page.goto('./#/routes');
      await expect(page.getByRole('heading', { level: 1, name: 'Routes' })).toBeVisible();
      if (await page.evaluate(() => document.documentElement.dataset.theme) !== theme) await page.getByRole('button', { name: 'Toggle theme' }).click();
      const routes = await call(page, 'GET', '/api/routes');
      const route = routes.find((r) => r.enabled && !r.path_prefix);
      const access = (auth) => call(page, 'PUT', `/api/routes/${route.id}`, { ...route, hub: { ...route.hub, visibility: 'users' }, auth, allow_list: null });
      await access('none');
      await page.goto('./#/webhooks');

      // The route: what it cannot announce, and a test that says why it fails.
      const form = await add(page, 'Phone', `https://${route.host}/topic`, '', 'ntfy');
      await confirmIdentity(page);
      await expect(form).toBeHidden();
      await expect(page.getByRole('status').filter({ hasText: 'it cannot announce a failure of Caddy or of the server. Add another Destination' })).toBeVisible();
      const phone = row(page, 'Phone');
      await expect(phone).toContainText('Route of this server: cannot announce a failure of Caddy or of the server');
      await phone.getByRole('button', { name: 'Send a test' }).click();
      await expect(phone.getByRole('status')).toHaveText('Test sent: the webhook answered HTTP 200.');
      await access('authelia');
      await phone.getByRole('button', { name: 'Send a test' }).click();
      await expect(phone.getByRole('status')).toHaveText('The test was not sent: its route is not Public.');

      // The local network: the Owner's explicit choice, with a warning for HTTP.
      await page.getByRole('button', { name: 'New webhook' }).click();
      const local = page.getByRole('dialog').filter({ has: page.getByRole('heading', { name: 'New webhook' }) });
      await local.getByLabel('Name').fill('Home automation');
      await local.getByLabel('Format').selectOption('Generic JSON');
      await local.getByLabel('Address').fill('http://homeassistant.lan:8123/api/webhook/s3cret');
      const warning = local.getByText('With HTTP, the messages and the token can be read on the network.');
      await expect(warning).toHaveCount(0);
      const save = local.getByRole('button', { name: 'Add webhook' });
      await save.click();
      await expect(local.getByRole('alert').filter({ hasText: 'must start with https://' })).toBeVisible();
      await local.getByLabel('On the local network').check();
      await expect(warning).toBeVisible();
      await expect(local.locator('#wh-address-help')).toContainText('Docker’s networks are refused.');
      await shot(page, `local-form-${theme}`);
      await fits(page);
      await save.click();
      await expect(local).toBeHidden();
      const home = row(page, 'Home automation');
      await expect(home).toContainText('http://homeassistant.lan:8123');
      await expect(home).toContainText('Local network, not encrypted');
      await expect(page.locator('body')).not.toContainText('s3cret');
      await home.getByRole('button', { name: 'Edit' }).click();
      const edit = page.getByRole('dialog').filter({ has: page.getByRole('heading', { name: 'Edit Home automation' }) });
      await expect(edit.getByLabel('On the local network')).toBeChecked();
      await expect(edit.getByText('With HTTP, the messages and the token can be read on the network.')).toBeVisible();
      await edit.getByRole('button', { name: 'Cancel' }).click();
      await expect(page.locator('.toast')).toHaveCount(0, { timeout: 15000 });
      await shot(page, `places-${theme}`);
      await fits(page);
      expect(problems).toEqual([]);
    });
  }
}

test('hosts of Marineris itself are refused, on the local network too', async ({ page }) => {
  await page.goto('./#/webhooks');
  const form = await add(page, 'Itself', 'https://mars.example/in');
  await confirmIdentity(page);
  const refused = form.getByRole('alert').filter({ hasText: 'must not be on the host of the web interface or of a sign-in portal' });
  await expect(refused).toBeVisible();
  await form.getByLabel('On the local network').check();
  await form.getByLabel('Address').fill('http://auth.mars.example/in');
  await form.getByRole('button', { name: 'Add webhook' }).click();
  await expect(refused).toBeVisible();
  await form.getByLabel('Address').fill('http://127.0.0.1/in');
  await form.getByRole('button', { name: 'Add webhook' }).click();
  await expect(form.getByRole('alert').filter({ hasText: 'must be on the local network' })).toBeVisible();
});

test('an Administrator who is not the Owner tests and deletes a webhook of the local network, and changes none', async ({ page }) => {
  await page.goto('./#/webhooks');
  await page.getByRole('button', { name: 'New webhook' }).click();
  await page.getByLabel('On the local network').check();
  await page.getByRole('button', { name: 'Cancel' }).click();
  await add(page, 'Public');
  await confirmIdentity(page);
  await expect(row(page, 'Public')).toBeVisible();
  await call(page, 'POST', '/api/webhooks', { name: 'Home', format: 'generic', address: 'http://nas/in', local: true });
  await handOver(page);
  await page.getByRole('link', { name: 'Webhooks', exact: true }).click();
  const home = row(page, 'Home');
  await expect(home.getByRole('button', { name: 'Edit' })).toBeDisabled();
  await expect(row(page, 'Public').getByRole('button', { name: 'Edit' })).toBeEnabled();
  await home.getByRole('button', { name: 'Send a test' }).click();
  await expect(home.getByRole('status')).toHaveText('Test sent: the webhook answered HTTP 200.');
  await page.getByRole('button', { name: 'New webhook' }).click();
  await expect(page.getByLabel('Address')).toBeVisible();
  await expect(page.getByLabel('On the local network')).toHaveCount(0);
  await page.getByRole('button', { name: 'Cancel' }).click();
  await home.getByRole('button', { name: 'Delete' }).click();
  await expect(home).toHaveCount(0);
});
