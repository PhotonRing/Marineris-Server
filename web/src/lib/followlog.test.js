import { test } from 'node:test';
import assert from 'node:assert/strict';
import { eventsIn, followLog } from './followlog.js';

const sent = (id, event, data = {}) => `id: ${id}\nevent: ${event}\ndata: ${JSON.stringify(data)}\n\n`;

test('events are read however their text is cut', () => {
  const text = sent('a:1:1', 'lines', [{ text: 'data: x, id: y' }]) + sent('', 'end');
  const want = [{ id: 'a:1:1', event: 'lines', data: [{ text: 'data: x, id: y' }] }, { id: '', event: 'end', data: {} }];
  for (let size = 1; size <= text.length; size++) {
    const read = eventsIn();
    const got = [];
    for (let i = 0; i < text.length; i += size) got.push(...read(text.slice(i, i + size)));
    assert.deepEqual(got, want);
  }
});

// follow plays turns, each a list of pieces or an error, and gives what happened.
function follow(...turns) {
  const happened = [];
  return new Promise((resolve) => {
    let stop = () => {};
    const ask = async function* (position, signal) {
      happened.push(`ask ${position}`);
      const turn = turns.shift();
      if (!turn) {
        stop();
        assert.equal(signal.aborted, true);
        resolve(happened);
        return;
      }
      if (!Array.isArray(turn)) throw turn;
      yield* turn;
    };
    stop = followLog(ask, {
      onevent: (e) => happened.push(e.event),
      onlink: (link, err) => {
        if (link !== 'on') happened.push(link);
        if (err) resolve([...happened, err.message]);
      },
      pause: async () => happened.push('pause'),
    });
  });
}

test('a turn that ends is followed by another at once, from the last event', async () => {
  assert.deepEqual(await follow([sent('p1', 'lines', []), sent('p2', 'end')], [sent('p3', 'lines', []) + sent('p3', 'end')]),
    ['ask ', 'lines', 'end', 'ask p2', 'lines', 'end', 'ask p3']);
});

test('a turn that is cut is asked again after a pause', async () => {
  assert.deepEqual(await follow([sent('p1', 'lines', [])], new TypeError('Failed to fetch'), Object.assign(new Error('bad gateway'), { status: 502 })),
    ['ask ', 'lines', 'lost', 'pause', 'ask p1', 'lost', 'pause', 'ask p1', 'lost', 'pause', 'ask p1']);
});

test('a refusal ends it', async () => {
  assert.deepEqual(await follow([sent('p1', 'end')], Object.assign(new Error('not allowed'), { status: 403 })), ['ask ', 'end', 'ask p1', 'over', 'not allowed']);
});
