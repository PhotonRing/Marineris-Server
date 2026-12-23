import { test, expect } from '@playwright/test';
import { call, shot, watch } from './helpers.js';

for (const [from, open] of [
  ['the list', (page) => page.goto('./#/stacks').then(() => page.getByRole('row', { name: /media/ }))],
  ['its page', (page) => page.goto('./#/stacks/media').then(() => page.locator('.stack').first())],
]) {
  test(`a stack deleted from ${from} with its volumes tells which one stays, and for whom`, async ({ page }) => {
    const problems = watch(page);
    await page.goto('./#/stacks');
    await expect(page.getByRole('row', { name: /media/ })).toBeVisible();
    await call(page, 'POST', '/api/stacks', { name: 'player', compose: 'services: {a: {image: x}}\nvolumes: {films: {external: true, name: media_config}}\n', env: '' });
    await (await open(page)).getByRole('button', { name: 'Delete', exact: true }).click();
    const dialog = page.getByRole('dialog', { includeHidden: false });
    await dialog.getByLabel(/Also delete its volumes/).check();
    await dialog.getByLabel('Type the stack name to confirm').fill('media');
    await dialog.getByRole('button', { name: 'Delete' }).click();
    const toast = page.locator('.toast', { hasText: 'Stack media deleted, except:' });
    await expect(toast).toContainText('Volume media_config: the stack player uses it');
    await shot(page, `kept-volumes-${from.replace(' ', '-')}`);
    await expect(page.getByRole('row', { name: /player/ })).toBeVisible();
    await page.setViewportSize({ width: 390, height: 800 });
    await expect(toast).toBeInViewport({ ratio: 1 });
    await shot(page, `kept-volumes-${from.replace(' ', '-')}`);
    await page.goto('./#/storage');
    await expect(page.getByText('media_config', { exact: true })).toBeVisible();
    await expect(page.getByText('media_requests', { exact: true })).toHaveCount(0);
    expect(problems).toEqual([]);
  });
}

test('a new stack that would open the data of a renamed one is refused, and says why', async ({ page }) => {
  await page.goto('./#/stacks');
  await expect(page.getByRole('row', { name: /media/ })).toBeVisible();
  await call(page, 'POST', '/api/stacks/media/rename', { name: 'movies' });
  await page.getByRole('button', { name: 'New stack' }).click();
  const dialog = page.getByRole('dialog', { includeHidden: false });
  await dialog.getByLabel('Name', { exact: true }).fill('media');
  await dialog.getByLabel(/compose/i).first().fill('services: {a: {image: x}}\nvolumes: {config: {}}\n');
  await dialog.getByRole('button', { name: 'Check policy' }).click();
  await expect(dialog.getByText(/holds the data of the stack "movies"/)).toBeVisible();
});
