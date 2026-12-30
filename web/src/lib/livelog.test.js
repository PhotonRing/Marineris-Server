import { test } from 'node:test';
import assert from 'node:assert/strict';
import { earlierStep, earlierText, FIRST_LINES, MOST_ROWS, pause, readHigher, resume } from './livelines.js';
import { clock, markerText, newView, received, skippedText, speakerOf, stateOf } from './livelog.js';

const lines = (...texts) => ({ event: 'lines', data: texts.map((text) => ({ container: 'web', at: '2026-12-30T12:00:00Z', output: 'stdout', text })) });
const end = { event: 'end', data: {} };
const stopped = { event: 'marker', data: { what: 'stopped', container: 'web', at: '2026-12-30T12:00:01Z', exit_code: 1, nothing_runs: true } };
const view = (...events) => events.reduce(received, newView());
const texts = (v) => v.rows.map((row) => row.text ?? row.what ?? `skipped ${row.lines}`);

test('lines follow one another, each with a key of its own', () => {
  const before = view(lines('a', 'b'));
  const after = received(before, lines('c', '<b>d</b>'));
  assert.deepEqual(texts(after), ['a', 'b', 'c', '<b>d</b>']);
  assert.equal(new Set(after.rows.map((row) => row.key)).size, 4);
  assert.deepEqual(texts(before), ['a', 'b']);
});

test('the oldest rows leave past the most there can be', () => {
  const many = view(lines(...Array.from({ length: MOST_ROWS }, (_, i) => `${i}`)), lines('new', 'newer'));
  assert.equal(many.rows.length, MOST_ROWS);
  assert.deepEqual([many.rows[0].text, many.rows.at(-1).text], ['2', 'newer']);
  assert.equal(new Set(many.rows.map((row) => row.key)).size, MOST_ROWS);
});

test('an empty log is not one that loads', () => {
  assert.equal(stateOf(newView(), 'on'), 'Loading…');
  assert.equal(newView().begun, false);
  assert.equal(view(lines()).begun, true);
  assert.equal(stateOf(view(lines()), 'on'), 'Live');
});

test('a marker that each turn repeats shows once', () => {
  let v = view(lines('bye'), stopped, end);
  assert.equal(stateOf(v, 'on'), 'Stopped');
  v = [lines(), stopped, end].reduce(received, v);
  assert.deepEqual(texts(v), ['bye', 'stopped']);
  assert.equal(stateOf(v, 'on'), 'Stopped');
  // It runs again: a line says so, or a turn without the marker.
  assert.equal(stateOf(received(v, lines('hello')), 'on'), 'Live');
  assert.equal(stateOf([lines(), end].reduce(received, v), 'on'), 'Live');
  // It stopped again, later.
  const later = { event: 'marker', data: { ...stopped.data, at: '2026-12-30T13:00:00Z' } };
  assert.deepEqual(texts(received(v, later)), ['bye', 'stopped', 'stopped']);
});

test('a start ends the stop, and shows once', () => {
  const at = '2026-12-30T12:00:05Z';
  for (const what of ['started', 'replaced']) {
    const start = { event: 'marker', data: { what, container: 'web', at } };
    let v = view(lines('bye'), stopped, start);
    assert.deepEqual([texts(v), stateOf(v, 'on')], [['bye', 'stopped', what], 'Live']);
    v = [end, lines(), start, end].reduce(received, v);
    assert.deepEqual([texts(v), stateOf(v, 'on')], [['bye', 'stopped', what], 'Live']);
    // The turn says again when it started, then that it stopped since.
    const later = { event: 'marker', data: { ...stopped.data, at: '2026-12-30T13:00:00Z' } };
    v = [lines(), later, end, lines(), start, later, end].reduce(received, v);
    assert.deepEqual([texts(v), stateOf(v, 'on')], [['bye', 'stopped', what, 'stopped'], 'Stopped']);
  }
});

test('a turn that was cut after a stop does not keep the next one stopped', () => {
  const v = [lines(), end].reduce(received, view(lines('bye'), stopped));
  assert.equal(stateOf(v, 'on'), 'Live');
});

test('a container that is gone is said once, until another takes its name', () => {
  const gone = { event: 'marker', data: { what: 'absent', container: 'web', nothing_runs: true } };
  let v = view(lines('bye'), stopped, end, gone, end, gone, end);
  assert.deepEqual([texts(v), stateOf(v, 'on')], [['bye', 'stopped', 'absent'], 'Stopped']);
  v = [{ event: 'marker', data: { what: 'replaced', container: 'web', at: '2026-12-30T12:00:05Z' } }, end, gone].reduce(received, v);
  assert.deepEqual(texts(v), ['bye', 'stopped', 'absent', 'replaced', 'absent']);
  assert.match(markerText(gone.data), /^web was removed, and its log with it: .* gone once you leave/);
});

