import { expect } from '@playwright/test';

// The search of the CrowdSec page, open and with no CrowdSec: it never says
// "not banned" without an answer. Then the words for the Community list's size.
export async function searchesOnThePage(page) {
  const card = page.locator('.card').filter({ has: page.getByRole('heading', { name: 'Is this address banned?' }) });
  await page.getByLabel('IP address', { exact: true }).fill('192.0.2.1');
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(card.getByRole('alert')).toHaveText('Whether 192.0.2.1 is banned is not known: CrowdSec does not answer');
  await expect(card.getByText('not banned')).toHaveCount(0);
  await expect(card).not.toContainText('That list');

  for (const [count, words] of [
    [0, 'That list is empty now. This is normal during the first two hours of a new server'],
    [1, 'That list bans 1 address now.'],
    [null, 'How many it holds could not be read.'],
  ]) {
    await page.route('**/api/crowdsec/status', (r) => r.fulfill({ json: { enabled: true, answering: true, problem: '', community_count: count } }));
    await page.reload();
    await expect(card).toContainText(words);
    await page.unroute('**/api/crowdsec/status');
  }
  // The page as it was found, once it has its answers.
  await page.reload();
  await expect(page.getByRole('button', { name: 'Try again' })).toBeVisible();
}
