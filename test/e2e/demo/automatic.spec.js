// Which services are updated automatically, on the page of a stack.
import { test, expect } from '@playwright/test';
import { call, confirmIdentity, handOver, shot, watch } from './helpers.js';

const ofStack = (page) => page.getByRole('checkbox', { name: 'Update automatically', exact: true });
const ofService = (page, name) => page.getByRole('checkbox', { name: `Update ${name} automatically`, exact: true });
const service = (page, name) => page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: new RegExp(`^${name}`) });
const some = (page) => ofStack(page).evaluate((box) => box.indeterminate);
const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
const OWNER_ONLY = 'Only the Owner chooses, because this stack has unsafe settings';
const turnedOff = (page) => page.getByRole('status').filter({ hasText: 'no longer updated automatically, because this stack now has unsafe settings' });

for (const width of [1280, 390]) {
  test(`services are chosen one by one at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });

    // One service: the checkbox of the stack is the service's.
    await page.goto('./#/stacks/monitoring');
    await expect(ofStack(page)).not.toBeChecked();
    await ofStack(page).check();
    await expect(page.locator('.toast', { hasText: 'uptime-kuma is updated automatically from now on' })).toBeVisible();
    await expect(ofService(page, 'uptime-kuma')).toBeChecked();
    await shot(page, 'automatic-one-service');
    await ofService(page, 'uptime-kuma').uncheck();
    await expect(ofStack(page)).not.toBeChecked();

    // Several: it shows theirs.
    await page.goto('./#/stacks/media');
    await expect(ofStack(page)).toBeDisabled();
    await expect(ofStack(page)).toHaveAccessibleDescription('Choose service by service');
    await expect(ofStack(page)).not.toBeChecked();
    expect(await some(page)).toBe(false);
    await shot(page, 'automatic-none');
    await ofService(page, 'jellyfin').check();
    await expect.poll(() => some(page)).toBe(true);
    await fits(page);
    await shot(page, 'automatic-some');
    await service(page, 'jellyseerr').click();
    await expect(ofService(page, 'jellyseerr')).not.toBeChecked();
    await ofService(page, 'jellyseerr').check();
    await expect(ofStack(page)).toBeChecked();
    expect(await some(page)).toBe(false);
    await shot(page, 'automatic-all');

    // A pinned service has no active checkbox, and does not count.
    await page.goto('./#/stacks/documents');
    await expect.poll(() => some(page)).toBe(true);
    await service(page, 'scanner').click();
    await ofService(page, 'scanner').check();
    await expect(ofStack(page)).toBeChecked();
    await service(page, 'database').click();
    await expect(ofService(page, 'database')).toBeDisabled();
    await expect(ofService(page, 'database')).not.toBeChecked();
    await expect(ofService(page, 'database')).toHaveAccessibleDescription('This image is pinned');
    await fits(page);
    await shot(page, 'automatic-pinned');

    await page.goto('./#/audit');
    await expect(page.getByRole('row', { name: /stack\.service\.automatic/ })).toHaveCount(5);
    expect(problems).toEqual([]);
  });

  test(`the first unsafe setting turns them off, and only the Owner chooses again at ${width} px`, async ({ page }) => {
    const problems = watch(page);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('./#/stacks/media');
    await ofService(page, 'jellyfin').check();
    await expect(page.locator('.toast', { hasText: 'jellyfin is updated automatically from now on' })).toBeVisible();
    await service(page, 'compose').click();
    const file = page.getByLabel('compose.yaml', { exact: true });
    const before = await file.inputValue();
    await file.fill(before.replace('    container_name: jellyseerr\n', '    container_name: jellyseerr\n    privileged: true\n'));
    await page.getByRole('button', { name: 'Save', exact: true }).press('Enter');
    await expect(turnedOff(page)).toHaveText(/^\s*jellyfin is .*only you, the Owner, can choose them again\.\s*Close/);
    await expect.poll(() => some(page)).toBe(false);
    await fits(page);
    await shot(page, 'automatic-turned-off');

    // The Owner decides again, and it lasts.
    await service(page, 'jellyfin').click();
    await expect(ofService(page, 'jellyfin')).not.toBeChecked();
    await ofService(page, 'jellyfin').check();
    await expect(turnedOff(page)).toHaveCount(0);
    await page.getByRole('button', { name: 'Review and accept' }).click();
    await page.getByRole('dialog').getByRole('button', { name: /^Accept/ }).click();
    await confirmIdentity(page);
    await expect(page.locator('.toast', { hasText: 'Unsafe settings of media accepted' })).toBeVisible();
    await expect(ofService(page, 'jellyfin')).toBeChecked();
    await expect(turnedOff(page)).toHaveCount(0);

    // Another Administrator sees the choice, and does not change it.
    await handOver(page);
    await page.goto('./#/stacks/media');
    await expect(ofService(page, 'jellyfin')).toBeChecked();
    await expect(ofService(page, 'jellyfin')).toBeDisabled();
    await expect(ofService(page, 'jellyfin')).toHaveAccessibleDescription(OWNER_ONLY);
    await fits(page);
    await shot(page, 'automatic-administrator');
    // Nor while the stack waits for the Owner.
    await page.goto('./#/stacks/home');
    await expect(ofStack(page)).toBeDisabled();
    await expect(ofStack(page)).toHaveAccessibleDescription(OWNER_ONLY);
    // The others stay everyone's.
    await page.goto('./#/stacks/monitoring');
    await ofStack(page).check();
    await expect(ofService(page, 'uptime-kuma')).toBeChecked();
    expect(problems).toEqual([]);
  });
}

test('another Administrator is told what their change turned off, and what is refused is not shown as done', async ({ page }) => {
  await page.goto('./#/stacks/monitoring');
  await handOver(page);
  await page.goto('./#/stacks/monitoring');
  await ofStack(page).focus();
  await page.keyboard.press('Space');
  await expect(ofService(page, 'uptime-kuma')).toBeChecked();
  await expect(ofStack(page)).toBeFocused();

  await service(page, 'compose').click();
  const file = page.getByLabel('compose.yaml', { exact: true });
  const before = await file.inputValue();
  const unsafe = before.replace('    container_name: uptime-kuma\n', '    container_name: uptime-kuma\n    privileged: true\n');
  await file.fill(unsafe);
  await page.getByRole('button', { name: 'Save', exact: true }).press('Enter');
  await expect(turnedOff(page)).toContainText('only the Owner can choose them again');
  await expect(ofStack(page)).toBeDisabled();
  await turnedOff(page).getByRole('button', { name: 'Close' }).click();
  await expect(turnedOff(page)).toHaveCount(0);

  // The stack becomes unsafe elsewhere while its page is open.
  await call(page, 'PUT', '/api/stacks/monitoring', { compose: before });
  await page.goto('./#/stacks');
  await page.goto('./#/stacks/monitoring');
  await expect(ofStack(page)).toBeEnabled();
  await call(page, 'PUT', '/api/stacks/monitoring', { compose: unsafe });
  await ofStack(page).click();
  await expect(page.locator('.toast.error')).toContainText('only the Owner chooses');
  await expect(ofStack(page)).not.toBeChecked();
  await expect(ofStack(page)).toBeDisabled();
});
