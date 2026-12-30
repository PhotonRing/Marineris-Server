import { test } from 'node:test';
import assert from 'node:assert/strict';
import { paced } from './paced.js';

// page is one that needs so many ms to show a change, with a clock moved by hand.
function page(takes) {
  let time = 1000;
  let timers = [];
  const got = [];
  const push = paced((all) => got.push([time, ...all]), {
    now: () => time,
    later: (run, ms) => timers.push([time + ms, run]),
    shown: (then) => { time += takes; then(); },
  });
  const until = (end) => {
    for (;;) {
      timers.sort((a, b) => a[0] - b[0]);
      if (!timers.length || timers[0][0] > end) break;
      const [at, run] = timers.shift();
      time = Math.max(time, at);
      run();
    }
    time = Math.max(time, end);
  };
  return { push, got, until };
}

test('a fast page shows each change as it comes', () => {
  const { push, got, until } = page(0);
  push('a');
  until(1200);
  push('b');
  until(1400);
  assert.deepEqual(got, [[1000, 'a'], [1200, 'b']]);
});

test('a slow page has twice the time of a change to itself, and loses none', () => {
  const { push, got, until } = page(300);
  push('a');
  until(1000); // drawn at 1300
  push('b');
  until(1500);
  push('c');
  until(1899);
  assert.deepEqual(got, [[1000, 'a']]);
  until(1900);
  assert.deepEqual(got, [[1000, 'a'], [1900, 'b', 'c']]);
});

test('nothing changes once stopped', () => {
  const { push, got, until } = page(0);
  push('a');
  push.stop();
  until(2000);
  assert.deepEqual(got, []);
});
