import { test } from 'node:test';
import assert from 'node:assert/strict';
import { containerLogsAddress, containerMetricsAddress, readContainerAddress } from './containeraddress.js';

test('the addresses of the graphs and of the log of a container are read as they were written', () => {
  for (const name of ['whoami', 'shop-worker-1', 'my_app.1']) {
    assert.deepEqual(readContainerAddress(containerMetricsAddress(name)), { metricsOf: name, logsOf: '' });
    assert.deepEqual(readContainerAddress(containerLogsAddress(name)), { metricsOf: '', logsOf: name });
  }
});

test('any other address is that of the Containers page', () => {
  for (const path of ['/containers', '/containers/', '/containers/whoami', '/containers/whoami/other', '/containers//metrics', '/containers//logs', '/containers/%/metrics', '/containers/a/b/logs']) {
    assert.deepEqual(readContainerAddress(path), { metricsOf: '', logsOf: '' }, path);
  }
});
