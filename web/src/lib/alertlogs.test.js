import test from 'node:test';
import assert from 'node:assert/strict';
import { whoseLogs } from './alertlogs.js';

test('the logs an Alert leads to are named after the service or the container', () => {
  assert.equal(whoseLogs('/stacks/documents/services/scanner/logs'), 'scanner of documents');
  assert.equal(whoseLogs('/containers/queue-worker-2/logs'), 'queue-worker-2');
});
