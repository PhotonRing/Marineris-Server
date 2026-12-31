// A change to a volume that Docker already has: said next to it, for as long as it is there.
import { test, expect } from '@playwright/test';
import { shot, watch } from './helpers.js';

const file = (data, films) => `services:
  jellyfin:
    image: jellyfin/jellyfin:10.11
    volumes:
      - data:/data
      - films:/films
volumes:
  data:
${data}  films:
${films}`;
const share = (server) => `    driver_opts:
      type: nfs
      o: "addr=${server},nfsvers=4"
      device: ":/films"
`;
const kept = 'This change is not applied: Docker cannot change a volume without deleting its data.';
const waits = 'This change is waiting to be applied';

const openFile = (page) => page.getByRole('button', { name: /compose\.yaml/ }).click();
async function openMounts(page) {
  await page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: /jellyfin/ }).click();
  await page.getByRole('tab', { name: 'Mounts' }).click();
}
async function saveFile(page, text, button = 'Save') {
  await openFile(page);
  await page.getByLabel('compose.yaml', { exact: true }).fill(text);
  await page.getByRole('button', { name: button, exact: true }).click();
  await expect(page.getByRole('button', { name: button, exact: true })).toBeEnabled();
}
const mount = (page, n) => page.getByRole('group', { name: `Mount ${n}`, exact: true });
const changes = (page) => page.getByRole('list', { name: 'Changes to volumes' }).getByRole('listitem');

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`a change that is not applied is said, both ways, at ${width} px, ${theme}`, async ({ page }) => {
      const problems = watch(page);
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.setViewportSize({ width, height: 900 });
      await page.goto('./#/stacks/media');
      await saveFile(page, file('', share('nas')), 'Save & apply');
      await expect(page.getByText(/change not applied/)).toHaveCount(0);
      await openMounts(page);
      await expect(mount(page, 2)).toContainText('NFS share nas:/films');
      await expect(page.getByText(waits)).toHaveCount(0);

      await saveFile(page, file(share('nas'), ''));
      await expect(page.getByText('volumes data, films: changes not applied')).toBeVisible();
      await expect(changes(page)).toHaveText([`Volume data: ${kept} To use the Network share, declare it under another volume name.`, new RegExp(`^Volume films: ${waits}`)]);
      await shot(page, `volume-changes-file-${theme}`);
      // Neither is changed without a question (share-changes.spec.js).
      await page.getByRole('button', { name: 'Apply changes' }).click();
      await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click();
      await expect(page.getByText('Nothing was stopped')).toBeVisible();
      await openMounts(page);
      await expect(mount(page, 1)).toContainText(kept);
      await expect(mount(page, 2)).toContainText(waits);
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
      await shot(page, `volume-changes-${theme}`);

      await saveFile(page, file('', share('nas')));
      await expect(changes(page)).toHaveCount(0);
      await expect(page.getByText(/changes? not applied/)).toHaveCount(1); // the file itself, saved since
      expect(problems).toEqual([]);
    });
  }
}

test('a share corrected in its form waits, also after a rename', async ({ page }) => {
  await page.goto('./#/stacks/media');
  await saveFile(page, file('', share('nas')), 'Save & apply');
  await openMounts(page);
  await page.getByRole('button', { name: 'Edit share films (mount 2)' }).click();
  await page.getByRole('group', { name: 'NFS share films' }).getByLabel('Server').fill('192.168.1.10');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(mount(page, 2)).toContainText(waits);
  await expect(mount(page, 1)).not.toContainText('This change');
  await page.getByRole('button', { name: 'Rename' }).click();
  await page.getByRole('dialog').getByRole('textbox').fill('cinema');
  await page.getByRole('dialog').getByRole('button', { name: 'Rename' }).click();
  await expect(page).toHaveURL(/stacks\/cinema/);
  await expect(page.getByText('volume films: change not applied')).toBeVisible();
});
