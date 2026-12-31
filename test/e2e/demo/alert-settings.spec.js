// The Settings tab of the Alerts page.
import { test, expect } from '@playwright/test';
import { call, confirmIdentity, shot, watch } from './helpers.js';

const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);

for (const width of [1280, 390]) {
  test(`what opens an Alert is chosen, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/alerts');
    await page.getByRole('navigation', { name: 'Alerts' }).getByRole('link', { name: 'Settings' }).click();
    await expect(page).toHaveURL(/#\/alerts\/settings$/);
    const form = page.getByRole('form', { name: 'Alert settings' });
    const type = (name) => form.getByRole('checkbox', { name, exact: true });
    const save = () => form.getByRole('button', { name: 'Save' }).click();
    const saved = page.getByText('Alert settings saved');
    await expect(form.getByRole('checkbox')).toHaveCount(11);
    for (const box of await form.getByRole('checkbox').all()) await expect(box).toBeChecked();
    await expect(type('Service stopped')).toHaveAccessibleDescription('A service ended by itself with an error, and is still down two minutes later.');

    // A threshold: its limits, and its error next to it.
    const [disk, memory] = [form.locator('#al-disk_percent'), form.locator('#al-memory_percent')];
    await expect(disk).toHaveValue('90');
    await expect(memory).toHaveValue('95');
    await expect(disk).toHaveAccessibleDescription(/50 to 99 %\. The Alert is critical from 95 %\./);
    await disk.fill('97');
    await expect(disk).toHaveAccessibleDescription(/The Alert is critical from the start\./);
    await disk.fill('100');
    await save();
    await confirmIdentity(page);
    await expect(disk).toHaveAccessibleDescription(/must be between 50 and 99 %/);
    await expect(disk).toHaveAttribute('aria-invalid', 'true');
    await shot(page, 'alert-settings-refused');
    await disk.fill('85');
    await type('Memory nearly full').uncheck();
    await expect(memory).toHaveCount(0);

    // A service left out, by keyboard.
    const services = form.getByRole('combobox', { name: 'Services left out' });
    await services.fill('scanner');
    await services.press('Enter');
    await services.press('Escape');
    await expect(form.getByRole('list', { name: 'Chosen: Services left out' }).getByRole('listitem')).toHaveCount(1);
    // Where the Alerts go: a phone, and e-mail for the critical ones, though this
    // server has none.
    const chosen = (level) => form.getByRole('list', { name: `Chosen: ${level}` }).getByRole('listitem');
    await expect(chosen('Critical Alerts')).toHaveText(['E-mail', 'Mobile']);
    await expect(form).toContainText('No e-mail can go out: this server has no Server e-mail.');
    await form.getByRole('group', { name: 'Warnings' }).getByRole('button', { name: 'Remove Mobile' }).click();
    await expect(chosen('Warnings')).toHaveCount(0);
    await expect(form.getByRole('combobox', { name: 'Warnings' })).toHaveAttribute('placeholder', 'Web interface only');
    await type('Automatic update failed').uncheck();
    await save();
    await expect(saved).toBeVisible();
    await fits(page);
    await expect(saved).toHaveCount(0, { timeout: 15_000 });
    for (const theme of ['dark', 'light']) {
      await shot(page, `alert-settings-${theme}`);
      await page.getByRole('button', { name: 'Toggle theme' }).click();
    }

    // Its Alert closed at once, and the history says why.
    await expect(page.getByRole('link', { name: '2 open Alerts, 1 critical', exact: true })).toBeVisible();
    await page.getByRole('navigation', { name: 'Alerts' }).getByRole('link', { name: 'History' }).click();
    await expect(page.locator('tbody tr').filter({ hasText: /Automatic update failed.*documents/s })).toContainText('Its type was turned off');
    await expect(page.locator('tbody tr').filter({ hasText: 'scanner of documents' })).toContainText('The service was left out');

    // It is kept, and follows the stack.
    await call(page, 'POST', '/api/stacks/documents/rename', { name: 'papers' });
    await page.goto('./#/alerts/settings');
    await expect(disk).toHaveValue('85');
    await expect(type('Automatic update failed')).not.toBeChecked();
    await expect(form.getByRole('list', { name: 'Chosen: Services left out' })).toContainText('of papers');
    const [last] = await call(page, 'GET', '/api/audit').then((all) => all.filter((a) => a.action === 'alert.settings'));
    expect(last.details).toMatch(/^Memory nearly full: on → off; Automatic update failed: on → off; disk threshold: 90 % → 85 %; services left out: none → documents\/.*; warnings sent to: Mobile → web interface only$/);
    expect(problems).toEqual([]);
  });
}

for (const width of [1280, 390]) {
  test(`the Alerts are sent to the webhooks chosen for their level, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    page.on('dialog', (d) => d.accept());
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/alerts/settings');
    const destinations = page.getByRole('region', { name: 'Where Alerts are sent' });
    await destinations.getByRole('link', { name: 'Webhooks' }).click();
    await page.getByRole('button', { name: 'New webhook' }).click();
    const added = page.getByRole('dialog').filter({ has: page.getByRole('heading', { name: 'New webhook' }) });
    await added.getByLabel('Name').fill('Phone');
    await added.getByLabel('Address').fill('https://ntfy.sh/s3cret-topic');
    await added.getByRole('button', { name: 'Add webhook' }).click();
    await confirmIdentity(page);
    await expect(added).toBeHidden();
    await call(page, 'POST', '/api/webhooks', { name: 'Chat', format: 'generic', address: 'https://hooks.example.com/in' });

    // Offered by name, to search and choose by keyboard.
    await page.goBack();
    const field = (level) => destinations.getByRole('combobox', { name: level });
    const chosen = (level) => destinations.getByRole('list', { name: `Chosen: ${level}` }).getByRole('listitem');
    const used = { 'Critical Alerts': ['E-mail', 'Mobile'], Warnings: ['Mobile'] };
    for (const level of Object.keys(used)) {
      await field(level).fill('pho');
      await field(level).press('Enter');
      await field(level).press('Escape');
      await expect(chosen(level)).toHaveText([...used[level], 'Phone']);
    }
    await page.getByRole('form', { name: 'Alert settings' }).getByRole('button', { name: 'Save' }).click();
    await expect(page.getByText('Alert settings saved')).toBeVisible();
    await fits(page);
    await expect(page.locator('.toast')).toHaveCount(0, { timeout: 15_000 });
    for (const theme of ['dark', 'light']) {
      await destinations.scrollIntoViewIfNeeded();
      await shot(page, `destinations-${theme}`);
      await page.getByRole('button', { name: 'Toggle theme' }).click();
    }

    // The list says which one is used; a deleted one leaves both levels.
    await destinations.getByRole('link', { name: 'Webhooks' }).click();
    const row = (name) => page.getByRole('row').filter({ hasText: name });
    await expect(row('Chat')).toContainText('Not used');
    await expect(row('Phone')).not.toContainText('Not used');
    await shot(page, 'webhooks-used');
    await row('Phone').getByRole('button', { name: 'Delete' }).click();
    await expect(row('Phone')).toHaveCount(0);
    await page.goto('./#/alerts/settings');
    for (const level of Object.keys(used)) await expect(chosen(level)).toHaveText(used[level]);
    const [last] = await call(page, 'GET', '/api/audit');
    expect(last.details).toBe('ntfy.sh; no longer a Destination of the Alerts');
    expect(problems).toEqual([]);
  });
}

for (const width of [1280, 390]) {
  test(`an Administrator turns the Alerts by e-mail off in their Account, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/account');
    const choice = page.getByRole('switch', { name: 'Get the Alerts by e-mail' });
    await expect(choice).toBeChecked();
    await expect(choice).toHaveAccessibleDescription(/Sent to admin@mars\.example\./);
    await choice.click();
    await expect(page.getByText('You no longer get the Alerts by e-mail')).toBeVisible();
    await expect(choice).not.toBeChecked();
    await fits(page);
    await shot(page, 'account-alert-emails');
    // Kept on the other pages, and on the way back.
    await page.goto('./#/alerts');
    await page.goto('./#/account');
    await expect(choice).not.toBeChecked();
    expect(problems).toEqual([]);
  });
}
