import test from 'node:test';
import assert from 'node:assert/strict';
import { mountError, mountRows, mountToSend, newMount } from './mounts.js';

test('a mount goes back with the place it came from, and without what the page adds', () => {
  const [row] = mountRows([{ id: 'volumes/1', type: 'bind', source: '/srv/a', target: '/a', read_only: true, later_disks: true, sub_folder: '', editable: false, text: '/srv/a:/a:ro,z' }]);
  assert.deepEqual(mountToSend(row), { id: 'volumes/1', type: 'bind', source: '/srv/a', target: '/a', read_only: true, later_disks: true, sub_folder: '', external: false });
});

test('a new mount has no place yet', () => {
  assert.deepEqual(mountToSend(newMount(['config', 'cache'])), { type: 'volume', source: 'config', target: '', read_only: false, later_disks: false, sub_folder: '', external: false });
  assert.equal(newMount(['config']).newVolume, false);
  assert.equal(newMount([]).newVolume, true);
});

test('an error of the API leads to the field of a row', () => {
  const error = (field) => mountError({ message: 'mounts: wrong', details: { field } });
  assert.deepEqual(error('mounts.2.target'), { row: 2, field: 'target', text: 'wrong' });
  assert.deepEqual(error('mounts.0'), { row: 0, field: '', text: 'wrong' });
  for (const other of [error('name'), mountError({ message: 'x' }), mountError(new TypeError('x')), mountError({ message: 'x', details: [{ setting: 'volumes' }] })]) assert.equal(other, null);
});
