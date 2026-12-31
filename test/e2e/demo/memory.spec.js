// The Mounts tab: folders kept in memory.
import { test, expect } from '@playwright/test';
import { shot, watch } from './helpers.js';

const compose = `services:
  jellyfin:
    image: jellyfin/jellyfin:10.11
    volumes:
      - config:/config
    tmpfs:
      - /transcode # no size
      - /run:mode=755,size=65536k
      - /old:size=1g,noexec
volumes:
  config: {}
`;

async function openMounts(page) {
  await page.goto('./#/stacks/media');
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await page.getByLabel('compose.yaml', { exact: true }).fill(compose);
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText('Stack media saved')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeEnabled();
  await page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: /jellyfin/ }).click();
  await page.getByRole('tab', { name: 'Mounts' }).click();
}
const mount = (page, n) => page.getByRole('group', { name: `Mount ${n}`, exact: true });
const save = (page) => page.getByRole('button', { name: 'Save', exact: true }).click();
const stored = async (page, want) => {
  await expect(page.getByText(/jellyfin saved/)).toBeVisible();
  // The form is filled again from the file once the page has reloaded it.
  await expect(page.getByText('Unsaved changes')).toBeHidden();
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await expect(page.getByLabel('compose.yaml', { exact: true })).toHaveValue(want);
};

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`folders kept in memory at ${width} px, ${theme}`, async ({ page }) => {
      const problems = watch(page);
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.setViewportSize({ width, height: 900 });
      await openMounts(page);
      // Without a size, a warning; with one, whatever its unit, none.
      await expect(mount(page, 2)).toContainText("half of the server's memory");
      await expect(page.getByLabel('Mount 2 size', { exact: true })).toHaveValue('');
      await expect(page.getByLabel('Mount 2 size', { exact: true })).toHaveAccessibleDescription(/No size limit/);
      await expect(page.getByLabel('Mount 3 size', { exact: true })).toHaveValue('64');
      await expect(page.getByLabel('Mount 3 unit of the size')).toHaveValue('MB');
      await expect(mount(page, 3)).toContainText('permissions 0755');
      await expect(mount(page, 3)).not.toContainText("half of the server's memory");
      await expect(mount(page, 4)).toHaveAccessibleDescription(/\/old:size=1g,noexec.*[Ee]dit it in compose\.yaml/);
      await expect(mount(page, 4).getByRole('textbox')).toHaveCount(0);

      await page.getByRole('button', { name: '+ Add mount' }).click();
      await page.getByLabel('Mount 5 type').selectOption('Memory');
      const size = page.getByLabel('Mount 5 size', { exact: true });
      await expect(size).toHaveValue('64');
      await expect(size).toHaveAccessibleDescription(/Erased when the container stops.*memory limit of the service/);
      await expect(mount(page, 5).getByRole('checkbox')).toHaveCount(0);
      await page.getByLabel('Mount 5 path in the container').fill('/tmp');
      await size.fill('1.5');
      await save(page);
      await expect(size).toBeFocused();
      await expect(size).toHaveAttribute('aria-invalid', 'true');
      await expect(size).toHaveAccessibleDescription(/whole number of MB or GB/);
      await shot(page, `memory-size-refused-${theme}`);
      // The advanced options open on their own for an error of theirs.
      await size.fill('64');
      await mount(page, 5).getByText('Advanced options').click();
      const mode = page.getByLabel('Mount 5 permissions');
      await mode.fill('999');
      await mount(page, 5).getByText('Advanced options').click();
      await expect(mode).toBeHidden();
      await save(page);
      await expect(mode).toBeFocused();
      await expect(mode).toHaveAccessibleDescription(/digits from 0 to 7/);
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
      await shot(page, `memory-mode-refused-${theme}`);
      expect(problems).toEqual([]);
    });
  }
}

test('a folder kept in memory is added by keyboard, and one changed where it is', async ({ page }) => {
  const problems = watch(page);
  await openMounts(page);
  await page.getByLabel('Mount 2 size', { exact: true }).fill('2');
  await page.getByLabel('Mount 2 unit of the size').selectOption('GB');
  await expect(mount(page, 2)).not.toContainText("half of the server's memory");
  await page.getByRole('button', { name: '+ Add mount' }).focus();
  await page.keyboard.press('Enter');
  await page.getByLabel('Mount 5 type').focus();
  await page.keyboard.press('M');
  await page.keyboard.press('Tab');
  await expect(page.getByLabel('Mount 5 size', { exact: true })).toBeFocused();
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  await page.keyboard.type('/tmp');
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  await page.keyboard.press('Enter');
  await page.keyboard.press('Tab');
  await expect(page.getByLabel('Mount 5 permissions')).toBeFocused();
  await page.keyboard.type('1777');
  await save(page);
  await stored(page, compose.replace('/transcode #', '/transcode:size=2g #').replace('- config:/config\n', '- config:/config\n      - type: tmpfs\n        target: /tmp\n        tmpfs:\n          size: 64m\n          mode: 01777\n'));
  expect(problems).toEqual([]);
});

test('one without a size may stay so, and gets one when it changes', async ({ page }) => {
  await openMounts(page);
  await page.getByLabel('Mount 1 read-only').check();
  await save(page);
  await stored(page, compose.replace('config:/config', 'config:/config:ro'));
  await page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: /jellyfin/ }).click();
  await page.getByRole('tab', { name: 'Mounts' }).click();
  await page.getByLabel('Mount 2 path in the container').fill('/cache');
  await save(page);
  await expect(page.getByLabel('Mount 2 size', { exact: true })).toBeFocused();
  await expect(page.getByLabel('Mount 2 size', { exact: true })).toHaveAccessibleDescription(/needs a size/);
});
