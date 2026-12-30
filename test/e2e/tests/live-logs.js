import { expect } from '@playwright/test';
import { shots } from './crowdsec-health.js';

// The turns of a live log, made up here: there is no Docker.
const sent = (id, event, data = {}) => `id: ${id}\nevent: ${event}\ndata: ${JSON.stringify(data)}\n\n`;
const line = (text) => [{ container: 'web-1', at: '2026-12-30T12:00:00Z', output: 'stdout', text }];

// answers plays one answer per request, and gives the positions asked from. The
// last one is never given.
async function answers(page, ...turns) {
  const asked = [];
  await page.route('**/api/containers/web-1/logs/live', async (r) => {
    asked.push((await r.request().allHeaders())['last-event-id'] ?? '');
    const turn = turns.shift();
    if (typeof turn === 'string') return r.fulfill({ contentType: 'text/event-stream', body: turn });
    if (turn) return r.fulfill(turn);
  });
  await page.goto('/containers/web-1/logs');
  return asked;
}

const parts = (page) => {
  const dialog = page.getByRole('dialog');
  return { dialog, log: dialog.getByRole('region', { name: 'Log of web-1' }), states: dialog.getByRole('status') };
};

export async function takesUpAgain(page) {
  const { dialog, log, states } = parts(page);
  const down = { status: 502, body: '' };
  const asked = await answers(page, sent('p1', 'lines', line('first')), down, sent('p2', 'skipped', { lines: null }) + sent('p3', 'lines', line('second')) + sent('p3', 'end'), down);
  await expect(states.first()).toHaveText('Reconnecting');
  await expect(log).toContainText('first');
  await shots(page, 'live-log-reconnecting');
  // Said again to a screen reader, apart from the lines.
  await expect(states.nth(1)).toHaveText('Lines are missing here.', { timeout: 10_000 });
  await expect(log).toHaveText(/first.*Lines are missing here\..*second/s);
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  await expect.poll(() => asked, { timeout: 10_000 }).toEqual(['', 'p1', 'p1', 'p3', 'p3']);
  await shots(page, 'live-log-missing');
  await page.unrouteAll({ behavior: 'ignoreErrors' });
}

export async function refusedInTheMiddle(page) {
  const { dialog, log, states } = parts(page);
  const asked = await answers(page, sent('p1', 'lines', line('first')) + sent('p1', 'end'), { status: 403, json: { error: 'only Administrators may do this', code: 'forbidden' } });
  await expect(dialog.getByRole('alert')).toHaveText('only Administrators may do this');
  await expect(log).toContainText('first');
  await expect(states.first()).toHaveText('');
  await shots(page, 'live-log-refused');
  await page.waitForTimeout(3000); // a cut turn would be asked again after one second
  expect(asked).toEqual(['', 'p1']);

  // Whoever is no longer signed in is led to the sign-in.
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await page.goto('/containers');
  await answers(page, { status: 401, json: { error: 'please sign in', code: 'unauthenticated' } });
  await expect(page.getByLabel('Username')).toBeVisible();
  await page.unrouteAll({ behavior: 'ignoreErrors' });
}
