// The mounts and Network shares the demo opens with: "music", whose changed share is to
// be applied, and "cameras", whose share does not answer. As a visitor meets them.
import { test, expect } from '@playwright/test';
import { call, confirmIdentity, openMounts, shot, watch } from './helpers.js';

const fits = async (page) => expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
const mount = (page, n) => page.getByRole('group', { name: `Mount ${n}`, exact: true });
const button = (page, name) => page.getByRole('button', { name, exact: true });
const failure = (page) => page.getByRole('alert').filter({ hasText: 'cannot be mounted' });
// The button stays: only this says whether something is left to apply.
const notApplied = (page) => page.getByText('changes not applied', { exact: true });
const question = (page) => page.getByRole('dialog').filter({ hasText: 'Docker has to make' });
const volume = (page, name) => page.getByRole('row').filter({ has: page.getByText(name, { exact: true }) });
// Everything here is done with the keyboard alone.
const press = async (locator, key = 'Enter') => {
  await expect(locator).toBeEnabled();
  await locator.focus();
  await locator.press(key);
};
const write = async (page, field, text) => {
  await field.focus();
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.type(text);
};

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    const at = `at ${width} px, ${theme}`;
    test.describe(at, () => {
      let problems;
      test.beforeEach(async ({ page }) => {
        problems = watch(page);
        await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
        await page.setViewportSize({ width, height: 900 });
      });
      test.afterEach(() => expect(problems).toEqual([]));
      const look = async (page, name) => {
        await fits(page);
        await page.evaluate(() => scrollTo(0, 0)); // the bars that stay in sight, at the top of the picture
        await shot(page, `${name}-${theme}`);
      };

      test(`every kind of mount, and a changed share that is applied, ${at}`, async ({ page }) => {
        await page.goto('./#/stacks/music');
        await openMounts(page, 'navidrome', press);
        await expect(mount(page, 2)).toContainText('SMB share //192.168.1.20/music.');
        await expect(mount(page, 3)).toContainText('NFS share 192.168.1.20:/volume1/books/audiobooks, also used by audiobookshelf.');
        await expect(mount(page, 3)).toContainText('This change is waiting to be applied: Docker keeps the Network share as it was');
        await expect(mount(page, 4)).toContainText('/srv/playlists:/playlists:ro,z Edit it in compose.yaml');
        await expect(page.getByLabel('Mount 5 type')).toHaveValue('tmpfs');
        await look(page, 'music-mounts');
        await press(button(page, 'Edit share songs (mount 2)'));
        const songs = page.getByRole('group', { name: 'SMB share songs' });
        await expect(songs.getByLabel('Password')).toHaveValue('');
        await expect(songs.getByLabel('Password')).toHaveAccessibleDescription(/Leave empty to keep/);
        expect(await page.content()).not.toContain('not-a-real-password');
        await look(page, 'music-smb');

        // The page of the volumes has the folder that Docker still uses.
        await page.goto('./#/storage');
        await expect(volume(page, 'music_audiobooks')).toContainText('192.168.1.20:/volume1/audiobooks');
        await expect(volume(page, 'music_songs')).toContainText('//192.168.1.20/music');
        await expect(volume(page, 'cameras_recordings')).toContainText('192.0.2.30:/recordings');
        await look(page, 'volumes');
        await page.goto('./#/stacks');
        await expect(page.getByRole('row', { name: /music/ }).getByRole('button', { name: 'Apply changes' })).toBeVisible();
        await expect(page.getByRole('row', { name: /cameras/ })).toContainText('0 / 1 running');
        await look(page, 'stacks');

        await page.goto('./#/stacks/music');
        await expect(notApplied(page)).toBeVisible();
        await press(button(page, 'Apply changes'));
        await expect(question(page).getByRole('listitem')).toHaveText(['audiobookshelf', 'navidrome']);
        await look(page, 'music-question');
        await press(button(question(page), 'Stop and apply'));
        await expect(page.getByText('music: changes applied')).toBeVisible();
        await expect(notApplied(page)).toHaveCount(0);
        await page.goto('./#/storage');
        await expect(volume(page, 'music_audiobooks')).toContainText('192.168.1.20:/volume1/books/audiobooks');
      });

      test(`the Alert of a share that does not answer leads to its repair, ${at}`, async ({ page }) => {
        await page.clock.install({ time: new Date(2026, 5, 20, 15) });
        await page.goto('./#/alerts');
        const alert = page.getByRole('region', { name: 'Open Alerts' }).getByRole('listitem').filter({ hasText: 'The service "frigate" of "cameras" could not start: the Network share "cameras_recordings" could not be mounted.' });
        await expect(alert).toContainText('Critical');
        await expect(alert).toContainText('Opened 3 days ago');
        await press(alert.getByRole('link', { name: 'open' }));
        await expect(page.getByRole('heading', { name: 'cameras', exact: true })).toBeVisible();
        await press(page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: /^frigate/ }));
        await expect(page.getByText('Exited (0) 3 days ago')).toBeVisible();
        await look(page, 'cameras');

        const start = page.locator('.service-panel').getByRole('button', { name: 'Start', exact: true });
        await press(start);
        await expect(failure(page)).toContainText('The Network share "cameras_recordings" (192.0.2.30:/recordings) cannot be mounted: the machine does not answer.', { timeout: 10_000 });
        await look(page, 'cameras-refused');

        await press(page.getByRole('tab', { name: 'Mounts' }));
        await expect(page.getByLabel('Mount 3 type')).toHaveValue('tmpfs');
        await press(button(page, 'Edit share recordings (mount 2)'));
        const recordings = page.getByRole('group', { name: 'NFS share recordings' });
        await write(page, recordings.getByLabel('Server'), '192.168.1.20');
        await look(page, 'cameras-corrected');
        await press(button(page, 'Save & recreate'));
        await expect(question(page).getByRole('listitem')).toHaveText(['frigate']);
        await press(button(question(page), 'Stop and apply'));
        await expect(page.locator('.service-panel').getByText('running', { exact: true }).first()).toBeVisible();
        await expect(failure(page)).toHaveCount(0);

        await page.goto('./#/alerts');
        await expect(alert).toBeVisible(); // it has to run for five minutes
        await page.clock.runFor(6 * 60_000);
        await expect(alert).toHaveCount(0);
        await page.goto('./#/alerts/history');
        await expect(page.locator('tbody tr').first()).toContainText(/Service stopped.*frigate of cameras.*Critical.*Ended by itself/s);
        await look(page, 'cameras-history');
      });

      test(`a share is created, then deleted, and its password is not shown again, ${at}`, async ({ page }) => {
        await page.goto('./#/stacks/music');
        await openMounts(page, 'audiobookshelf', press);
        await press(button(page, '+ Add mount'));
        await page.getByLabel('Mount 3 volume').selectOption('new');
        await page.getByLabel('Mount 3 kind of volume').selectOption('SMB');
        await write(page, page.getByLabel('Mount 3 new volume name'), 'podcasts');
        await write(page, page.getByLabel('Mount 3 path in the container'), '/podcasts');
        const podcasts = page.getByRole('group', { name: 'SMB share podcasts' });
        for (const [label, text] of [['Server', '192.168.1.20'], ['Share', 'podcasts'], ['User', 'music'], ['Password', 'Zebra-typed-1'], ['UID of the files', '1000'], ['GID of the files', '1000']]) {
          await write(page, podcasts.getByLabel(label, { exact: true }), text);
        }
        await look(page, 'music-new-share');
        await press(button(page, 'Save & recreate'));
        // The changed share of the stack is asked about in the same go.
        await press(button(question(page), 'Stop and apply'));
        await expect(page.getByText('audiobookshelf recreated')).toBeVisible();
        await expect(mount(page, 3)).toContainText('SMB share //192.168.1.20/podcasts.');
        await press(button(page, 'Edit share podcasts (mount 3)'));
        await expect(podcasts.getByLabel('Password')).toHaveValue('');
        for (const address of ['stacks/music/services/audiobookshelf/mounts', 'storage', 'audit', 'containers']) {
          await page.goto(`./#/${address}`);
          await expect(page.getByRole('main')).toContainText(/music/);
          expect(await page.content()).not.toContain('Zebra-typed');
        }

        await call(page, 'POST', '/api/stacks/music/down');
        await page.goto('./#/storage');
        await press(volume(page, 'music_podcasts').getByRole('button', { name: 'Delete', exact: true }));
        const dialog = page.getByRole('dialog').filter({ hasText: 'Type the volume name to confirm' });
        await write(page, dialog.getByLabel('Type the volume name to confirm'), 'music_podcasts');
        await look(page, 'music-delete-share');
        await press(button(dialog, 'Delete'));
        if (await page.getByRole('dialog').filter({ hasText: "Confirm it's you" }).isVisible()) await confirmIdentity(page);
        await expect(volume(page, 'music_podcasts')).toHaveCount(0);
      });
    });
  }
}