test('neither the end of a turn nor the next one changes the place or the count', () => {
  for (const held of [readHigher, pause]) {
    const before = received(held(view(lines('a'), stopped, end)), lines('b'));
    const after = [lines(), stopped, end, lines(), stopped, end].reduce(received, before);
    assert.deepEqual([after.rows, after.waiting, after.fresh], [before.rows, before.waiting, 1]);
  }
});

test('a marker whose row has left does not come back', () => {
  const v = view(stopped, lines(...Array.from({ length: MOST_ROWS }, (_, i) => `${i}`)));
  assert.equal(received(v, stopped).rows, v.rows);
});

test('a Pause is said, unless the connection is lost', () => {
  const v = pause(view(lines('a'), stopped));
  assert.deepEqual(['on', 'lost'].map((link) => stateOf(v, link)), ['Paused', 'Reconnecting']);
  assert.equal(stateOf(resume(v), 'on'), 'Stopped');
});

test('the state says what the connection does', () => {
  const v = view(lines('a'));
  assert.equal(stateOf(v, 'on'), 'Live');
  assert.equal(stateOf(v, 'lost'), 'Reconnecting');
  assert.equal(stateOf(v, 'over'), '');
  assert.equal(stateOf(view({ event: 'marker', data: { what: 'unreadable', container: 'web' } }), 'on'), 'Not readable');
});

test('a view of several containers stops with the last one', () => {
  const one = { event: 'marker', data: { what: 'stopped', container: 'db', at: '2026-12-30T12:00:01Z', exit_code: 0 } };
  assert.equal(stateOf(view(lines('a'), one, end), 'on'), 'Live');
  assert.equal(stateOf(view(lines(), one, stopped, end), 'on'), 'Stopped');
  // One that cannot be read, next to one that has written nothing yet.
  const unreadable = { event: 'marker', data: { what: 'unreadable', container: 'db' } };
  assert.equal(stateOf(view(lines(), unreadable), 'on'), 'Live');
});

test('a service without a container is said once, and again when it has none again', () => {
  const absent = { event: 'marker', data: { what: 'absent', service: 'db', nothing_runs: true } };
  let v = view(absent, end, absent, end);
  assert.deepEqual([texts(v), stateOf(v, 'on')], [['absent'], 'Stopped']);
  v = [lines('ready'), end, absent].reduce(received, v);
  assert.deepEqual([texts(v), stateOf(v, 'on')], [['absent', 'ready', 'absent'], 'Stopped']);
  assert.match(markerText(absent.data), /^The service db has no container: deploy the stack/);
  assert.match(markerText({ what: 'absent' }), /^This stack has no container/);
});

test('who speaks', () => {
  const row = { container: 'shop-worker-2', service: 'worker' };
  assert.deepEqual(['', 'service', 'container'].map((who) => speakerOf(row, who)), ['', 'worker', 'worker-2']);
  assert.equal(speakerOf({ container: 'jellyfin', service: 'media' }, 'container'), 'jellyfin');
  assert.equal(speakerOf({ container: 'whoami' }, 'service'), 'whoami');
});

test('what the marks say', () => {
  assert.match(markerText({ what: 'unreadable', container: 'web' }), /^The log of web cannot be read/);
  assert.equal(markerText(stopped.data), 'web stopped, with exit code 1.');
  assert.equal(markerText({ what: 'stopped', container: 'web' }), 'web has not run yet.');
  assert.equal(markerText({ what: 'started', container: 'web' }), 'web started.');
  assert.match(markerText({ what: 'replaced', container: 'web' }), /^web is a new container, .* gone once you leave this view\.$/);
  assert.deepEqual([null, 1, 12].map((n) => skippedText({ lines: n })), ['Lines are missing here.', '1 line skipped.', '12 lines skipped.']);
  assert.deepEqual(texts(view(lines('a'), { event: 'skipped', data: { lines: 3 } })), ['a', 'skipped 3']);
  assert.match(clock('2026-12-30T12:03:04.5Z'), /^\d\d:\d\d:04$/);
});

test('a view that begins with a hole has nothing earlier to ask for', () => {
  const v = view({ event: 'skipped', data: { lines: 291 } }, lines('a'));
  assert.deepEqual([texts(v), v.full], [['skipped 291', 'a'], true]);
  assert.equal(view(lines('a'), { event: 'skipped', data: { lines: 3 } }).full, false);
});

test('a log that was empty at first can have earlier lines, once some were skipped', () => {
  const many = Array.from({ length: FIRST_LINES }, (_, i) => `${i}`);
  const v = view(lines(), { event: 'skipped', data: { lines: 3 } }, lines(...many));
  assert.equal(earlierStep(v), 2000);
  assert.equal(earlierText(v), '');
});

test('a container left out is said once', () => {
  const out = { event: 'marker', data: { what: 'left_out', container: 'db' } };
  const v = view(lines('a'), out, end, out);
  assert.deepEqual([texts(v), stateOf(v, 'on')], [['a', 'left_out'], 'Live']);
  assert.match(markerText(out.data), /^db is not shown: .*Close a tab/);
});
