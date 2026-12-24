import test from 'node:test';
import assert from 'node:assert/strict';
import { figuresOf, highestDrawn, indexAt, indexOfTime, isAveraged, keyIndex, linePath, summary, timeOf, writeAxisTime, writeTime } from './graph.js';
import { bytes, bytesTop, percent, rate, short } from './figures.js';

const HOUR = { start: '2026-12-24T10:00:00Z', step: 10, values: [1, null, 0] };
// As the browser writes it, with its spaces made plain.
const plain = (text) => text.replaceAll('\u202f', ' ');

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

test('the highest value drawn, over every line', () => {
  assert.equal(highestDrawn([{ values: [1, null, 7] }, { values: [null, 9, 2] }]), 9);
  assert.equal(highestDrawn([{ values: [null] }]), null);
});

test('the point nearest to the pointer, and to a time', () => {
  assert.deepEqual([-0.2, 0, 0.24, 0.26, 1, 1.3].map((x) => indexAt(x, 3)), [0, 0, 0, 1, 2, 2]);
  const at = (time) => indexOfTime(HOUR, Date.parse(time));
  assert.equal(at('2026-12-24T10:00:10Z'), 1);
  assert.equal(at('2026-12-24T10:00:14Z'), 1);
  // Older than the series now is, or not reached yet.
  assert.equal(at('2026-12-24T09:00:00Z'), 0);
  assert.equal(at('2026-12-24T11:00:00Z'), 2);
});

test('the keys that move along a graph', () => {
  assert.equal(keyIndex('ArrowRight', 5, 360), 6);
  assert.equal(keyIndex('ArrowLeft', 5, 360), 4);
  assert.equal(keyIndex('ArrowLeft', 0, 360), 0);
  assert.equal(keyIndex('ArrowRight', 359, 360), 359);
  assert.equal(keyIndex('PageDown', 100, 360), 64);
  assert.equal(keyIndex('PageUp', 350, 360), 359);
  assert.equal(keyIndex('Home', 5, 360), 0);
  assert.equal(keyIndex('End', 5, 360), 359);
  assert.equal(keyIndex('Tab', 5, 360), null);
});

test('times are written in the time zone asked for, with the seconds only where they count', () => {
  const at = timeOf(HOUR, 2);
  assert.equal(at.toISOString(), '2026-12-24T10:00:20.000Z');
  const write = (writer, step, zone) => plain(writer(at, step, 'en-US', zone));
  assert.equal(write(writeTime, 10, 'Europe/Paris'), '11:00:20 AM');
  assert.equal(write(writeTime, 300, 'Asia/Tokyo'), 'Dec 24, 07:00 PM');
  assert.equal(write(writeAxisTime, 10, 'UTC'), '10:00 AM');
  assert.equal(write(writeAxisTime, 300, 'UTC'), 'Dec 24, 10:00 AM');
  assert.equal(write(writeAxisTime, 1800, 'UTC'), 'Dec 24');
});

test('a graph is told in a sentence', () => {
  const cpu = { figures: { current: 12, average: 8.25, highest: 60 } };
  assert.equal(
    summary('Processor', 'from 10:00 to 11:00', [cpu], percent),
    'Processor from 10:00 to 11:00. Now: 12.0 %. Average: 8.3 %. Highest: 60.0 %.',
  );
  assert.equal(
    summary('Network', 'from 10:00 to 11:00', [
      { name: 'In', figures: { current: 2048, average: 1024, highest: 4096 } },
      { name: 'Out', figures: { current: null, average: 0, highest: 512 } },
    ], rate, true),
    'Network from 10:00 to 11:00. In: now 2.0 KB/s, average 1.0 KB/s, highest average 4.0 KB/s. Out: now not measured, average 0 B/s, highest average 512 B/s.',
  );
});

test('figures are written with their unit', () => {
  assert.deepEqual([0, 0.4, 512, 1536, 8 * 1024 ** 3].map(bytes), ['0 B', '< 1 B', '512 B', '1.5 KB', '8.0 GB']);
  assert.equal(rate(1536), '1.5 KB/s');
  assert.deepEqual([0, 0.04, 0.1, 12.345, 100].map(percent), ['0 %', '< 0.1 %', '0.1 %', '12.3 %', '100.0 %']);
});

test('round figures lose their decimal on an axis', () => {
  assert.deepEqual([percent(100), bytes(8 * 1024 ** 3), rate(2048), percent(12.5)].map(short), ['100 %', '8 GB', '2 KB/s', '12.5 %']);
});

test('an axis of bytes ends on a round figure, at or above the highest value', () => {
  const KB = 1024;
  assert.deepEqual([null, 0, 700, KB, 1.2 * KB, 3 * KB, 70 * KB, 600 * KB, 5 * KB * KB, 5.1 * KB * KB].map(bytesTop),
    [KB, KB, KB, KB, 2 * KB, 5 * KB, 100 * KB, KB * KB, 5 * KB * KB, 10 * KB * KB]);
});

test('the current value, the average and the highest of a series', () => {
  assert.deepEqual(figuresOf(HOUR), { current: 0, average: 0.5, highest: 1 });
  assert.deepEqual(figuresOf({ ...HOUR, values: [4, null] }), { current: null, average: 4, highest: 4 });
  assert.deepEqual(figuresOf({ ...HOUR, values: [null] }), { current: null, average: null, highest: null });
});

test('the figures the API gives are preferred to those of the points', () => {
  assert.deepEqual(figuresOf({ ...HOUR, current: 2, average: 3, highest: 40 }), { current: 2, average: 3, highest: 40 });
});

test('the highest value is that of averages over 7 and 90 days', () => {
  assert.deepEqual([10, 300, 1800, 21600].map((step) => isAveraged({ step })), [false, false, true, true]);
});
