import { expect } from '@playwright/test';

// serve.sh has no other disk: they are made up here, from the one of the data.
export async function otherDisks(page) {
  await page.route('**/api/measurements/server?*', async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    const [data] = json.disks;
    const nothing = { ...data.used, values: data.used.values.map(() => null), current: null, average: null, highest: null };
    // An Administrator may call a disk "Data" too.
    json.disks.push({ ...data }, { ...data, name: 'nas', used: nothing, total: null }, { name: 'films', used: nothing, total: null, with_data: true });
    await route.fulfill({ response, json });
  });
  await page.reload();
  const disk = (name) => page.locator('figure').filter({ has: page.getByText(`Disk: ${name}`, { exact: true }) });
  await expect(disk('Data')).toHaveCount(2);
  await expect(disk('nas')).toContainText('Nothing was measured during this time.');
  await expect(disk('films')).toContainText("Not a separate disk, or not mounted: its folder is on the same disk as Marineris's data.");
  await expect(disk('films').getByRole('img')).toHaveCount(0);
  if (process.env.E2E_SHOTS) {
    const size = page.viewportSize();
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 900 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      await page.screenshot({ path: `${process.env.E2E_SHOTS}/other-disks-${width}.png`, fullPage: true });
    }
    await page.setViewportSize(size);
  }
  await page.unroute('**/api/measurements/server?*');
  await page.reload();
  await expect(disk('films')).toHaveCount(0);
  await expect(disk('Data')).toBeVisible();
}
