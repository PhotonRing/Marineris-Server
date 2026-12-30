import { test } from 'node:test';
import assert from 'node:assert/strict';
import { FIRST_LINES, MOST_ROWS, MOST_TEXT, arrive, earlierStep, earlierText, freshText, noLines, pause, prepend, readHigher, resume, toEnd } from './livelines.js';

// Line n of a container is written at the second n.
const at = (n) => new Date(Date.UTC(2026, 11, 30) + n * 1000).toISOString();
const line = (n, container = 'web') => ({ kind: 'line', container, at: at(n), output: 'stdout', text: `${n}` });
const range = (from, to, container) => Array.from({ length: to - from }, (_, i) => line(from + i, container));
const said = (rows) => rows.map((row) => row.text ?? row.what ?? `skipped ${row.lines}`);
const view = (from, to) => arrive(noLines(), range(from, to));
// Lines come in groups.
const write = (v, from, to) => {
  for (let n = from; n < to; n += 500) v = arrive(v, range(n, Math.min(to, n + 500)));
  return v;
};
const sound = (v) => {
  const keys = [...v.rows, ...v.waiting].map((row) => row.key);
  assert.equal(new Set(keys).size, keys.length);
  assert.ok(v.rows.length <= MOST_ROWS);
  assert.ok(keys.length <= 1.5 * MOST_ROWS, `${keys.length} rows kept`);
};

test('at the end of the log, the oldest rows leave', () => {
  const v = write(noLines(), 0, MOST_ROWS + 2);
  sound(v);
  assert.deepEqual([v.rows.length, v.rows[0].text, v.fresh], [MOST_ROWS, '2', 0]);
});

test('higher up, new lines are added below and counted', () => {
  const before = readHigher(view(0, 500));
  const v = arrive(arrive(before, range(500, 503)), [{ kind: 'marker', what: 'stopped', container: 'web' }]);
  assert.deepEqual([v.rows.length, v.fresh, v.rows[0]], [504, 3, before.rows[0]]);
  const end = toEnd(v);
  assert.deepEqual([end.rows, end.fresh, end.reading], [v.rows, 0, false]);
});

test('nothing that arrives changes neither the rows nor the count', () => {
  const v = arrive(readHigher(view(0, 500)), range(500, 502));
  assert.equal(arrive(v, []), v);
});

test('higher up, the rows stay past the most there can be, and the newest wait', () => {
  let v = readHigher(view(0, 500));
  v = write(v, 500, MOST_ROWS + 1000);
  sound(v);
  assert.deepEqual([v.rows.length, v.rows[0].text, v.rows.at(-1).text, v.fresh], [MOST_ROWS, '0', `${MOST_ROWS - 1}`, MOST_ROWS + 500]);
  v = toEnd(v);
  sound(v);
  // All of them were kept: no hole.
  assert.deepEqual(said(v.rows), said(range(1000, MOST_ROWS + 1000)));
  assert.deepEqual([v.waiting, v.fresh], [[], 0]);
});

test('a hole is said, with how many lines it has', () => {
  let v = write(readHigher(write(noLines(), 0, MOST_ROWS)), MOST_ROWS, 20_000);
  sound(v);
  assert.equal(v.fresh, 20_000 - MOST_ROWS);
  v = toEnd(v);
  sound(v);
  const hole = v.rows.findIndex((row) => row.kind === 'skipped');
  assert.equal(v.rows[hole - 1].text, `${MOST_ROWS - 1}`);
  assert.equal(v.rows[hole].lines, Number(v.rows[hole + 1].text) - MOST_ROWS);
  assert.equal(v.rows.at(-1).text, '19999');
  assert.deepEqual(said(v.rows.slice(hole + 1)), said(range(MOST_ROWS + v.rows[hole].lines, 20_000)));
});

test('a hole that holds lines nobody could count has no number', () => {
  let v = readHigher(write(noLines(), 0, MOST_ROWS));
  v = arrive(v, [{ kind: 'skipped', lines: null }]);
  v = toEnd(write(v, 10_000, 14_000));
  assert.deepEqual(v.rows.filter((row) => row.kind === 'skipped').map((row) => row.lines), [null]);
  v = readHigher(write(noLines(), 0, MOST_ROWS));
  v = arrive(v, [{ kind: 'skipped', lines: 7 }]);
  v = toEnd(write(v, 10_000, 14_000));
  const hole = v.rows.find((row) => row.kind === 'skipped');
  assert.equal(hole.lines, 7 + Number(v.rows[v.rows.indexOf(hole) + 1].text) - 10_000);
});

test('a hole without a line is not said', () => {
  let v = readHigher(write(noLines(), 0, MOST_ROWS));
  v = arrive(v, Array.from({ length: 10 }, (_, i) => ({ kind: 'marker', what: 'started', container: `${i}` })));
  v = write(v, MOST_ROWS, 1.5 * MOST_ROWS);
  sound(v);
  assert.equal(v.waiting[0].text, `${MOST_ROWS}`);
});

