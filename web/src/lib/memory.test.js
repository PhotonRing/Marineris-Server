import test from 'node:test';
import assert from 'node:assert/strict';
import { memoryProblem, newMemory, sizeFields } from './memory.js';
import { mountRows, mountToSend } from './mounts.js';

const row = (more) => ({ type: 'tmpfs', target: '/tmp', editable: true, ...newMemory(), ...more });

test('a new folder in memory has 64 MB', () => {
  assert.deepEqual(mountToSend(row()), { type: 'tmpfs', source: '', target: '/tmp', read_only: false, later_disks: false, sub_folder: '', external: false, size: 67108864, mode: '' });
});

test('a size is shown in the unit that makes it whole', () => {
  assert.deepEqual(sizeFields(67108864), { amount: '64', unit: 'MB' });
  assert.deepEqual(sizeFields(1610612736), { amount: '1536', unit: 'MB' });
  assert.deepEqual(sizeFields(2147483648), { amount: '2', unit: 'GB' });
  assert.deepEqual(sizeFields(undefined), { amount: '', unit: 'MB' });
});

test('a folder that was not changed goes back as it came', () => {
  const mounts = [
    { id: 'tmpfs/0', type: 'tmpfs', source: '', target: '/run', read_only: false, size: 2147483648, mode: '0700', editable: true },
    { id: 'tmpfs/1', type: 'tmpfs', source: '', target: '/a', read_only: true, size: 102400, editable: false, text: '/a:size=100k,ro' },
    { id: 'tmpfs/2', type: 'tmpfs', source: '', target: '/b', read_only: false, no_size: true, editable: true },
  ];
  assert.deepEqual(mountRows(mounts).map(mountToSend).map((m) => [m.id, m.size, m.mode, m.read_only]), [['tmpfs/0', 2147483648, '0700', false], ['tmpfs/1', 102400, '', true], ['tmpfs/2', 0, '', false]]);
  assert.equal(memoryProblem(mountRows(mounts)), null);
});

test('only a whole size above zero is sent', () => {
  for (const amount of ['0', '-1', '1.5', '1,5', '64m', '1e3', 'x', '99999999999999']) assert.deepEqual([memoryProblem([row(), row({ amount })])?.row, memoryProblem([row({ amount })])?.field], [1, 'size'], amount);
  for (const amount of ['1', ' 64 ', '']) assert.equal(memoryProblem([row({ amount })]), null, amount);
  assert.equal(memoryProblem([row({ type: 'volume', amount: 'x' })]), null);
});
