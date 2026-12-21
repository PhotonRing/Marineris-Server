import test from 'node:test';
import assert from 'node:assert/strict';
import { split, join, text, rangeText } from './duration.js';

test('a duration shows in its largest whole unit', () => {
  assert.deepEqual(split(1800), { value: 30, unit: 60 });
  assert.deepEqual(split(43200), { value: 12, unit: 3600 });
  assert.deepEqual(split(604800), { value: 7, unit: 86400 });
  assert.deepEqual(split(5400), { value: 90, unit: 60 });
});

test('what is typed becomes whole seconds; nothing typed is 0', () => {
  assert.equal(join({ value: 1.5, unit: 3600 }), 5400);
  assert.equal(join({ value: null, unit: 60 }), 0);
});

test('durations and ranges read as words', () => {
  assert.equal(text(60), '1 minute');
  assert.equal(text(43200), '12 hours');
  assert.equal(rangeText({ min: 300, max: 86400, duration: true }), '5 minutes to 1 day');
  assert.equal(rangeText({ min: 12, max: 64, duration: false }), '12 to 64');
});
