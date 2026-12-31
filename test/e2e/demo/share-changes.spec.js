// A changed Network share: applying it asks first, with the services that stop.
import { test, expect } from '@playwright/test';
import { call, shot, watch } from './helpers.js';

const file = (server) => `services:
  jellyfin:
    image: jellyfin/jellyfin:10.11
    volumes:
      - data:/data
      - films:/films
  indexer:
    image: jellyfin/jellyfin:10.11
    volumes:
      - films:/films
  vpn:
    image: jellyfin/jellyfin:10.11
    network_mode: service:indexer
  other:
    image: jellyfin/jellyfin:10.11
volumes:
  data: {}
  films:
    driver_opts:
      type: nfs
      o: "addr=${server},nfsvers=4"
      device: ":/films"
`;
const question = (page) => page.getByRole('dialog', { includeHidden: false }).filter({ hasText: 'Docker has to make' });
const named = (page) => question(page).getByRole('listitem');
const waits = (page) => page.getByText('volume films: change not applied');
const kept = 'Nothing was stopped. The change of the Network share stays saved: apply it when you want.';

// The stack "media" runs with a share, whose server then changes in the file.
async function changedShare(page) {
  await page.goto('./#/stacks');
  await expect(page.getByRole('link', { name: 'media' }).first()).toBeVisible();
  await call(page, 'PUT', '/api/stacks/media', { name: 'media', compose: file('nas'), env: '' });
  await call(page, 'POST', '/api/stacks/media/deploy');
  await call(page, 'PUT', '/api/stacks/media', { name: 'media', compose: file('192.168.1.10'), env: '' });
  await page.goto('./#/stacks/media');
  await expect(waits(page)).toBeVisible();
}

async function openMounts(page, service) {
  await page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: new RegExp(`^${service}`) }).click();
  await page.getByRole('tab', { name: 'Mounts' }).click();
}

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`applying a changed share asks, by keyboard, at ${width} px, ${theme}`, async ({ page }) => {
      const problems = watch(page);
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.setViewportSize({ width, height: 900 });
      await changedShare(page);
      const apply = page.getByRole('button', { name: 'Apply changes' });
      await apply.focus();
      await page.keyboard.press('Enter');
      await expect(question(page)).toContainText('films');
      await expect(named(page)).toHaveText(['indexer', 'jellyfin', 'vpn']);
      await expect(question(page).getByRole('list', { name: /These services stop for a moment/ })).toBeVisible();
      expect(await page.evaluate(() => {
        const box = document.querySelector('dialog[open]').getBoundingClientRect();
        return box.left >= 0 && box.right <= innerWidth && document.documentElement.scrollWidth <= document.documentElement.clientWidth;
      })).toBe(true);
      await shot(page, `share-changes-${theme}`);

      // Escape cancels: the change stays, and can be applied later.
      await page.keyboard.press('Escape');
      await expect(page.getByText(kept)).toBeVisible();
      await expect(waits(page)).toBeVisible();
      await expect(page.getByText('changes not applied', { exact: true })).toBeVisible();

      await expect(apply).toBeEnabled();
      await apply.focus();
      await page.keyboard.press('Enter');
      const confirm = question(page).getByRole('button', { name: 'Stop and apply' });
      for (let i = 0; i < 3 && !(await confirm.evaluate((b) => b === document.activeElement)); i++) await page.keyboard.press('Tab');
      await expect(confirm).toBeFocused();
      await page.keyboard.press('Enter');
      await expect(page.getByText('media: changes applied')).toBeVisible();
      await expect(waits(page)).toHaveCount(0);
      expect(problems).toEqual([]);
    });
  }
}

test('saving and recreating a service saves, then asks', async ({ page }) => {
  await changedShare(page);
  await openMounts(page, 'jellyfin');
  await page.getByRole('button', { name: 'Edit share films (mount 2)' }).click();
  await page.getByRole('group', { name: 'NFS share films' }).getByLabel('Server').fill('nas2.lan');
  await page.getByRole('button', { name: 'Save & recreate' }).click();
  await expect(named(page)).toHaveText(['indexer', 'jellyfin', 'vpn']);
  expect((await call(page, 'GET', '/api/stacks/media')).compose).toContain('nas2.lan');
  await question(page).getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByText(kept)).toBeVisible();
  await expect(waits(page)).toBeVisible();
  await page.getByRole('button', { name: 'Recreate', exact: true }).click();
  await question(page).getByRole('button', { name: 'Stop and apply' }).click();
  await expect(page.getByText('jellyfin recreated')).toBeVisible();
  await expect(waits(page)).toHaveCount(0);
});

test('a list that changed is asked again', async ({ page }) => {
  await changedShare(page);
  await page.getByRole('button', { name: 'Apply changes' }).click();
  await expect(named(page)).toHaveCount(3);
  await call(page, 'PUT', '/api/stacks/media', { name: 'media', compose: file('192.168.1.10').replace(/ {2}indexer:[^]*?(?= {2}vpn:)/, '').replace('service:indexer', 'service:other'), env: '' });
  await question(page).getByRole('button', { name: 'Stop and apply' }).click();
  await expect(question(page).getByRole('alert')).toContainText('no longer what you confirmed');
  await expect(named(page)).toHaveText(['jellyfin']);
  await question(page).getByRole('button', { name: 'Stop and apply' }).click();
  await expect(page.getByText('media: changes applied')).toBeVisible();
});

test('a share that another stack uses is refused, with its name', async ({ page }) => {
  await changedShare(page);
  const volumes = await call(page, 'GET', '/api/volumes');
  const { name } = volumes.find((v) => v.stack === 'media' && v.name.endsWith('films'));
  await call(page, 'POST', '/api/stacks', { name: 'series', compose: `services:\n  a:\n    image: nginx:1\nvolumes:\n  theirs:\n    external: true\n    name: ${name}\n`, env: '' });
  await page.getByRole('button', { name: 'Apply changes' }).click();
  await expect(page.getByText(/the stack "series" uses it too/)).toBeVisible();
  await expect(question(page)).toHaveCount(0);
});

test('the list of the stacks asks too', async ({ page }) => {
  await changedShare(page);
  await page.goto('./#/stacks');
  const row = page.getByRole('row').filter({ hasText: 'media' });
  await row.getByRole('button', { name: 'Apply changes' }).click();
  await question(page).getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByText(kept)).toBeVisible();
  await row.getByRole('button', { name: 'Apply changes' }).click();
  await question(page).getByRole('button', { name: 'Stop and apply' }).click();
  await expect(page.getByText('media: changes applied')).toBeVisible();
});
