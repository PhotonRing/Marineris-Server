import test from 'node:test';
import assert from 'node:assert/strict';
import { currentValue, linePath, timeOf } from './graph.js';
import { bytes, percent } from './figures.js';

test('a line goes from zero at the bottom to the maximum at the top', () => {
  assert.equal(linePath([0, 50, 100], 100, 200, 100), 'M0 100L0 100L100 50L200 0');
  assert.equal(linePath([150, 100], 100, 200, 100), 'M0 0L0 0L200 0'); // never out of the box
});

test('a line breaks at each gap, and a value alone is a dot', () => {
  assert.equal(linePath([null, 100, 100, null, 0, null], 100, 100, 100), 'M20 0L20 0L40 0M80 100L80 100');
  assert.equal(linePath([null, null], 100, 100, 100), '');
});

test('nothing to compare with, or a single value, still gives a path', () => {
  assert.equal(linePath([5, 5], 0, 100, 100), 'M0 100L0 100L100 100');
  assert.equal(linePath([50], 100, 100, 100), 'M0 50L0 50');
});

test('the time and the current value of a series', () => {
  const series = { start: '2026-12-24T10:00:00Z', step: 10, values: [1, null, 0] };
  assert.equal(timeOf(series, 2).toISOString(), '2026-12-24T10:00:20.000Z');
  assert.equal(currentValue(series), 0);
  assert.equal(currentValue({ ...series, values: [1, null] }), null);
});

test('figures are written with their unit', () => {
  assert.deepEqual([0, 512, 1536, 8 * 1024 ** 3].map(bytes), ['0 B', '512 B', '1.5 KB', '8.0 GB']);
  assert.equal(percent(12.345), '12.3 %');
});
