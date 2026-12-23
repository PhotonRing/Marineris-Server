import test from 'node:test';
import assert from 'node:assert/strict';
import { describeCheck, describeLeft } from './updatecheck.js';

const now = Date.parse('2026-12-23T12:00:00Z');
const describe = (check) => describeCheck(check, now);

test('a state that says enough has no note', () => {
  assert.deepEqual(describe({ state: 'up_to_date', tag: '2', checked_at: '2026-12-23T04:00:00Z' }), { label: 'Up to date', note: '' });
  assert.deepEqual(describe({ state: 'update_available', tag: '2' }), { label: 'Update available', note: '' });
  assert.deepEqual(describe({ state: 'not_checked', tag: '2' }), { label: 'Not checked yet', note: '' });
});

test('an image that cannot be checked says why', () => {
  assert.equal(describe({ state: 'uncheckable', reason: 'sign_in_required' }).note,
    'The registry asks for a sign-in, because the image is private or does not exist.');
  assert.match(describe({ state: 'pinned' }).note, /digest, or .*pull_policy: never.*: it never has an update\.$/);
  assert.match(describe({ state: 'not_checked', reason: 'not_applied' }).note, /apply the changes/);
});

test('a failed check keeps what was known, with its date', () => {
  assert.deepEqual(describe({ state: 'update_available', failure: 'timeout', checked_at: '2026-12-21T12:00:00Z' }),
    { label: 'Update available', note: 'The last check failed: the registry took too long to answer. This is what was known 2 days ago.' });
  assert.equal(describe({ state: 'not_checked', failure: 'no_network' }).note, 'The last check failed: the registry could not be reached.');
});

test('an update tried and left says which of the two happened', () => {
  assert.equal(describeLeft({ state: 'update_available', left: 'update_failed' }), 'The last try failed');
  assert.equal(describeLeft({ state: 'update_available', left: 'returned' }), 'You returned from it');
  assert.equal(describeLeft({ state: 'update_available' }), '');
  assert.equal(describeLeft(null), '');
});
