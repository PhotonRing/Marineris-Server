import test from 'node:test';
import assert from 'node:assert/strict';
import { isUp } from './containerstate.js';

test('a container that restarts in a loop can be stopped, not started', () => {
  for (const state of ['running', 'restarting']) assert.equal(isUp({ state }), true, state);
  for (const state of ['created', 'exited', 'dead', 'paused']) assert.equal(isUp({ state }), false, state);
});
