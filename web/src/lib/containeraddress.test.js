import { test } from 'node:test';
import assert from 'node:assert/strict';
import { containerMetricsAddress, readContainerAddress } from './containeraddress.js';

test('the address of the graphs of a container is read as it was written', () => {
  for (const name of ['whoami', 'shop-worker-1', 'my_app.1']) assert.equal(readContainerAddress(containerMetricsAddress(name)), name);
});

test('any other address is that of the Containers page', () => {
  for (const path of ['/containers', '/containers/', '/containers/whoami', '/containers/whoami/logs', '/containers//metrics', '/containers/%/metrics', '/containers/a/b/metrics']) {
    assert.equal(readContainerAddress(path), '', path);
  }
});
