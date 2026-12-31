// Network shares in the Mounts tab: created, corrected, refused, read.
import { test, expect } from '@playwright/test';
import { confirmIdentity, handOver, shot, watch } from './helpers.js';

const compose = `services:
  jellyfin:
    image: jellyfin/jellyfin:10.11
    volumes:
      - config:/config
      - films:/films:ro
      - photos:/photos
  tools:
    image: alpine:3
    volumes:
      - films:/films
volumes:
  config: {}
  films:
    driver_opts:
      type: nfs
      o: "addr=nas.example.com,nfsvers=4.1,soft" # the player hangs otherwise
      device: ":/volume1/films"
  photos:
    driver_opts: {type: cifs, o: "username=u,password=hunter22", device: //nas/photos}
`;

async function save(page, file) {
  await page.goto('./#/stacks/media');
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await page.getByLabel('compose.yaml', { exact: true }).fill(file);
}
async function openMounts(page, file = compose) {
  await save(page, file);
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText('Stack media saved')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeEnabled(); // the services are those of the new file
  await showMounts(page);
}
async function showMounts(page) {
  await page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: /jellyfin/ }).click();
  await page.getByRole('tab', { name: 'Mounts' }).click();
}
const mount = (page, n) => page.getByRole('group', { name: `Mount ${n}`, exact: true });
async function wantFile(page, want) {
  await expect(page.getByText(/jellyfin saved/)).toBeVisible();
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await expect(page.getByLabel('compose.yaml', { exact: true })).toHaveValue(want);
}

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`a share is filled in, refused, then opened at ${width} px, ${theme}`, async ({ page }) => {
      const problems = watch(page);
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.setViewportSize({ width, height: 900 });
      await openMounts(page);
      await expect(mount(page, 2)).toContainText('NFS share nas.example.com:/volume1/films, also used by tools.');
      await expect(mount(page, 3)).toContainText('SMB share. Edit it in compose.yaml');
      await expect(page.getByText('hunter22')).toHaveCount(0);
      await page.getByRole('button', { name: 'Edit share films (mount 2)' }).click();
      const films = page.getByRole('group', { name: 'NFS share films' });
      await expect(films.getByLabel('Server')).toHaveValue('nas.example.com');
      await expect(films.getByLabel('NFS version')).toHaveValue('4.1');
      await expect(films.getByLabel('Other options')).toHaveValue('soft');

      await page.getByRole('button', { name: '+ Add mount' }).click();
      await page.getByLabel('Mount 4 volume').selectOption('new');
      await page.getByLabel('Mount 4 new volume name').fill('music');
      await page.getByLabel('Mount 4 path in the container').fill('/music');
      await page.getByLabel('Mount 4 kind of volume').selectOption('NFS');
      const music = page.getByRole('group', { name: 'NFS share music' });
      await music.getByLabel('Server').fill('192.168.1.10');
      await music.getByLabel('Exported folder').fill('music');
      await music.getByLabel('NFS version').selectOption('3');
      await page.getByRole('button', { name: 'Save', exact: true }).click();
      const folder = music.getByLabel('Exported folder');
      await expect(folder).toBeFocused();
      await expect(folder).toHaveAttribute('aria-invalid', 'true');
      await expect(folder).toHaveAccessibleDescription(/must start with \/.*as the NFS server gives it/);
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
      await shot(page, `shares-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

test('a new share, by keyboard, is saved with the mount', async ({ page }) => {
  const problems = watch(page);
  await openMounts(page);
  await page.getByRole('button', { name: '+ Add mount' }).focus();
  await page.keyboard.press('Enter');
  await page.getByLabel('Mount 4 volume').selectOption('new');
  await page.getByLabel('Mount 4 kind of volume').selectOption('NFS');
  await page.getByLabel('Mount 4 new volume name').focus();
  await page.keyboard.type('films');
  await page.keyboard.press('Tab');
  await page.keyboard.type('/music');
  await page.getByRole('group', { name: 'NFS share films' }).getByLabel('Server').focus();
  await page.keyboard.type('nas');
  await page.keyboard.press('Tab');
  await page.keyboard.type('/music');
  await page.keyboard.press('Tab'); // the version
  await page.keyboard.press('Tab');
  await page.keyboard.type('noatime');
  await page.keyboard.press('Tab');
  await page.keyboard.press('Space');
  await page.getByRole('button', { name: 'Save', exact: true }).press('Enter');
  // The name is taken: said at the name.
  const name = page.getByLabel('Mount 4 new volume name');
  await expect(name).toBeFocused();
  await expect(name).toHaveAccessibleDescription(/already has a volume named "films"/);
  await name.fill('music');
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeEnabled(); // a key does not wait for it
  await page.getByRole('button', { name: 'Save', exact: true }).press('Enter');
  await wantFile(page, compose.replace('      - photos:/photos\n', '      - photos:/photos\n      - music:/music\n')
    + '  music:\n    driver: local\n    driver_opts:\n      type: nfs\n      o: "addr=nas,nfsvers=4,ro,nosuid,nodev,noatime"\n      device: ":/music"\n');
  expect(problems).toEqual([]);
});

test('one folder of a share is mounted, as of any volume', async ({ page }) => {
  await openMounts(page);
  await page.getByLabel('Mount 2 sub-folder').fill('series');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await wantFile(page, compose.replace('- films:/films:ro\n      - photos', '- type: volume\n        source: films\n        target: /films\n        read_only: true\n        volume:\n          subpath: series\n      - photos'));
});

test('a share is corrected in the file, and one that was only opened is not written', async ({ page }) => {
  await openMounts(page);
  await page.getByRole('button', { name: 'Edit share films (mount 2)' }).press('Enter');
  const films = page.getByRole('group', { name: 'NFS share films' });
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();
  await films.getByLabel('Server').fill('192.168.1.10:/films');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(films.getByLabel('Server')).toBeFocused();
  await expect(films.getByLabel('Server')).toHaveAccessibleDescription(/the folder has its own field/);
  await films.getByLabel('Server').fill('192.168.1.10');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await wantFile(page, compose.replace('addr=nas.example.com,nfsvers=4.1,soft', 'addr=192.168.1.10,nfsvers=4.1,soft,nosuid,nodev'));
});

test('the shares of a locked stack are read by all, and changed by the Owner', async ({ page }) => {
  await save(page, compose.replace('    volumes:', '    privileged: true\n    volumes:'));
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await page.getByRole('button', { name: 'Accept and deploy' }).click();
  await confirmIdentity(page);
  await expect(page.getByText('media deployed')).toBeVisible();
  await handOver(page);
  await page.goto('./#/stacks/media');
  await showMounts(page);
  await page.getByRole('button', { name: 'View share films (mount 2)' }).click();
  const films = page.getByRole('group', { name: 'NFS share films' });
  await expect(films.getByLabel('Server')).toHaveValue('nas.example.com');
  for (const field of [...await films.getByRole('textbox').all(), films.getByRole('combobox'), films.getByRole('checkbox')]) await expect(field).toBeDisabled();
});
