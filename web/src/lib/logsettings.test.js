import { test } from 'node:test';
import assert from 'node:assert/strict';
import { knownSettings } from './logsettings.js';

test('time and wrap are on until someone turns them off', () => {
  for (const text of [null, '', 'not JSON', 'null', '3', '{}', '{"time":"no","wrap":0}']) {
    assert.deepEqual(knownSettings(text), { time: true, wrap: true }, String(text));
  }
  assert.deepEqual(knownSettings('{"time":false,"wrap":true,"more":1}'), { time: false, wrap: true });
  assert.deepEqual(knownSettings('{"wrap":false}'), { time: true, wrap: false });
});
