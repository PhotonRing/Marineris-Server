import { test } from 'node:test';
import assert from 'node:assert/strict';
import { metricsAddress, readStackAddress, stackAddress } from './stackaddress.js';

test('an address of a stack is read as it was written', () => {
  assert.deepEqual(readStackAddress(stackAddress('media')), { stack: 'media', metricsOf: '' });
  assert.deepEqual(readStackAddress(metricsAddress('media', 'my_app.1')), { stack: 'media', metricsOf: 'my_app.1' });
});

test('any other address of a stack is that of its page', () => {
  for (const path of ['/stacks/media/', '/stacks/media/services/vpn', '/stacks/media/services/vpn/logs', '/stacks/media/other/vpn/metrics']) {
    assert.deepEqual(readStackAddress(path), { stack: 'media', metricsOf: '' }, path);
  }
});
