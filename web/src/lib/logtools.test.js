import { newView } from './livelog.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { MOST_ROWS, noLines, arrive, pause, prepend, readHigher, resume, toEnd } from './livelines.js';
import { downloadsOf, fileName, fileText, filtered, filterOf, freshMatches, holeText, matchText, partsOf, rowText } from './logtools.js';

const line = (text, more) => ({ kind: 'line', container: 'shop-db-1', service: 'db', at: '2026-12-30T12:00:00.5Z', output: 'stdout', text, ...more });
const stopped = { kind: 'marker', what: 'stopped', container: 'shop-db-1', service: 'db', at: '2026-12-30T12:00:01Z', exit_code: 1 };
const hole = { kind: 'skipped', lines: 3 };
const texts = (rows) => rows.map((row) => row.text ?? row.kind);

test('the filter ignores case, and markers and skipped marks stay', () => {
  const rows = [line('GET /Login'), stopped, line('ready'), hole, line('login failed')];
  const filter = filterOf('LOGIN');
  assert.deepEqual(texts(filtered(rows, filter)), ['GET /Login', 'marker', 'skipped', 'login failed']);
  assert.equal(matchText(rows, filter), '2 of 3 lines');
  assert.equal(matchText([line('login')], filter), '1 of 1 line');
  assert.equal(matchText(Array(1500).fill(line('x')), filter), '0 of 1,500 lines');
});

test('without a filter, the rows are the very same', () => {
  const rows = [line('a')];
  assert.equal(filterOf(''), null);
  assert.equal(filtered(rows, null), rows);
  assert.equal(matchText(rows, null), '');
});

test('a filter is a text, not a pattern', () => {
  assert.deepEqual(texts(filtered([line('a.c'), line('abc'), line('[x')], filterOf('.'))), ['a.c']);
  assert.deepEqual(texts(filtered([line('a.c'), line('[x')], filterOf('['))), ['[x']);
});

test('the filter looks at the name that is in front of the line, and at no other', () => {
  const rows = [line('ready')];
  assert.equal(filtered(rows, filterOf('DB', 'service')).length, 1);
  assert.equal(filtered(rows, filterOf('shop', 'service')).length, 0);
  assert.equal(filtered(rows, filterOf('db-1', 'container')).length, 1);
  assert.equal(filtered(rows, filterOf('db')).length, 0);
  // Not across the two.
  assert.equal(filtered(rows, filterOf('bready', 'service')).length, 0);
});

test('of the new lines, those that match are counted, earlier ones never', () => {
  const filter = filterOf('error');
  let view = arrive(noLines(), [line('error 1'), line('ok')]);
  assert.equal(freshMatches(view, filter), 0);
  for (const held of [readHigher, pause]) {
    let v = arrive(held(view), [line('ok'), line('error 2')]);
    v = arrive(v, [stopped, line('error 3')]);
    assert.deepEqual([v.fresh, freshMatches(v, filter)], [3, 2]);
    // Those loaded above have newer keys.
    v = prepend(v, [line('error 0', { at: '2026-12-30T11:00:00Z' }), line('error 1'), line('ok')], 2000);
    assert.equal(v.rows[0].text, 'error 0');
    assert.deepEqual([v.fresh, freshMatches(v, filter)], [3, 2]);
    assert.equal(freshMatches(toEnd(v), filter), 0);
  }
  // Paused, then read higher up: they are on screen, and still new.
  view = resume(arrive(pause(readHigher(view)), [line('error 2')]));
  assert.deepEqual([view.fresh, freshMatches(view, filter)], [1, 1]);
});

test('lines that no longer wait are not counted as matching', () => {
  const view = arrive(pause(arrive(noLines(), [line('error')])), Array.from({ length: 2 * MOST_ROWS }, () => line('error')));
  assert.equal(view.fresh, 2 * MOST_ROWS);
  assert.equal(freshMatches(view, filterOf('error')), view.waiting.filter((row) => row.kind === 'line').length);
});

