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

// A service with two containers, which the demo does not have.
export async function oneOfSeveralContainers(page, open) {
  const at = (n) => `2026-12-30T12:00:0${n}Z`;
  const said = (container, n) => ({ container, service: 'worker', at: at(n), output: 'stdout', text: `written by ${container}` });
  const asked = [];
  const answer = (path, lines) => page.route(`**${path}`, async (r) => {
    // Never ended: the page asks once.
    if (asked.push(path) && asked.filter((p) => p === path).length > 1) return;
    await r.fulfill({ contentType: 'text/event-stream', body: sent('p', 'lines', lines) });
  });
  const whole = '/api/stacks/media/services/worker/logs/live';
  await answer(whole, [said('media-worker-1', 1), said('media-worker-2', 2)]);
  await answer('/api/containers/media-worker-2/logs/live', [said('media-worker-2', 2)]);
  await open('/stacks/media/services/worker/logs');
  const log = (name) => page.getByRole('region', { name: `Log of ${name}`, exact: true });
  const choice = page.getByRole('combobox', { name: 'Container' });
  await expect(choice.getByRole('option')).toHaveText(['All 2 containers', 'media-worker-1', 'media-worker-2']);
  await expect(log('worker').locator('.line')).toHaveText([/worker-1 written by media-worker-1$/, /worker-2 written by media-worker-2$/]);
  await shots(page, 'live-log-containers');
  await choice.selectOption('media-worker-2');
  await expect(log('media-worker-2').locator('.line')).toHaveText([/^\s*\d\d:\d\d:\d\d written by media-worker-2$/]);
  await expect(page).toHaveURL(/\/services\/worker\/logs$/);
  await shots(page, 'live-log-one-container');
  await page.unrouteAll({ behavior: 'ignoreErrors' });
}

// writes makes a container that never stops writing: groups of lines as large and as
// frequent as the server sends them (internal/livelogs), after 5,000 at once. Its
// stream is made up in the page, since a route gives an answer only once it is whole.
const writes = ({ lines, every, length }) => {
  const real = window.fetch;
  window.fetch = (url, options) => {
    if (!String(url).includes('/api/containers/web-1/logs/live')) return real(url, options);
    let n = 0;
    const group = (count) => Array.from({ length: count }, () => ({ container: 'web-1', at: new Date().toISOString(), output: 'stdout', text: `line ${++n} `.padEnd(length, 'words of a log ') }));
    const said = (event, data) => new TextEncoder().encode(`id: p\nevent: ${event}\ndata: ${JSON.stringify(data)}\n\n`);
    let timer;
    const body = new ReadableStream({
      start(to) {
        to.enqueue(said('lines', group(5000)));
        timer = setInterval(() => {
          to.enqueue(said('skipped', { lines: 1234 }));
          to.enqueue(said('lines', group(lines)));
        }, every);
      },
      cancel: () => clearInterval(timer),
    });
    return Promise.resolve(new Response(body, { headers: { 'Content-Type': 'text/event-stream' } }));
  };
};

export async function answersWhileItWrites(page) {
  const { dialog, log, states } = parts(page);
  await page.addInitScript(writes, { lines: 200, every: 200, length: 200 });
  await page.goto('/containers/web-1/logs');
  await expect(log).toContainText('1,234 lines skipped.');
  await expect(states.first()).toHaveText('Live');
  // takes is how long the page has, from the click to what it changes.
  const takes = async (click, change) => {
    const began = Date.now();
    await click();
    await change();
    expect(Date.now() - began).toBeLessThan(2000);
  };
  await takes(() => dialog.getByRole('button', { name: 'Pause' }).click(), () => expect(states.first()).toHaveText('Paused'));
  await expect(dialog.getByRole('button', { name: /new lines$/ })).toBeVisible();
  await takes(() => dialog.getByRole('button', { name: 'Resume' }).click(), () => expect(states.first()).toHaveText('Live'));
  await shots(page, 'live-log-talkative');
  // The skipped lines are not read out several times a second.
  const said = await states.nth(1).evaluate((status) => new Promise((resolve) => {
    let times = 0;
    new MutationObserver(() => (times += 1)).observe(status, { childList: true, subtree: true });
    setTimeout(() => resolve(times), 2000);
  }));
  expect(said).toBeLessThanOrEqual(1);
  await takes(() => page.keyboard.press('Escape'), () => expect(dialog).toHaveCount(0));
}