test('Pause freezes the rows; resuming takes up with what came', () => {
  const before = pause(view(0, 500));
  let v = write(before, 500, 700);
  assert.deepEqual([v.rows, v.fresh, v.paused], [before.rows, 200, true]);
  // Scrolling to the end of what is frozen changes nothing.
  assert.deepEqual([toEnd(readHigher(v), { scrolled: true }).rows, toEnd(readHigher(v), { scrolled: true }).fresh], [before.rows, 200]);
  v = resume(v);
  assert.deepEqual([said(v.rows), v.fresh, v.paused, v.waiting], [said(range(0, 700)), 0, false, []]);
});

test('resuming higher up keeps the place and the count', () => {
  let v = resume(write(pause(readHigher(view(0, 500))), 500, 700));
  assert.deepEqual([v.rows.length, v.fresh, v.reading], [700, 200, true]);
  // Even when there is not room for all that came.
  v = resume(write(pause(readHigher(write(noLines(), 0, MOST_ROWS - 100))), MOST_ROWS - 100, MOST_ROWS + 100));
  assert.deepEqual([v.rows[0].text, v.rows.length, v.waiting.length, v.fresh], ['0', MOST_ROWS, 100, 200]);
  assert.deepEqual(said(toEnd(v).rows), said(range(100, MOST_ROWS + 100)));
});

test('a long Pause keeps few lines, and all of them when they fit', () => {
  let v = write(pause(view(0, 500)), 500, MOST_ROWS);
  assert.deepEqual(said(resume(v).rows), said(range(0, MOST_ROWS)));
  v = write(v, MOST_ROWS, 100_000);
  sound(v);
  assert.equal(v.fresh, 99_500);
  v = resume(v);
  sound(v);
  assert.equal(v.rows.find((row) => row.kind === 'skipped').lines, 100_000 - 500 - (MOST_ROWS - 500) + 1);
  assert.equal(v.rows.at(-1).text, '99999');
});

test('the button of the new lines from a Pause also ends it', () => {
  const v = toEnd(write(pause(view(0, 500)), 500, 501));
  assert.deepEqual([v.paused, v.rows.length, v.fresh], [false, 501, 0]);
});

test('earlier lines go above, once each', () => {
  const v = readHigher(view(1500, 2000));
  const more = prepend(v, range(0, 2003), 2000);
  sound(more);
  assert.deepEqual(said(more.rows), said(range(0, 2000)));
  assert.equal(more.rows.at(-1), v.rows.at(-1));
  assert.equal(more.fresh, 0);
});

test('earlier lines: several at the same time', () => {
  const same = (...texts) => texts.map((text) => ({ ...line(5), text }));
  const v = arrive(noLines(), [...same('c', 'c'), line(6)]);
  assert.deepEqual(said(prepend(v, [line(4), ...same('a', 'c', 'c', 'c'), line(6)], 2000).rows), ['4', 'a', 'c', 'c', 'c', '6']);
});

test('earlier lines: times are compared to the nanosecond, zeros missing', () => {
  const nano = (fraction, text) => ({ ...line(0), at: `2026-12-30T12:00:00${fraction}Z`, text });
  const v = arrive(noLines(), [nano('.51', 'shown')]);
  assert.deepEqual(said(prepend(v, [nano('', 'a'), nano('.5', 'b'), nano('.500000001', 'c'), nano('.51', 'shown'), nano('.6', 'later')], 2000).rows), ['a', 'b', 'c', 'shown']);
});

test('earlier lines: several containers', () => {
  const v = arrive(noLines(), [line(10, 'web'), line(12, 'db')]);
  // cache wrote nothing on screen; its line at 20 is on its way.
  const found = [line(7, 'db'), line(8, 'cache'), line(9, 'web'), line(10, 'web'), line(12, 'db'), line(20, 'cache')];
  assert.deepEqual(prepend(v, found, 2000).rows.map((row) => `${row.container} ${row.text}`), ['db 7', 'cache 8', 'web 9', 'web 10', 'db 12']);
});

test('earlier lines: what is in a hole stays there', () => {
  const v = arrive(noLines(), [line(10, 'web'), { kind: 'skipped', lines: 2 }, line(20, 'db')]);
  const found = [line(9, 'db'), line(10, 'web'), line(15, 'db'), line(16, 'db'), line(20, 'db')];
  assert.deepEqual(said(prepend(v, found, 2000).rows), ['9', '10', 'skipped 2', '20']);
});

