import test from 'node:test';
import assert from 'node:assert/strict';
import { warningValues } from './clientwarnings.js';

test('a warning is found by its code', () => {
  const client = { warnings: [{ code: 'no_email', values: ['lea'] }, { code: 'no_domain', values: [] }] };
  assert.deepEqual(warningValues(client, 'no_email'), ['lea']);
  assert.deepEqual(warningValues(client, 'no_domain'), []);
  assert.equal(warningValues(client, 'route_access'), undefined);
  assert.equal(warningValues(null, 'no_email'), undefined);
});
