import { test, expect } from '@playwright/test';
import { watch } from './helpers.js';

test('sharing detected attacks is explained, turned off and on again', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/crowdsec');
  const card = page.getByRole('region', { name: 'Sharing' });
  const share = page.getByLabel('Share detected attacks with CrowdSec');
  await expect(share).toBeChecked();
  await expect(card).toContainText("the attacker's address, what they did and when");
  await expect(card).toContainText('The Bans you make by hand are not sent');
  await expect(card).toContainText('the Community list you receive may be shorter');

  await share.uncheck();
  await expect(page.locator('.toast')).toContainText('Detected attacks are no longer shared');
  await expect(card).not.toContainText('Waiting');
  await page.getByRole('link', { name: 'Audit log', exact: true }).click();
  await expect(page.getByRole('row').filter({ hasText: 'crowdsec.sharing' })).toContainText('off');
  await page.getByRole('link', { name: 'CrowdSec', exact: true }).click();
  await expect(share).not.toBeChecked();
  await share.check();
  await expect(page.locator('.toast').last()).toContainText('Detected attacks are shared');
  expect(problems).toEqual([]);
});
