import test from 'node:test';
import assert from 'node:assert/strict';
import { images, imageToRun, askRegistry, checkState } from './updatecheck.js';

const state = (im, name, runs, image = name) => checkState(im, name, [{ image, runs }]);

test('the state follows the image that runs', () => {
  const im = images([{ image: 'app:1', runs: 'old' }], { 'app:1': { digest: 'new' } }, {});
  assert.equal(state(im, 'app:1', 'old').state, 'not_checked');
  askRegistry(im, 'app:1');
  assert.equal(state(im, 'app:1', 'old').state, 'update_available');
  assert.equal(imageToRun(im, 'app:1'), 'old');
  assert.equal(state(im, 'app:1', imageToRun(im, 'app:1', true)).state, 'up_to_date');
});

test('lasting reasons replace the answer, passing ones keep it', () => {
  const im = images([], { 'app:1': { reason: 'not_found' }, 'app:2': { failure: 'timeout' } }, { 'app:1': { digest: 'x' }, 'app:2': { digest: 'x' } });
  askRegistry(im, 'app:1');
  askRegistry(im, 'app:2');
  assert.equal(state(im, 'app:1', 'x').reason, 'not_found');
  assert.deepEqual({ ...state(im, 'app:2', 'x'), checked_at: 0 }, { state: 'up_to_date', tag: '2', failure: 'timeout', checked_at: 0 });
});

test('pinned, not applied, without a container', () => {
  const im = images([], {}, {});
  assert.deepEqual(state(im, 'app@sha256:1', 'x'), { state: 'pinned' });
  assert.equal(state(im, 'host:5000/app', 'x').tag, 'latest');
  assert.equal(state(im, 'app:2', 'x', 'app:1').reason, 'not_applied');
  assert.equal(checkState(im, 'app:2', []), null);
});
