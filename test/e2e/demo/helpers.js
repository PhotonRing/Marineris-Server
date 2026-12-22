// Fails on any page error, failed request to the site itself, or CSP report.
export function watch(page) {
  const problems = [];
  page.on('pageerror', (e) => problems.push('pageerror: ' + e.message));
  // Failed loads are checked below for the site itself (app icons come from a CDN).
  page.on('console', (m) => m.type() === 'error' && !/Failed to load resource/.test(m.text()) && problems.push('console: ' + m.text()));
  page.on('requestfailed', (r) => r.url().includes('/Marineris-Server/') && problems.push('failed: ' + r.url()));
  page.on('response', (r) => r.url().includes('/Marineris-Server/') && r.status() >= 400 && problems.push(`${r.status()}: ${r.url()}`));
  return problems;
}

// The demo takes any password and code for a step-up.
export async function confirmIdentity(page) {
  const dialog = page.getByRole('dialog').filter({ hasText: "Confirm it's you" });
  await dialog.getByLabel('Password').fill('any');
  await dialog.getByLabel(/code/i).fill('123456');
  await dialog.getByRole('button', { name: 'Confirm', exact: true }).click();
}
