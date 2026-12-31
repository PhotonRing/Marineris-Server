// In the Mounts tab: disks mounted later in a host folder, and one folder of a volume.
import { test, expect } from '@playwright/test';
import { shot, watch } from './helpers.js';

const compose = `services:
  jellyfin:
    image: jellyfin/jellyfin:10.11
    volumes:
      - config:/config
      - /srv/media:/media:ro # the disks
      - /srv/films:/films:rslave
      - /srv/music:/music:rshared
      - /cache
volumes:
  config: {}
`;
const file = (page) => page.getByLabel('compose.yaml', { exact: true });

async function openMounts(page) {
  await page.goto('./#/stacks/media');
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await file(page).fill(compose);
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText('Stack media saved')).toBeVisible();
  // The services are then those of the new file.
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeEnabled();
  await page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: /jellyfin/ }).click();
  await page.getByRole('tab', { name: 'Mounts' }).click();
}
const follow = (page, n) => page.getByRole('checkbox', { name: `Mount ${n}: follow disks mounted later in this folder` });
const folder = (page, n) => page.getByRole('textbox', { name: `Mount ${n} sub-folder` });

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`later disks and sub-folders at ${width} px, ${theme}`, async ({ page }) => {
      const problems = watch(page);
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.setViewportSize({ width, height: 900 });
      await openMounts(page);
      await expect(follow(page, 2)).not.toBeChecked();
      await expect(follow(page, 2)).toHaveAccessibleDescription(/does not see a disk that is mounted there once it runs/);
      await expect(follow(page, 3)).toBeChecked();
      await expect(folder(page, 1)).toHaveAccessibleDescription(/must exist already/);
      // Another propagation is for the file, and an anonymous volume has no folder to choose.
      await expect(page.getByRole('group', { name: 'Mount 4', exact: true })).toContainText('Edit it in compose.yaml');
      await expect(follow(page, 4)).toHaveCount(0);
      await expect(folder(page, 5)).toHaveCount(0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
      await shot(page, `mount-parts-${theme}`);
      await folder(page, 1).fill('../other');
      await page.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(folder(page, 1)).toBeFocused();
      await expect(folder(page, 1)).toHaveAttribute('aria-invalid', 'true');
      await expect(folder(page, 1)).toHaveAccessibleDescription(/must be a path inside the volume.*must exist already/);
      await shot(page, `mount-parts-refused-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

test('both are set by keyboard, and written in the file', async ({ page }) => {
  const problems = watch(page);
  await openMounts(page);
  await page.getByLabel('Mount 1 read-only').focus();
  for (const next of [page.getByRole('button', { name: 'Remove mount 1' }), folder(page, 1)]) {
    await page.keyboard.press('Tab');
    await expect(next).toBeFocused();
  }
  await page.keyboard.type('jellyfin/new');
  await follow(page, 2).focus();
  await page.keyboard.press('Space');
  await expect(follow(page, 2)).toBeChecked();
  await page.getByRole('button', { name: 'Save', exact: true }).focus();
  await page.keyboard.press('Enter');
  await expect(page.getByText(/jellyfin saved/)).toBeVisible();
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await expect(file(page)).toHaveValue(compose
    .replace('- config:/config\n', '- type: volume\n        source: config\n        target: /config\n        volume:\n          subpath: jellyfin/new\n')
    .replace(':ro #', ':ro,rslave #'));
  expect(problems).toEqual([]);
});

test('a mount that changes its type leaves nothing of the other behind', async ({ page }) => {
  await openMounts(page);
  await folder(page, 1).fill('films');
  await page.getByLabel('Mount 1 type').selectOption('Host folder');
  await expect(folder(page, 1)).toHaveCount(0);
  await expect(follow(page, 1)).not.toBeChecked();
  await page.getByLabel('Mount 3 type').selectOption('Volume');
  await expect(folder(page, 3)).toHaveValue('');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText(/jellyfin saved/)).toBeVisible();
});