test('the parts of a line have the classes of their colours', () => {
  assert.deepEqual(partsOf(line('plain <b>')), [{ text: 'plain <b>', look: '' }]);
  assert.deepEqual(partsOf(line('a red, bold!', { styles: [{ from: 2, to: 5, color: 'red' }, { from: 7, to: 11, bold: true }] })), [
    { text: 'a ', look: '' },
    { text: 'red', look: 'ansi-red' },
    { text: ', ', look: '' },
    { text: 'bold', look: 'bold' },
    { text: '!', look: '' },
  ]);
  assert.deepEqual(partsOf(line('😀x', { styles: [{ from: 0, to: 2, color: 'bright-blue', bold: true }] })), [
    { text: '😀', look: 'ansi-bright-blue bold' },
    { text: 'x', look: '' },
  ]);
  assert.deepEqual(partsOf(line('')), []);
});

test('the plain text of a row has its time in UTC, the name in front, and no style', () => {
  const red = line('it failed', { styles: [{ from: 3, to: 9, color: 'red' }], output: 'stderr' });
  assert.equal(rowText(red), '2026-12-30T12:00:00.5Z it failed');
  assert.equal(rowText(red, 'service'), '2026-12-30T12:00:00.5Z db it failed');
  assert.equal(rowText(red, 'container'), '2026-12-30T12:00:00.5Z db-1 it failed');
  assert.equal(rowText(line('long', { cut: true })), '2026-12-30T12:00:00.5Z long … (long line, cut here)');
  assert.equal(rowText(stopped), '2026-12-30T12:00:01Z [shop-db-1 stopped, with exit code 1.]');
  assert.equal(rowText(hole), '[3 lines skipped.]');
});

test('what can be downloaded: the whole log of one container, or the lines on screen', () => {
  const of = (view, container) => downloadsOf({ ...newView(), ...view }, container);
  const some = { readable: true, rows: [line('one')] };
  assert.deepEqual(of({}, 'db-1'), { whole: false, shown: false }); // nothing is known yet
  assert.deepEqual(of({ readable: true }, 'db-1'), { whole: true, shown: false });
  assert.deepEqual(of(some, 'db-1'), { whole: true, shown: false });
  assert.deepEqual(of(some, ''), { whole: false, shown: true });
  assert.deepEqual(of({ readable: true, rows: [stopped] }, ''), { whole: false, shown: false });
  // Docker no longer has the lines of a container that was replaced or removed.
  assert.deepEqual(of({ ...some, rows: [line('one'), { kind: 'marker', what: 'replaced', container: 'db-1' }] }, 'db-1'), { whole: true, shown: true });
  assert.deepEqual(of({ ...some, absent: true }, 'db-1'), { whole: false, shown: true });
});

test('a skipped mark says where its lines can be read', () => {
  const replaced = { kind: 'marker', what: 'replaced', container: 'db-1' };
  const said = (rows, container, who = '', more = {}) => {
    const view = { ...newView(), readable: true, rows, ...more };
    return rows.filter((row) => row.kind === 'skipped').map(holeText(view, container, who));
  };
  const whole = '3 lines skipped. Download the whole log to read them.';
  assert.deepEqual(said([line('one'), hole], 'db-1'), [whole]);
  assert.deepEqual(said([{ kind: 'skipped', lines: null }], 'db-1'), ['Lines are missing here. Download the whole log to read them.']);
  assert.deepEqual(said([{ kind: 'skipped', lines: 1 }], 'db-1'), ['1 line skipped. Download the whole log to read it.']);
  // Several containers have no whole log.
  const one = '3 lines skipped. Open the log of one container to download it whole.';
  assert.deepEqual(['service', 'container'].flatMap((who) => said([hole], '', who)), [one, one]);
  // Docker no longer has the lines of a container that was replaced or removed.
  assert.deepEqual(said([hole, replaced, { ...hole }], 'db-1'), ['3 lines skipped.', whole]);
  assert.deepEqual(said([hole], 'db-1', '', { paused: true, waiting: [replaced] }), ['3 lines skipped.']);
  assert.deepEqual(said([hole], 'db-1', '', { absent: true }), ['3 lines skipped.']);
});

test('the file of the lines on screen', () => {
  assert.equal(fileText([line('one'), stopped], 'service'), '2026-12-30T12:00:00.5Z db one\n2026-12-30T12:00:01Z [shop-db-1 stopped, with exit code 1.]\n');
  assert.equal(fileName('shop, all services', new Date('2026-12-30T23:30:00-05:00')), 'shop-all-services_2026-12-31.log');
  assert.equal(fileName('web-1.a_b', new Date('2026-12-30T12:00:00Z')), 'web-1.a_b_2026-12-30.log');
});
