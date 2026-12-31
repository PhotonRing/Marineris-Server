// SMB shares in the Mounts tab, and their password in .env.
import { test, expect } from '@playwright/test';
import { openMounts, openMountsOf, shot, watch } from './helpers.js';

const compose = `services:
  jellyfin:
    image: jellyfin/jellyfin:10.11
    user: "1000:100"
    volumes:
      - config:/config
      - photos:/photos
volumes:
  config: {}
  photos:
    driver_opts: {type: cifs, o: "username=u,password=hunter22,uid=1000,gid=1000,vers=3.0", device: "//nas/photos"}
`;
const env = 'TZ=Europe/Paris\n';

const save = (page) => page.getByRole('button', { name: 'Save', exact: true });
async function wantFiles(page, file, variables) {
  await expect(page.getByText(/jellyfin saved/)).toBeVisible();
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await expect(page.getByLabel('compose.yaml', { exact: true })).toHaveValue(file);
  await expect(page.getByLabel(/^\.env/)).toHaveValue(variables);
}

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`an SMB share is filled in, refused, then opened at ${width} px, ${theme}`, async ({ page }) => {
      const problems = watch(page);
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.setViewportSize({ width, height: 900 });
      await openMountsOf(page, compose, env);
      await expect(page.getByRole('group', { name: 'Mount 2', exact: true })).toContainText('SMB share //nas/photos.');
      await page.getByRole('button', { name: 'Edit share photos (mount 2)' }).click();
      const photos = page.getByRole('group', { name: 'SMB share photos' });
      await expect(photos.getByLabel('User')).toHaveValue('u');
      await expect(photos.getByLabel('Password')).toHaveValue('');
      await expect(photos.getByLabel('Password')).toHaveAttribute('type', 'password');
      await expect(photos.getByLabel('Password')).toHaveAccessibleDescription(/written in compose\.yaml\. Leave empty to keep.*compose\.yaml page still shows \.env/);
      await expect(photos.getByLabel('Other options')).toHaveValue('vers=3.0');
      expect(await page.content()).not.toContain('hunter22');

      await page.getByRole('button', { name: '+ Add mount' }).click();
      await page.getByLabel('Mount 3 volume').selectOption('new');
      await page.getByLabel('Mount 3 new volume name').fill('films');
      await page.getByLabel('Mount 3 path in the container').fill('/films');
      await page.getByLabel('Mount 3 kind of volume').selectOption('SMB');
      const films = page.getByRole('group', { name: 'SMB share films' });
      await expect(films.getByLabel('UID of the files')).toHaveValue('1000'); // the "user" of the service
      await expect(films.getByLabel('GID of the files')).toHaveValue('100');
      await films.getByLabel('Server').fill('nas');
      await films.getByLabel('Share', { exact: true }).fill('films');
      await films.getByLabel('User').fill('media');
      await films.getByLabel('Password').fill('Zebra1,ro');
      await save(page).click();
      await expect(films.getByLabel('Password')).toBeFocused();
      await expect(films.getByLabel('Password')).toHaveAttribute('aria-invalid', 'true');
      await expect(films.getByLabel('Password')).toHaveAccessibleDescription(/choose one without a comma/);
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
      await expect(page.getByText('CIFS')).toHaveCount(0);
      await shot(page, `smb-${theme}`);
      expect(problems).toEqual([]);
    });

    test(`the services that also receive the password are named at ${width} px, ${theme}`, async ({ page }) => {
      const problems = watch(page);
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.setViewportSize({ width, height: 900 });
      await openMountsOf(page, compose.replace('    volumes:\n', '    env_file: .env\n    volumes:\n').replace('volumes:\n  config: {}', '  tools:\n    image: alpine:3\n    env_file: [./.env]\nvolumes:\n  config: {}'), env);
      await page.getByRole('button', { name: 'Edit share photos (mount 2)' }).click();
      const photos = page.getByRole('group', { name: 'SMB share photos' });
      await expect(photos.getByLabel('Password')).toHaveAccessibleDescription(/jellyfin and tools would then also receive it, because they read the whole \.env \(env_file\)/);
      await photos.getByLabel('Password').fill('Zebra1');
      await save(page).click();
      await expect(photos.getByLabel('Password')).toHaveAccessibleDescription(/jellyfin and tools also receive this password, because they read the whole \.env \(env_file\)/);
      await expect(photos.getByRole('link', { name: 'how to avoid it' })).toHaveAttribute('href', /storage\.md#where-the-password-can-be-read$/);
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
      await photos.getByLabel('Password').scrollIntoViewIfNeeded();
      await shot(page, `smb-readers-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

test('a new SMB share, by keyboard: its password goes to .env', async ({ page }) => {
  const problems = watch(page);
  await openMountsOf(page, compose.replace('    user: "1000:100"\n', ''), env);
  await page.getByRole('button', { name: '+ Add mount' }).press('Enter');
  await page.getByLabel('Mount 3 volume').selectOption('new');
  await page.getByLabel('Mount 3 kind of volume').selectOption('SMB');
  await page.getByLabel('Mount 3 new volume name').focus();
  await page.keyboard.type('films');
  await page.keyboard.press('Tab');
  await page.keyboard.type('/films');
  const films = page.getByRole('group', { name: 'SMB share films' });
  await films.getByLabel('Server').focus();
  for (const text of ['nas', 'films/series', 'media', 'it is $5, "ok"']) {
    await page.keyboard.type(text);
    await page.keyboard.press('Tab');
  }
  await save(page).press('Enter');
  // The service says nothing of its user: asked for.
  await expect(films.getByLabel('UID of the files')).toBeFocused();
  await expect(films.getByLabel('UID of the files')).toHaveAccessibleDescription(/UID of the files is required.*PUID/);
  await page.keyboard.type('1000');
  await page.keyboard.press('Tab');
  await page.keyboard.type('1001');
  await expect(save(page)).toBeEnabled();
  await save(page).press('Enter');
  await wantFiles(page, compose.replace('    user: "1000:100"\n', '').replace('      - photos:/photos\n', '      - photos:/photos\n      - films:/films\n')
    + '  films:\n    driver: local\n    driver_opts:\n      type: cifs\n      o: "username=media,password=${FILMS_PASSWORD},uid=1000,gid=1001,nosuid,nodev"\n      device: "//nas/films/series"\n',
  `${env}FILMS_PASSWORD='it is $5,, "ok"'\n`);
  expect(problems).toEqual([]);
});

test('a password written in the file moves to .env, then changes there alone', async ({ page }) => {
  await openMountsOf(page, compose, env);
  const photos = page.getByRole('group', { name: 'SMB share photos' });
  const moved = compose.replace('password=hunter22,uid=1000,gid=1000,vers=3.0', 'password=${PHOTOS_PASSWORD},uid=1000,gid=1000,vers=3.0,nosuid,nodev');
  await page.getByRole('button', { name: 'Edit share photos (mount 2)' }).click();
  await photos.getByLabel('Password').fill('Zebra1');
  await save(page).click();
  await wantFiles(page, moved, `${env}PHOTOS_PASSWORD="Zebra1"\n`);
  await openMounts(page);
  await page.getByRole('button', { name: 'Edit share photos (mount 2)' }).click();
  await expect(photos.getByLabel('Password')).toHaveValue('');
  await expect(photos).not.toContainText('env_file');
  await expect(photos.getByLabel('Password')).toHaveAccessibleDescription(/^Kept in the stack's \.env.*Leave empty to keep/);
  await photos.getByLabel('Password').fill('Yak22');
  await save(page).click();
  await wantFiles(page, moved, `${env}PHOTOS_PASSWORD="Yak22"\n`);
});
