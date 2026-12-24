import test from 'node:test';
import assert from 'node:assert/strict';
import { knownPeriod, refreshSeconds } from './periods.js';
import { whileVisible } from './whilevisible.js';

test('the period remembered is one of those there are', () => {
  assert.equal(knownPeriod('7d'), '7d');
  for (const other of [null, '', '2h', 'toString']) assert.equal(knownPeriod(other), '1h');
});

test('one hour is read again every ten seconds, the others every minute', () => {
  assert.deepEqual(['1h', '24h', '7d', '90d'].map(refreshSeconds), [10, 60, 60, 60]);
});

test('nothing is read while the page is hidden, and it catches up afterwards', (t) => {
  t.mock.timers.enable({ apis: ['setInterval', 'Date'] });
  const page = Object.assign(new EventTarget(), { hidden: false });
  const show = (visible) => {
    page.hidden = !visible;
    page.dispatchEvent(new Event('visibilitychange'));
  };
  let loads = 0;
  const stop = whileVisible(() => loads++, 10, page);
  assert.equal(loads, 1);
  t.mock.timers.tick(20_000);
  assert.equal(loads, 3);

  show(false);
  t.mock.timers.tick(5_000);
  show(true); // too soon for another
  assert.equal(loads, 3);

  show(false);
  t.mock.timers.tick(60_000);
  assert.equal(loads, 3);
  show(true);
  assert.equal(loads, 4);

  stop();
  t.mock.timers.tick(60_000);
  show(true);
  assert.equal(loads, 4);
});

test('a page that opens hidden is read once it is shown', (t) => {
  t.mock.timers.enable({ apis: ['setInterval', 'Date'] });
  const page = Object.assign(new EventTarget(), { hidden: true });
  let loads = 0;
  const stop = whileVisible(() => loads++, 10, page);
  assert.equal(loads, 0);
  page.hidden = false;
  page.dispatchEvent(new Event('visibilitychange'));
  assert.equal(loads, 1);
  stop();
});