// Every place is taken: the message of the server is on the page, and nothing more is
// asked for.
export async function noPlaceLeft(page) {
  const { dialog } = parts(page);
  const message = 'you already have 10 live logs open, the most there can be: close a tab that shows one, then open this log again';
  const asked = await answers(page, { status: 429, json: { error: message, code: 'too_many' } });
  await expect(dialog.getByRole('alert')).toHaveText(message);
  await shots(page, 'live-log-too-many');
  await page.waitForTimeout(1500);
  expect(asked).toEqual(['']);
  await page.unrouteAll({ behavior: 'ignoreErrors' });
}

// The page has the real Content-Security-Policy here.
export async function coloursOfALine(page) {
  const { log } = parts(page);
  const basic = ['black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white'];
  const colors = [...basic, ...basic.map((name) => `bright-${name}`)];
  const text = colors.join(' ');
  const styles = colors.map((color) => ({ from: ` ${text} `.indexOf(` ${color} `), to: ` ${text} `.indexOf(` ${color} `) + color.length, color }));
  const hostile = '<img src=x onerror="document.title=1"><style>*{display:none}</style>';
  const wrote = [
    { ...line(text)[0], styles },
    { ...line(hostile)[0], output: 'stderr', styles: [{ from: 0, to: 4, bold: true }] },
    ...line('no colour'),
  ];
  for (const theme of ['dark', 'light']) {
    await page.evaluate((mode) => localStorage.setItem('marineris-theme', mode), theme);
    await page.goto('/containers'); // read again with that theme
    await answers(page, sent('p1', 'lines', wrote));
    await expect(page.locator(`html[data-theme=${theme}]`)).toHaveCount(1);
    const all = log.locator('.line');
    await expect(all).toHaveText([/bright-white$/, /error output: .*<style>\*\{display:none\}<\/style>$/, /no colour$/]);
    await expect(all.nth(1)).toContainText(hostile);
    await expect(log.locator('img, style')).toHaveCount(0);
    await expect(all.nth(1).locator('.bold')).toHaveText('<img');
    // Drawn, since a colour may be written in several ways.
    const low = await log.evaluate((region) => {
      const canvas = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
      const light = (color) => {
        canvas.fillStyle = color;
        canvas.fillRect(0, 0, 1, 1);
        const [r, g, b] = [...canvas.getImageData(0, 0, 1, 1).data].map((v) => (v / 255 <= 0.04045 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4));
        return 0.2126 * r + 0.7152 * g + 0.0722 * b;
      };
      const behind = light(getComputedStyle(region).backgroundColor);
      return [...region.querySelectorAll('[class*=ansi-], time, .sign')].map((one) => {
        const [high, less] = [light(getComputedStyle(one).color), behind].sort((a, b) => b - a);
        return [one.className || one.tagName, (high + 0.05) / (less + 0.05)];
      }).filter(([, contrast]) => contrast < 4.5);
    });
    expect(low, theme).toEqual([]);
    await shots(page, `live-log-colours-${theme}`);
    await page.unrouteAll({ behavior: 'ignoreErrors' });
  }
  await page.evaluate(() => localStorage.removeItem('marineris-theme'));
}

// The browser gets the file of a container by itself, once the page knows that it may:
// what the server refuses is said on the page.
export async function downloadsALog(page) {
  const { dialog } = parts(page);
  await answers(page, sent('p1', 'lines', line('first')));
  const button = dialog.getByRole('button', { name: 'Download the whole log' });
  await expect(dialog).toContainText('May contain secrets: read it before sharing it.');
  const message = '3 logs are already being downloaded from this server, the most there can be: try again once one of them is over';
  const path = '/api/containers/web-1/logs/download';
  await page.route(`**${path}?check=1`, (r) => r.fulfill({ status: 429, json: { error: message, code: 'too_many' } }));
  await button.click();
  await expect(dialog.getByRole('alert')).toHaveText(message);
  await expect(dialog.getByRole('alert')).toBeInViewport({ ratio: 1 });
  await shots(page, 'live-log-download-refused');
  await page.unroute(`**${path}?check=1`);
  await page.route(`**${path}?check=1`, (r) => r.fulfill({ status: 204 }));
  const [file] = await Promise.all([page.waitForEvent('download'), button.click()]);
  expect(new URL(file.url()).pathname).toBe(path);
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  await expect(dialog).toBeVisible(); // the page stays
  await file.cancel();
  await page.unrouteAll({ behavior: 'ignoreErrors' });
}
