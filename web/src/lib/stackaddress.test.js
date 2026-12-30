import { test } from 'node:test';
import assert from 'node:assert/strict';
import { logsAddress, metricsAddress, readStackAddress, stackAddress } from './stackaddress.js';

test('an address of a stack is read as it was written', () => {
  const page = { stack: 'media', metricsOf: '', logsOf: '', allLogs: false };
  assert.deepEqual(readStackAddress(stackAddress('media')), page);
  assert.deepEqual(readStackAddress(metricsAddress('media', 'my_app.1')), { ...page, metricsOf: 'my_app.1' });
  assert.deepEqual(readStackAddress(logsAddress('media', 'my_app.1')), { ...page, logsOf: 'my_app.1' });
  assert.deepEqual(readStackAddress(logsAddress('media')), { ...page, allLogs: true });
  assert.equal(logsAddress('media', 'vpn'), '/stacks/media/services/vpn/logs');
  assert.equal(logsAddress('media'), '/stacks/media/logs');
});

test('any other address of a stack is that of its page', () => {
  for (const path of ['/stacks/media/', '/stacks/media/services/vpn', '/stacks/media/services//logs', '/stacks/media/logs/vpn', '/stacks/media/other/vpn/metrics', '/stacks/media/%']) {
    assert.deepEqual(readStackAddress(path), { stack: 'media', metricsOf: '', logsOf: '', allLogs: false }, path);
  }
});
