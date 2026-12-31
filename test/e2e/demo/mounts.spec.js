// The Mounts tab: every mount of a service, those that can be edited and the others.
import { test, expect } from '@playwright/test';
import { handOver, confirmIdentity, shot, watch } from './helpers.js';

const compose = `# Films
services:
  jellyfin:
    image: jellyfin/jellyfin:10.11

    environment:
    - TZ=UTC      # as the NAS
    volumes:
      - config:/config   # small
      - /srv/media:/media:ro,z
      - type: bind
        source: /srv/films
        target: /films
      - type: volume
        source: config
        target: /plugins
        volume: { nocopy: true }
    tmpfs: /transcode:size=1g,noexec
volumes:
  config: {}
`;

async function openMounts(page, file = compose) {
  await page.goto('./#/stacks/media');
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await page.getByLabel('compose.yaml', { exact: true }).fill(file);
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText('Stack media saved')).toBeVisible();
  // The services are then those of the new file.
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeEnabled();
  await showMounts(page);
}
async function showMounts(page) {
  await page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: /jellyfin/ }).click();
  await page.getByRole('tab', { name: 'Mounts' }).click();
}
const mount = (page, n) => page.getByRole('group', { name: `Mount ${n}`, exact: true });

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`every mount is listed at ${width} px, ${theme}`, async ({ page }) => {
      const problems = watch(page);
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.setViewportSize({ width, height: 900 });
      await openMounts(page);
      await expect(page.getByRole('group', { name: /^Mount \d$/ })).toHaveCount(5);
      await expect(page.getByLabel('Mount 1 path in the container')).toHaveValue('/config');
      await expect(page.getByLabel('Mount 3 host folder')).toHaveValue('/srv/films');
      for (const [n, type, target, text] of [[2, 'Host folder', '/media', '/srv/media:/media:ro,z'], [4, 'Volume', '/plugins', /nocopy: true/], [5, 'Memory', '/transcode', '/transcode:size=1g,noexec']]) {
        await expect(mount(page, n)).toContainText(type);
        await expect(mount(page, n)).toContainText(target);
        await expect(mount(page, n)).toHaveAccessibleDescription(text instanceof RegExp ? text : new RegExp(`${text}.*[Ee]dit it in compose\\.yaml`));
        await expect(mount(page, n).getByRole('textbox')).toHaveCount(0);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
      await shot(page, `mounts-${theme}`);
      // Beside its field, what the server refuses.
      await page.getByLabel('Mount 3 path in the container').fill('films');
      await page.getByRole('button', { name: 'Save', exact: true }).click();
      const field = page.getByLabel('Mount 3 path in the container');
      await expect(field).toBeFocused();
      await expect(field).toHaveAttribute('aria-invalid', 'true');
      await expect(field).toHaveAccessibleDescription(/must be absolute/);
      await shot(page, `mounts-refused-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

test('saving, by keyboard, changes only what was changed', async ({ page }) => {
  const problems = watch(page);
  await openMounts(page);
  await page.getByLabel('Mount 1 read-only').focus();
  await page.keyboard.press('Space');
  // One that cannot be edited can be removed.
  await page.getByRole('button', { name: 'Remove mount 2' }).focus();
  await page.keyboard.press('Enter');
  await page.getByRole('button', { name: 'Save', exact: true }).focus();
  await page.keyboard.press('Enter');
  await expect(page.getByText(/jellyfin saved/)).toBeVisible();
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await expect(page.getByLabel('compose.yaml', { exact: true })).toHaveValue(compose.replace('config:/config ', 'config:/config:ro ').replace('      - /srv/media:/media:ro,z\n', ''));
  expect(problems).toEqual([]);
});

test('the mounts of a locked stack are read by all, and changed by the Owner', async ({ page }) => {
  await page.goto('./#/stacks/media');
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await page.getByLabel('compose.yaml', { exact: true }).fill(compose.replace('    environment:', '    privileged: true\n    environment:'));
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await page.getByRole('button', { name: 'Accept and deploy' }).click();
  await confirmIdentity(page);
  await expect(page.getByText('media deployed')).toBeVisible();
  await showMounts(page);
  await expect(page.getByRole('button', { name: 'Remove mount 2' })).toBeEnabled();
  await handOver(page);
  await page.goto('./#/stacks/media');
  await showMounts(page);
  await expect(mount(page, 2)).toContainText('/srv/media:/media:ro,z');
  await expect(page.getByLabel('Mount 1 path in the container')).toBeDisabled();
  await expect(page.getByRole('button', { name: /^Remove mount/ })).toHaveCount(5);
  for (const remove of await page.getByRole('button', { name: /^Remove mount/ }).all()) await expect(remove).toBeDisabled();
  await expect(page.getByRole('button', { name: '+ Add mount' })).toBeDisabled();
});