test('earlier lines: those of a container replaced since stay', () => {
  const v = arrive(noLines(), [...range(0, 3, 'web'), { kind: 'marker', what: 'replaced', container: 'web' }, line(10, 'web')]);
  const more = prepend(v, [line(10, 'web'), line(11, 'web')], 2000);
  assert.deepEqual([more.rows, more.whole], [v.rows, true]);
});

test('earlier lines: a mark of skipped lines at the very top gives way to them', () => {
  const v = arrive(noLines(), [{ kind: 'skipped', lines: 5 }, ...range(5, 8)]);
  assert.deepEqual(said(prepend(v, range(0, 8), 2000).rows), said(range(0, 8)));
  const same = prepend(v, range(5, 8), 2000);
  assert.deepEqual([same.rows, same.whole], [v.rows, true]);
  // The answer may begin with one of its own.
  assert.deepEqual(said(prepend(v, [{ kind: 'skipped', lines: null }, ...range(3, 8)], 2000).rows), ['skipped null', ...said(range(3, 8))]);
});

test('earlier lines never make too many rows, and the newest of them come', () => {
  const v = prepend(readHigher(view(5000, 6000)), range(0, 6000), 5000);
  sound(v);
  assert.deepEqual([v.rows.length, v.rows[0].text], [MOST_ROWS, '1000']);
});

test('how many earlier lines can be asked', () => {
  assert.equal(FIRST_LINES, 500);
  assert.equal(earlierStep(noLines()), null);
  // Fewer lines than asked at first: there is nothing before them.
  assert.equal(earlierStep(view(0, 499)), null);
  let v = readHigher(view(5500, 6000));
  assert.equal(earlierStep(v), 2000);
  v = prepend(v, range(4000, 6000), 2000);
  assert.equal(earlierStep(v), 5000);
  v = prepend(v, range(1000, 6000), 5000);
  assert.equal(earlierStep(v), null);
  assert.match(earlierText(v), /5,000 lines at most/);
  // A log that begins there.
  v = prepend(readHigher(view(0, 500)), range(0, 500), 2000);
  assert.equal(earlierStep(v), null);
  assert.match(earlierText(v), /nothing earlier/);
  assert.equal(earlierText(view(0, 3)), '');
  // Lines that came meanwhile count.
  assert.equal(earlierStep(write(view(0, 500), 500, 2500)), 5000);
});

test('what the button of the new lines says', () => {
  assert.deepEqual([1, 2, 12345].map(freshText), ['1 new line', '2 new lines', '12,345 new lines']);
});

// Rows of 100,000 characters: 20 of them fit.
const long = (from, to) => range(from, to).map((row) => ({ ...row, text: row.text.padEnd(100_000, '.') }));
const numbers = (rows) => rows.map((row) => (row.text ? Number.parseInt(row.text, 10) : `skipped ${row.lines}`));
const texts = (v) => [...v.rows, ...v.waiting].reduce((all, row) => all + (row.text?.length ?? 0), 0);

test('long lines leave before there are 5,000', () => {
  const v = arrive(arrive(noLines(), long(0, 15)), long(15, 40));
  assert.deepEqual(numbers(v.rows), Array.from({ length: 20 }, (_, i) => 20 + i));
});

test('higher up, long lines wait, and what does not fit is counted', () => {
  let v = arrive(readHigher(arrive(noLines(), long(0, 15))), long(15, 70));
  assert.deepEqual([v.rows.length, v.fresh, numbers(v.waiting)[0]], [20, 55, 'skipped 31']); // the mark takes a place
  assert.ok(texts(v) <= 2 * MOST_TEXT);
  v = toEnd(v);
  assert.deepEqual([...numbers(v.rows).slice(0, 3), numbers(v.rows).at(-1)], [19, 'skipped 31', 51, 69]);
});

test('long earlier lines come as far as they fit, and the view says so', () => {
  const v = prepend(readHigher(arrive(noLines(), long(30, 40))), long(0, 40), 2000);
  assert.deepEqual(numbers(v.rows), Array.from({ length: 20 }, (_, i) => 20 + i));
  assert.deepEqual([earlierStep(v), earlierText(v)], [null, 'Earlier lines do not fit here: these are long.']);
});

test('earlier lines that the server could not send whole are the last ones', () => {
  const v = prepend(view(1000, 1500), [{ kind: 'skipped', lines: 200 }, ...range(700, 1500)], 2000);
  assert.deepEqual([said(v.rows)[0], said(v.rows)[1], v.rows.length], ['skipped 200', '700', 801]);
  assert.deepEqual([earlierStep(v), earlierText(v)], [null, 'Earlier lines do not fit here: these are long.']);
});

test('an answer that does not reach the screen does not say that nothing is earlier', () => {
  const v = prepend(view(0, 500), range(9000, 11_000), 2000);
  assert.deepEqual([v.rows.length, v.whole, earlierStep(v)], [500, false, 5000]);
});
