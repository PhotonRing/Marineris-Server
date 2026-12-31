// Network shares in "Volumes & networks", and what deletions say of them.
import { test, expect } from '@playwright/test';
import { call, shot, watch } from './helpers.js';

const films = '  nas:\n    driver_opts: {type: nfs, o: "addr=nas.example.com,nfsvers=4,nosuid,nodev", device: ":/volume1/a-long-folder-name/films-and-series"}\n';
const photos = '  photos:\n    driver_opts: {type: cifs, o: "username=u,password=hunter22", device: //nas/photos}\n';
const only = 'Also delete its volumes';

async function deployed(page, theme, name, volumes) {
  await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
  await page.goto('./#/stacks');
  await expect(page.getByRole('row', { name: /media/ })).toBeVisible();
  await call(page, 'POST', '/api/stacks', { name, compose: `services: {a: {image: x}}\nvolumes:\n${volumes}`, env: '' });
  await call(page, 'POST', `/api/stacks/${name}/deploy`);
}
const fits = (page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
async function shots(page, name) {
  await page.evaluate(() => Promise.all(document.getAnimations().map((a) => a.finished)));
  for (const width of [1280, 390]) {
    await page.setViewportSize({ width, height: 800 });
    expect(await fits(page)).toBe(0);
    await shot(page, name);
  }
  await page.setViewportSize({ width: 1280, height: 800 });
}

for (const theme of ['light', 'dark']) {
  test(`a share shows its type and address, and is deleted by keyboard without a word of lost data (${theme})`, async ({ page }) => {
    const problems = watch(page);
    await deployed(page, theme, 'cinema', `  data: {}\n${films}${photos}`);
    await call(page, 'POST', '/api/stacks/cinema/down');
    await page.goto('./#/storage');
    const row = (name) => page.getByRole('row').filter({ has: page.getByText(name, { exact: true }) });
    await expect(row('cinema_nas')).toContainText(/NFS\s*nas\.example\.com:\/volume1\/a-long-folder-name\/films-and-series/);
    await expect(row('cinema_photos')).toContainText(/SMB\s*\/\/nas\/photos/);
    await expect(row('cinema_data')).not.toContainText(/NFS|SMB/);
    await expect(page.getByText(/cifs|hunter22/i)).toHaveCount(0);
    await shots(page, `volumes-${theme}`);

    await row('cinema_nas').getByRole('button', { name: 'Delete' }).focus();
    await page.keyboard.press('Enter');
    const dialog = page.getByRole('dialog', { includeHidden: false });
    await expect(dialog).toContainText('the files of the NFS share nas.example.com:/volume1/a-long-folder-name/films-and-series stay on the other machine');
    await expect(dialog).not.toContainText('destroys');
    await shots(page, `volume-delete-${theme}`);
    await dialog.getByLabel('Type the volume name to confirm').focus();
    await page.keyboard.type('cinema_nas');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Enter');
    await expect(page.getByText('Volume cinema_nas deleted')).toBeVisible();
    await expect(row('cinema_nas')).toHaveCount(0);

    await row('cinema_data').getByRole('button', { name: 'Delete' }).click();
    await expect(dialog).toContainText('Deleting cinema_data permanently destroys its data.');
    expect(problems).toEqual([]);
  });

  for (const [from, open] of [
    ['the list', (page) => page.getByRole('row', { name: /cinema/ })],
    ['its page', async (page) => { await page.goto('./#/stacks/cinema'); return page.locator('.stack').first(); }],
  ]) {
    test(`a stack deleted from ${from} tells its shares from what is lost (${theme})`, async ({ page }) => {
      const problems = watch(page);
      const slug = from.replace(' ', '-');
      await deployed(page, theme, 'cinema', `  data: {}\n${films}`);
      await page.goto('./#/storage');
      await page.goto('./#/stacks');
      await (await open(page)).getByRole('button', { name: 'Delete', exact: true }).click();
      const dialog = page.getByRole('dialog', { includeHidden: false });
      const box = dialog.getByRole('checkbox');
      await expect(box).toHaveAccessibleDescription(/^Except Network shares, whose files stay on the other machine: cinema_nas, NFS share nas/);
      await expect(box).toHaveAccessibleName(`${only} (data loss)`);
      await shots(page, `stack-both-${slug}-${theme}`);
      await page.keyboard.press('Escape');

      // Once it has shares only, nothing is lost.
      await call(page, 'POST', '/api/stacks/cinema/down');
      await call(page, 'DELETE', '/api/volumes/cinema_data');
      await (await open(page)).getByRole('button', { name: 'Delete', exact: true }).click();
      await expect(box).toHaveAccessibleName(only);
      await expect(box).toHaveAccessibleDescription(/^Only Network shares, whose files stay/);
      await shots(page, `stack-shares-${slug}-${theme}`);
      await box.focus();
      await page.keyboard.press('Space');
      await dialog.getByLabel('Type the stack name to confirm').fill('cinema');
      await dialog.getByRole('button', { name: 'Delete' }).click();
      await expect(page.getByText('Stack cinema deleted')).toBeVisible();
      await page.goto('./#/storage');
      await expect(page.getByText('media_config', { exact: true })).toBeVisible();
      await expect(page.getByText('cinema_nas', { exact: true })).toHaveCount(0);
      expect(problems).toEqual([]);
    });
  }
}
