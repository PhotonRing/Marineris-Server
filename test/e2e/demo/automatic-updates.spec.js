// What the automatic updates of the night leave to read: one that failed, and a
// stack they skip.
import { test, expect } from '@playwright/test';
import { call, changeSettings, shot, update, progress, watch } from './helpers.js';

const notice = (page) => page.getByRole('group', { name: 'Automatic update of documents' });
const close = (page) => notice(page).getByRole('button', { name: 'Close', exact: true });
const service = (page, name) => page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: new RegExp(`^${name}`) });
const skipped = (page) => page.getByText('Automatic updates skip this stack for now:');
const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);

for (const width of [1280, 390]) {
  test(`an automatic update that failed is told until someone closes it, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/dashboard');
    await expect(notice(page)).toContainText('documents · The automatic update failed: the previous image is back');
    await expect(notice(page)).toContainText('paperless did not start properly: its healthcheck fails.');
    await expect(notice(page)).toContainText('This image is not tried again automatically, only a newer one.');
    await fits(page);
    await shot(page, 'night-dashboard');

    // On the page of the stack: once, although it is its last update.
    await notice(page).getByRole('link', { name: 'documents' }).click();
    await expect(notice(page)).toContainText('The automatic update failed');
    await expect(progress(page)).toHaveCount(0);
    await expect(service(page, 'paperless')).toContainText('Update available');
    await fits(page);
    await shot(page, 'night-stack');
    await notice(page).getByRole('button', { name: 'Logs of paperless' }).click();
    await expect(page.getByRole('tab', { name: 'Logs' })).toBeFocused();

    // An update by hand that fails too is told apart.
    await update(page, 'Update paperless');
    await expect(progress(page)).toContainText('The update failed: the previous image is back', { timeout: 20_000 });
    await expect(notice(page)).toBeVisible();
    await shot(page, 'night-and-by-hand');

    await close(page).press('Enter');
    await expect(page.locator('.toast')).toContainText('Closed for every Administrator');
    await expect(notice(page)).toHaveCount(0);
    await expect(page.locator('.update-check')).toContainText('The last try failed');
    await page.goto('./#/dashboard');
    await expect(page.getByText('containers running')).toBeVisible();
    await expect(notice(page)).toHaveCount(0);
    await page.goto('./#/audit');
    await expect(page.getByRole('row', { name: /stack\.automatic_failure\.close.*documents/ })).toBeVisible();
    await expect(page.getByRole('row', { name: /Marineris.*stack\.update\.end.*documents/ })).toBeVisible();
    expect(problems).toEqual([]);
  });

  test(`a stack that the automatic updates skip says why, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/stacks/backup');
    await expect(skipped(page)).toContainText('its file has settings that Marineris refuses. They have to be corrected first.');
    await fits(page);
    await shot(page, 'night-skipped');

    // It goes with its reason.
    await page.goto('./#/stacks/documents');
    await expect(notice(page)).toBeVisible();
    await expect(skipped(page)).toHaveCount(0);
    const { compose } = await call(page, 'GET', '/api/stacks/documents');
    await call(page, 'PUT', '/api/stacks/documents', { compose: `${compose}# seen\n` });
    await expect(skipped(page)).toContainText('compose.yaml was saved but not applied. Press “Apply changes” first.', { timeout: 10_000 });
    await shot(page, 'night-not-applied');
    await page.getByRole('button', { name: 'Apply changes' }).click();
    await expect(skipped(page)).toHaveCount(0);
    await changeSettings(page, { update_check_enabled: false });
    await expect(skipped(page)).toContainText('the daily check for updates is off', { timeout: 10_000 });
    expect(problems).toEqual([]);
  });

  test(`the dialog names what is recreated with a service, at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/stacks/documents');
    await service(page, 'paperless').click();
    const line = page.getByRole('dialog').getByRole('listitem').filter({ hasText: /^paperless/ });
    for (const [name, picture] of [['Update paperless', 'followers-service'], ['Update', 'followers-stack']]) {
      await page.getByRole('button', { name, exact: true }).click();
      await expect(line).toContainText('scanner is recreated with it, because it shares its network or its processes.');
      await fits(page);
      await shot(page, picture);
      await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click();
    }
    expect(problems).toEqual([]);
  });
}
