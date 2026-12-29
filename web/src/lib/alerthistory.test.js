import { test } from 'node:test';
import assert from 'node:assert/strict';
import { whyClosed } from './alerthistory.js';

test('the history says why an Alert closed, and who closed it', () => {
  assert.equal(whyClosed({ why: 'ended' }), 'Ended by itself');
  assert.equal(whyClosed({ why: 'by_hand', closed_by: 'carol' }), 'Closed by carol');
  assert.equal(whyClosed({ why: 'type_off' }), 'Its type was turned off');
  assert.equal(whyClosed({ why: 'left_out' }), 'The service was left out');
  assert.equal(whyClosed({ why: 'by_hand' }), 'Closed by hand');
  assert.equal(whyClosed({ why: 'a reason of a later version' }), 'Closed');
});
