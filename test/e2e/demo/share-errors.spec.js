// A stack whose Network share is on a machine that does not answer (192.0.2.0/24 in the
// demo): said while it is deployed, then why it failed, for as long as needed.
import { test, expect } from '@playwright/test';
import { call, shot, watch } from './helpers.js';

const file = (address) => `services:
  jellyfin:
    image: jellyfin/jellyfin:10.11
    volumes:
      - films:/films
volumes:
  films:
    driver_opts:
      type: nfs
      o: "addr=${address},nfsvers=4"
      device: ":/films"
`;
const wait = (page) => page.getByRole('status').getByText(/this can take about three minutes/);
const failure = (page) => page.getByRole('alert').filter({ hasText: 'cannot be mounted' });

async function deploy(page, address) {
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await page.getByLabel('compose.yaml', { exact: true }).fill(file(address));
  await page.getByRole('button', { name: 'Save & apply', exact: true }).click();
}

for (const width of [1280, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`a machine that does not answer, at ${width} px, ${theme}`, async ({ page }) => {
      const problems = watch(page);
      await page.addInitScript((mode) => localStorage.setItem('marineris-theme', mode), theme);
      await page.setViewportSize({ width, height: 900 });
      await page.goto('./#/stacks/media');
      await deploy(page, '192.0.2.10');
      await expect(wait(page)).toBeVisible();
      await shot(page, `share-wait-${theme}`);
      await expect(failure(page)).toContainText('The Network share "media_films" (192.0.2.10:/films) cannot be mounted: the machine does not answer.');
      await expect(failure(page)).toContainText("Docker's answer: Error response from daemon: error while mounting volume");
      await expect(wait(page)).toHaveCount(0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
      await shot(page, `share-error-${theme}`);
      // It goes with the next action, or by its button.
      await page.getByRole('button', { name: 'Apply changes' }).click();
      await expect(failure(page)).toHaveCount(0);
      await expect(failure(page)).toBeVisible({ timeout: 10_000 });
      await failure(page).getByRole('button', { name: 'Close' }).click();
      await expect(failure(page)).toHaveCount(0);
      expect(problems).toEqual([]);
    });
  }
}

test('nothing is said of a stack without a share, nor once the machine answers', async ({ page }) => {
  await page.goto('./#/stacks/media');
  await deploy(page, 'nas');
  await expect(page.getByText('Stack media deployed')).toBeVisible();
  await expect(wait(page)).toHaveCount(0);
  await expect(failure(page)).toHaveCount(0);
});

test('the list of the stacks and the form of a new one say it too', async ({ page }) => {
  await page.goto('./#/stacks');
  await page.getByRole('button', { name: 'New stack' }).click();
  const form = page.getByRole('dialog');
  await form.getByLabel('Name').fill('cinema');
  await form.getByLabel('compose.yaml').fill(file('192.0.2.10'));
  await form.getByRole('button', { name: 'Save & deploy' }).click();
  await expect(wait(page)).toBeVisible();
  await expect(page.locator('.toast', { hasText: 'the machine does not answer' })).toBeVisible({ timeout: 10_000 });
  await page.keyboard.press('Escape');
  await expect(form).toHaveCount(0);
  await page.goto('./#/audit');
  await page.goto('./#/stacks');
  // Docker made its container, and could not start it.
  await expect(page.getByRole('row', { name: /cinema/ })).toContainText('0 / 1 running');
  await page.getByRole('row', { name: /cinema/ }).getByRole('button', { name: 'Apply changes', exact: true }).click();
  await expect(wait(page)).toBeVisible();
  await expect(wait(page)).toHaveCount(0, { timeout: 10_000 });
});

test('a changed share: the notice comes after the question, and the error is said', async ({ page }) => {
  await page.goto('./#/stacks/media');
  await deploy(page, 'nas');
  await expect(page.getByText('Stack media deployed')).toBeVisible();
  await deploy(page, '192.0.2.10');
  const question = page.getByRole('dialog').filter({ hasText: 'Docker has to make' });
  await expect(question).toBeVisible();
  await page.waitForTimeout(1500); // longer than the notice waits
  await expect(page.getByText(/this can take about three minutes/)).toHaveCount(0);
  await question.getByRole('button', { name: 'Stop and apply' }).click();
  await expect(wait(page)).toBeVisible();
  await expect(failure(page)).toContainText('the machine does not answer', { timeout: 10_000 });
});

test('a service saved, then not recreated because of its share, can be corrected at once', async ({ page }) => {
  await page.goto('./#/stacks');
  await expect(page.getByRole('link', { name: 'media' }).first()).toBeVisible();
  await call(page, 'PUT', '/api/stacks/media', { name: 'media', compose: file('192.0.2.10'), env: '' });
  await page.goto('./#/stacks/media');
  await page.getByRole('navigation', { name: 'Services' }).getByRole('button', { name: /^jellyfin/ }).click();
  await page.getByRole('tab', { name: 'Mounts' }).click();
  const readOnly = page.getByLabel('Mount 1 read-only');
  await readOnly.check();
  await page.getByRole('button', { name: 'Save & recreate' }).click();
  await expect(wait(page)).toBeVisible();
  await expect(failure(page)).toBeVisible({ timeout: 10_000 });
  await expect(readOnly).toBeChecked();
  await expect(page.getByRole('button', { name: 'Save & recreate' })).toBeDisabled(); // nothing left to save
  await readOnly.uncheck();
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText(/jellyfin saved/)).toBeVisible();
});
