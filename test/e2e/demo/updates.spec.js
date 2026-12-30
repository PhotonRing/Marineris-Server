// An Update, its failure and a return by hand, on the page of a stack.
import { test, expect } from '@playwright/test';
import { call, progress, shot, update, watch } from './helpers.js';

const dialog = (page) => page.getByRole('dialog');
const button = (page, name) => page.getByRole('button', { name, exact: true });
const service = (page, name) => page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: new RegExp(`^${name}`) });
const said = (page) => page.locator('.update-check');
const step = (page) => progress(page).locator('[aria-current=step]');
const over = { timeout: 20_000 };
const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
const DATA = 'Its data does not: if the new version changed it, the previous one may refuse to start. Make a backup first if it matters.';
const CRASH = 'This image has no healthcheck: only a crash at start is detected.';

for (const width of [1280, 390]) {
  test(`an update is confirmed, followed and undone at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/stacks/media');
    await expect(button(page, 'Return to previous image')).toBeDisabled();
    await expect(page.getByText('No previous image to return to: there is one after an update.')).toBeVisible();

    await button(page, 'Update').click();
    await expect(dialog(page).getByRole('listitem')).toHaveText([/^jellyfin\s+Update available/, /^jellyseerr\s+Up to date/]);
    await expect(dialog(page)).toContainText(DATA);
    await expect(dialog(page)).toContainText(CRASH);
    await shot(page, 'update-dialog-stack');
    await button(page, 'Cancel').click();
    await expect(progress(page)).toHaveCount(0);

    await update(page);
    await expect(progress(page)).toBeFocused();
    for (const [name, words] of [['Downloading', 'Looking for newer images'], ['Starting', 'Starting jellyfin with its newer image'], ['Watching', 'Watching whether jellyfin starts properly']]) {
      await expect(step(page)).toHaveText(name);
      await expect(progress(page).getByRole('status')).toContainText(words);
      await shot(page, `update-${name.toLowerCase()}`);
    }
    for (const name of ['Apply changes', 'Update', 'Rename', 'Delete', 'Recreate', 'Update jellyfin']) await expect(button(page, name)).toBeDisabled();
    await page.getByRole('tab', { name: 'Icon' }).click();
    await expect(button(page, 'Set icon')).toBeEnabled();
    await page.getByRole('tab', { name: 'Overview' }).click();
    await expect(progress(page)).toContainText('jellyfin now has its newer image.', over);
    await expect(said(page)).toContainText('Up to date');
    await expect(page.getByText('Previous image: replaced just now.')).toBeVisible();
    await fits(page);
    await shot(page, 'update-updated');

    await update(page);
    await expect(progress(page)).toContainText('Already up to date', over);
    await shot(page, 'update-up-to-date');

    await button(page, 'Return to previous image').click();
    await expect(dialog(page).getByRole('listitem')).toHaveText([/^jellyfin\s+image replaced just now/]);
    await expect(dialog(page)).toContainText('The data does not: if the newer version changed it');
    await expect(dialog(page)).toContainText(CRASH);
    await shot(page, 'return-dialog');
    await dialog(page).getByRole('button', { name: 'Return', exact: true }).click();
    await expect(progress(page)).toContainText('Returning jellyfin to its previous image');
    await shot(page, 'return-running');
    await expect(progress(page)).toContainText('jellyfin is back to its previous image', over);
    await expect(said(page)).toContainText(/Update available\s+You returned from it/);
    await expect(button(page, 'Return to previous image')).toBeDisabled();
    await fits(page);
    await shot(page, 'return-returned');
    expect(problems).toEqual([]);
  });

  test(`an update that fails brings the previous image back at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/stacks/documents');
    await service(page, 'paperless').click();
    await button(page, 'Update paperless').click();
    await expect(dialog(page).getByRole('listitem')).toHaveCount(1);
    await expect(dialog(page)).not.toContainText(CRASH);
    await shot(page, 'update-dialog-service');
    await dialog(page).getByRole('button', { name: 'Update', exact: true }).click();

    // Left, seen on the list, and opened again.
    await expect(step(page)).toHaveText('Downloading');
    await page.goto('./#/stacks');
    await expect(page.getByRole('row', { name: /documents/ }).getByText('Update running')).toBeVisible();
    await shot(page, 'update-list');
    await page.goto('./#/stacks/documents');
    await expect(step(page)).toHaveText('Returning', over);
    await expect(progress(page)).toContainText(/its healthcheck fails\.\s*The previous image is coming back\./);
    await shot(page, 'update-returning');

    await expect(progress(page)).toContainText('The update failed: the previous image is back', over);
    await expect(progress(page)).toContainText('Only the image came back, not the data.');
    await expect(service(page, 'paperless')).toContainText('Update available');
    await expect(said(page)).toContainText(/Update available\s+The last try failed/);
    await fits(page);
    await shot(page, 'update-returned');
    await service(page, 'database').click();
    await expect(button(page, 'Update database')).toBeDisabled(); // pinned
    await page.getByRole('group', { name: 'Last update' }).getByRole('button', { name: 'Logs of paperless' }).click();
    await expect(page.getByRole('heading', { name: 'paperless' })).toBeVisible();
    await expect(page.getByRole('tab', { name: 'Logs' })).toBeFocused();
    await expect(page.getByRole('region', { name: 'Log of paperless' })).toContainText('documents-paperless-1: started');
    await expect(page).toHaveURL(/#\/stacks\/documents\/services\/paperless\/logs$/);

    // The whole stack has a private image, which cannot be downloaded.
    await button(page, 'Update').click();
    await expect(dialog(page).getByRole('listitem')).toHaveText([/^paperless\s+Update available\s+The last try failed/, /^scanner\s+Cannot be checked/]);
    await dialog(page).getByRole('button', { name: 'Update', exact: true }).click();
    await expect(progress(page)).toContainText(/The update stopped before it changed anything.*scanner: The registry asks for a sign-in/, over);
    await expect(progress(page)).not.toContainText('docker');
    await fits(page);
    await shot(page, 'update-download-failed');
    expect(problems).toEqual([]);
  });
}

test('one update runs at a time, and the keyboard is enough', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks/media');
  await expect(button(page, 'Update')).toBeEnabled();
  await call(page, 'POST', '/api/stacks/monitoring/update');
  await button(page, 'Update').focus();
  await page.keyboard.press('Enter');
  await expect(dialog(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.locator('dialog li')).toHaveCount(0);
  await expect(button(page, 'Update')).toBeFocused();
  await page.keyboard.press('Enter');
  for (const name of ['Close', 'Cancel', 'Update']) {
    await expect(dialog(page).getByRole('button', { name, exact: true })).toBeFocused();
    if (name !== 'Update') await page.keyboard.press('Tab');
  }
  await page.keyboard.press('Enter');
  await expect(step(page)).toHaveText('Waiting');
  await expect(progress(page)).toBeFocused();
  await expect(progress(page)).toContainText('once the update of another stack is over');
  await expect(step(page)).toHaveText('Downloading', over);
  await expect(progress(page)).toContainText('jellyfin now has its newer image.', over);
  const { update: made } = await call(page, 'GET', '/api/stacks/media/services');
  expect(made).toMatchObject({ outcome: 'updated', updated: ['jellyfin'] });
  expect(problems).toEqual([]);
});
