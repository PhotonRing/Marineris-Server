// Disks mounted later in a host folder, and one folder of a volume: the same cases
// are in internal/stacks/mount_parts_test.go.
import test from 'node:test';
import assert from 'node:assert/strict';
import { editService, parseServices } from './compose.js';

const compose = `services:
  app:
    image: x
    volumes:
      - /mnt:/m:rslave,ro # disks
      - data:/d # all of it
      - type: volume
        source: data
        target: /p
        volume:
          subpath: films
      - type: bind
        source: /srv/a
        target: /a
        bind:
          propagation: rslave
volumes:
  data: {}
`;
const mounts = () => parseServices(compose)[0].mounts;
const change = (n, fields) => editService(compose, 'app', { mounts: mounts().map((m, i) => (i === n ? { ...m, ...fields } : m)) });

test('they are read from both syntaxes', () => {
  assert.deepEqual(mounts().map((m) => [m.target, m.read_only, m.later_disks, m.sub_folder, m.editable]), [['/m', true, true, '', true], ['/d', false, false, '', true], ['/p', false, false, 'films', true], ['/a', false, true, '', true]]);
});

test('they are written, and nothing else', () => {
  assert.equal(change(0, {}), compose);
  assert.equal(change(0, { later_disks: false }), compose.replace(':rslave,ro #', ':ro #'));
  assert.equal(change(0, { read_only: false }), compose.replace(':rslave,ro #', ':rslave #'));
  assert.equal(change(1, { sub_folder: ' new ' }), compose.replace('- data:/d # all of it', '- type: volume # all of it\n        source: data\n        target: /d\n        volume:\n          subpath: new'));
  assert.equal(change(2, { sub_folder: '' }), compose.replace('        volume:\n          subpath: films\n', ''));
  assert.equal(change(2, { sub_folder: '42' }), compose.replace('subpath: films', 'subpath: "42"'));
  assert.equal(change(3, { later_disks: false }), compose.replace('        bind:\n          propagation: rslave\n', ''));
});

test('what is refused names its field', () => {
  for (const [n, fields, field] of [[0, { sub_folder: 'a' }, 'sub_folder'], [1, { later_disks: true }, 'later_disks'], [1, { source: '', sub_folder: 'a' }, 'sub_folder'], [1, { sub_folder: '/a' }, 'sub_folder'], [1, { sub_folder: 'a/../b' }, 'sub_folder']]) {
    assert.throws(() => change(n, fields), (err) => err.field === `mounts.${n}.${field}`);
  }
});
