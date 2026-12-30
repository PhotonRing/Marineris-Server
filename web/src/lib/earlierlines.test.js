import { test } from 'node:test';
import assert from 'node:assert/strict';
import { earlierLines } from './earlierlines.js';
import { arrive, noLines } from './livelines.js';

const line = (n) => ({ container: 'web', at: `2026-12-30T12:00:0${n}Z`, output: 'stdout', text: `${n}` });
const sent = (event, data) => `id: p\nevent: ${event}\ndata: ${JSON.stringify(data)}\n\n`;
const view = arrive(noLines(), [5, 6].map((n) => ({ ...line(n), kind: 'line' })));

// answer gives pieces, then says nothing until it is left.
function answer(...pieces) {
  const asked = { left: false };
  asked.ask = async function* (signal) {
    signal.addEventListener('abort', () => (asked.left = true));
    yield* pieces;
    if (!asked.left) await new Promise((resolve) => signal.addEventListener('abort', resolve));
    throw signal.reason;
  };
  return asked;
}
const texts = (rows) => rows.map((row) => row.text ?? row.kind);

test('the answer is left once it reached the last line on screen', async () => {
  const asked = answer(sent('skipped', { lines: null }) + sent('lines', [line(3), line(4)]), sent('lines', [line(5), line(6)]), sent('lines', [line(7)]));
  assert.deepEqual(texts(await earlierLines(asked.ask, view, 2000)), ['skipped', '3', '4', '5', '6']);
  assert.equal(asked.left, true);
});

test('or once it has all that was asked', async () => {
  assert.deepEqual(texts(await earlierLines(answer(sent('lines', [line(3), line(4)])).ask, view, 2)), ['3', '4']);
});

test('or once nothing more comes: the last line on screen is of a container that is gone', async () => {
  assert.deepEqual(texts(await earlierLines(answer(sent('lines', [line(4), line(5)])).ask, view, 2000, { quiet: 5 })), ['4', '5']);
  assert.deepEqual(await earlierLines(answer(sent('lines', [])).ask, view, 2000, { quiet: 5 }), []);
});

test('a slow answer is not taken for a whole one', async () => {
  const slow = async function* () {
    yield sent('lines', [line(3)]);
    await new Promise((resolve) => setTimeout(resolve, 30));
    yield sent('lines', [line(4), line(5), line(6)]);
  };
  assert.deepEqual(texts(await earlierLines(slow, view, 2000, { quiet: 5 })), ['3', '4', '5', '6']);
});

test('an answer that is cut fails, one whose turn ends does not', async () => {
  const cut = async function* () { yield sent('lines', [line(3)]); };
  await assert.rejects(earlierLines(cut, view, 2000), /connection/);
  const ended = async function* () { yield sent('lines', [line(3)]) + sent('end', {}); };
  assert.deepEqual(texts(await earlierLines(ended, view, 2000)), ['3']);
  const refused = async function* () { throw new Error('too many views'); };
  await assert.rejects(earlierLines(refused, view, 2000), /too many views/);
});

test('whoever leaves gets nothing', async () => {
  const stop = new AbortController();
  const asked = answer(sent('lines', [line(3)]));
  const got = earlierLines(asked.ask, view, 2000, { signal: stop.signal });
  setTimeout(() => stop.abort(), 5);
  assert.equal(await got, null);
  assert.equal(asked.left, true);
});
