import test from 'node:test';
import assert from 'node:assert/strict';
import { failureText, firstCall } from './heartbeat.js';

test('the first call says how it went, and that the address is saved', () => {
  assert.deepEqual(firstCall({ ok: true, status: 200 }), { ok: true, text: 'The first call worked: the service answered HTTP 200.' });
  for (const [call, text] of [
    [{ ok: false, status: 404 }, 'The first call failed: the service answered HTTP 404. The address is saved, and called again every minute.'],
    [{ ok: false, status: 0 }, 'The first call failed: no answer. The address is saved, and called again every minute.'],
    [{ ok: false, status: 0, why: 'Docker does not answer' }, 'The first call was not made: Docker does not answer. The address is saved, and called again every minute.'],
  ]) assert.deepEqual(firstCall(call), { ok: false, text });
});

test('a failure says what is known of it', () => {
  assert.equal(failureText({ status: 500 }), 'HTTP 500');
  assert.equal(failureText({ status: 0 }), 'no answer');
  assert.equal(failureText({ status: 0, why: 'its route is turned off' }), 'its route is turned off');
});
