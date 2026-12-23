import { expect } from '@playwright/test';

// A picture of the page, named after its width, when E2E_SHOTS names a folder.
export async function shot(page, name) {
  if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/${name}-${page.viewportSize().width}.png`, fullPage: true });
}

// The line of a Ban or of a Trusted address, by the button it holds.
export const line = (page, address) => {
  const button = new RegExp(`^(Lift the Ban of|Change) ${address.replaceAll('.', '\\.')}$`);
  return page.getByRole('row').filter({ has: page.getByRole('button', { name: button }) });
};

// Fails on any page error, failed request to the site itself, or CSP report.
export function watch(page) {
  const problems = [];
  page.on('pageerror', (e) => problems.push('pageerror: ' + e.message));
  // Failed loads are checked below for the site itself (app icons come from a CDN).
  page.on('console', (m) => m.type() === 'error' && !/Failed to load resource/.test(m.text()) && problems.push('console: ' + m.text()));
  page.on('requestfailed', (r) => r.url().includes('/Marineris-Server/') && problems.push(`failed (${r.failure()?.errorText}): ${r.url()}`));
  page.on('response', (r) => r.url().includes('/Marineris-Server/') && r.status() >= 400 && problems.push(`${r.status()}: ${r.url()}`));
  return problems;
}

// Presses an "Update" button of a stack's page, or the one that returns a
// service, and confirms.
export async function update(page, name = 'Update') {
  await page.getByRole('button', { name, exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: /^(Update|Return)$/ }).click();
}

// What a stack's page says of its last update.
export const progress = (page) => page.getByRole('group', { name: 'Last update' });

// The demo takes any password and code for a step-up.
export async function confirmIdentity(page) {
  const dialog = page.getByRole('dialog').filter({ hasText: "Confirm it's you" });
  await dialog.getByLabel('Password').fill('any');
  await dialog.getByLabel(/code/i).fill('123456');
  await dialog.getByRole('button', { name: 'Confirm', exact: true }).click();
}

// Calls the demo's own backend, which the page holds: for what a test needs that
// is not its subject. The page must have loaded some data.
export const call = (page, ...args) => page.evaluate(async (args) => {
  const file = performance.getEntriesByType('resource').find((r) => /\/assets\/backend-[^/]+\.js$/.test(r.name)).name;
  const { status, data } = await (await import(file)).handle(...args);
  if (status !== 200 && status !== 202) throw new Error(`${args.slice(0, 2).join(' ')}: ${status} ${data.error}`);
  return data;
}, args);

export async function changeSettings(page, change) {
  await call(page, 'PUT', '/api/settings', { ...await call(page, 'GET', '/api/settings'), ...change });
}

// Once ownership is handed over, admin is any other Administrator.
export async function handOver(page) {
  await page.goto('./#/users/2');
  page.on('dialog', (d) => d.accept());
  await page.getByRole('checkbox', { name: 'Administrator (admins)' }).check();
  await page.getByRole('button', { name: 'Save Groups' }).click();
  await page.getByRole('button', { name: 'Make Owner…' }).click();
  await expect(page.locator('.toast', { hasText: 'lea is now the Owner' })).toBeVisible();
}
