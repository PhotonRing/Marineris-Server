import test from 'node:test';
import assert from 'node:assert/strict';
import { certificatesToWatch, hasEnd } from './certificates.js';

const cert = (host, days_left, more) => ({ host, ok: true, days_left, not_after: new Date(Date.UTC(2027, 0, 1 + days_left)).toISOString(), ...more });
const none = (host, more) => ({ host, ok: false, days_left: 0, error: 'no certificate served', ...more });
const hosts = (list) => certificatesToWatch(list).watched.map((c) => c.host);

test('a certificate is fine when the server finds it neither late nor in error', () => {
  const { fine, watched } = certificatesToWatch([cert('a', 5), cert('b', 29, { late: true }), cert('c', 80), cert('d', 80, { ok: false, error: 'not trusted' })]);
  assert.equal(fine, 2);
  assert.deepEqual(watched.map((c) => c.host), ['b', 'd']);
  assert.deepEqual(certificatesToWatch([]), { fine: 0, watched: [] });
});

test('the soonest end comes first, after the hosts that serve no certificate', () => {
  // Go writes the time it does not have as the year 1.
  const zero = { not_after: '0001-01-01T00:00:00Z' };
  assert.deepEqual(hosts([cert('late', 60, { ok: false }), cert('soon', 3, { late: true }), none('z', zero), cert('expired', -2, { ok: false }), none('b')]), ['b', 'z', 'expired', 'soon', 'late']);
  assert.ok(!hasEnd(none('z', zero)) && !hasEnd(none('b')) && hasEnd(cert('soon', 3)));
});
