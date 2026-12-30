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

// tab is a page that can be hidden and shown.
function tab() {
  const page = Object.assign(new EventTarget(), { hidden: false });
  page.show = (shown) => { page.hidden = !shown; page.dispatchEvent(new Event('visibilitychange')); };
  return page;
}
const refusal = (status, message = '', code = '') => Object.assign(new Error(message), { status, code });

// follow plays turns, each a list of pieces, a function that gives them, or an error,
// and gives what happened.
function follow(turns, { page = tab(), ...options } = {}) {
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
      if (turn instanceof Error) throw turn;
      yield* typeof turn === 'function' ? turn(signal) : turn;
    };
    stop = followLog(ask, {
      onevent: (e) => happened.push(e.event),
      onlink: (link, err) => {
        if (link !== 'on') happened.push(link);
        if (err) resolve([...happened, err.message]);
      },
      pause: async (ms) => happened.push(`pause ${ms / 1000}`),
      page,
      ...options,
    });
  });
}
const aborted = (signal) => new Promise((_, reject) => signal.addEventListener('abort', () => reject(signal.reason)));

test('a turn that ends is followed by another at once, from the last event', async () => {
  assert.deepEqual(await follow([[sent('p1', 'lines', []), sent('p2', 'end')], [sent('p3', 'lines', []) + sent('p3', 'end')]]),
    ['ask ', 'lines', 'end', 'ask p2', 'lines', 'end', 'ask p3']);
});

test('a turn that is cut is asked again after a pause', async () => {
  assert.deepEqual(await follow([[sent('p1', 'lines', [])], new TypeError('Failed to fetch'), refusal(502)]),
    ['ask ', 'lines', 'lost', 'pause 1', 'ask p1', 'lost', 'pause 2', 'ask p1', 'lost', 'pause 4', 'ask p1']);
});

test('the pauses grow up to half a minute, and are short again after a whole turn', async () => {
  const down = () => refusal(502);
  const happened = await follow([...Array.from({ length: 7 }, down), [sent('p1', 'end')], down()]);
  assert.deepEqual(happened.filter((h) => h.startsWith('pause')), ['pause 1', 'pause 2', 'pause 4', 'pause 8', 'pause 16', 'pause 30', 'pause 30', 'pause 1']);
});

test('a refusal ends it', async () => {
  assert.deepEqual(await follow([[sent('p1', 'end')], refusal(403, 'not allowed', 'forbidden')]), ['ask ', 'end', 'ask p1', 'over', 'not allowed']);
  assert.deepEqual(await follow([refusal(0, 'please sign in', 'signed_out_at_portal')]), ['ask ', 'over', 'please sign in']);
  assert.deepEqual(await follow([refusal(429, 'close a tab', 'too_many')]), ['ask ', 'over', 'close a tab']);
});

test('the rate limit of Caddy, in front, is no refusal', async () => {
  assert.deepEqual(await follow([refusal(429)]), ['ask ', 'lost', 'pause 1', 'ask ']);
});

test('a hidden tab closes its turn, and goes on when it is shown', async () => {
  const page = tab();
  let closed = false;
  const happened = await follow([
    async function* (signal) {
      yield sent('p1', 'lines', []);
      setTimeout(() => page.show(false));
      setTimeout(() => page.show(true), 30);
      await aborted(signal).finally(() => (closed = page.hidden));
    },
  ], { page });
  assert.equal(closed, true);
  assert.deepEqual(happened, ['ask ', 'lines', 'ask p1']);
});

test('a tab hidden from the start asks once it is shown, and during a pause too', async () => {
  const page = tab();
  page.show(false);
  let asked = false;
  const first = follow([() => { asked = true; return []; }], {
    page,
    pause: (ms, signal) => new Promise((resolve) => { // it would never end by itself
      signal.addEventListener('abort', resolve);
      page.show(false);
      setTimeout(() => page.show(true));
    }),
  });
  await new Promise((resolve) => setTimeout(resolve, 20));
  assert.equal(asked, false);
  page.show(true);
  assert.deepEqual(await first, ['ask ', 'lost', 'ask ']);
});

test('a turn that does not end in time was cut without a word', async () => {
  assert.deepEqual(await follow([
    async function* (signal) {
      yield sent('p1', 'lines', []);
      await aborted(signal);
    },
  ], { longest: 20 }), ['ask ', 'lines', 'lost', 'pause 1', 'ask p1']);
});

test('work done aside closes the turn, which then goes on', async () => {
  const happened = [];
  let stop;
  const asked = new Promise((resolve) => {
    const ask = async function* (position, signal) {
      happened.push(`ask ${position}`);
      if (position) return resolve();
      signal.addEventListener('abort', () => happened.push('closed'));
      yield sent('p1', 'lines', []);
      await aborted(signal);
    };
    stop = followLog(ask, { onevent: (e) => happened.push(e.event), onlink: (link) => link === 'on' || happened.push(link), page: tab() });
  });
  await new Promise((resolve) => setTimeout(resolve, 5));
  assert.equal(await stop.aside(async () => {
    await new Promise((resolve) => setTimeout(resolve, 5));
    happened.push('work');
    return 'done';
  }), 'done');
  await asked;
  stop();
  assert.deepEqual(happened, ['ask ', 'lines', 'closed', 'work', 'ask p1']);
});
