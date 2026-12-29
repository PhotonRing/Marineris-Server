import test from 'node:test';
import assert from 'node:assert/strict';
import { fromNow } from './fromnow.js';

test('a moment is told in the unit that fits', () => {
  const now = Date.parse('2026-12-22T12:00:00Z');
  const minutes = (n) => fromNow(new Date(now + n * 60000).toISOString(), now);
  assert.equal(minutes(0.5), 'in less than a minute');
  assert.equal(minutes(0), 'just now');
  assert.equal(minutes(-0.5), 'just now');
  assert.equal(minutes(1), 'in 1 minute');
  assert.equal(minutes(90), 'in 90 minutes');
  assert.equal(minutes(-20), '20 minutes ago');
  assert.equal(minutes(230), 'in 4 hours');
  assert.equal(minutes(30 * 60), 'in 30 hours');
  assert.equal(minutes(7 * 1440), 'in 7 days');
  assert.equal(minutes(365 * 1440), 'in 365 days');
});
