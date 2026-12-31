// The same cases are in internal/stacks/memory_test.go.
import test from 'node:test';
import assert from 'node:assert/strict';
import { editService, parseServices } from './compose.js';

const [MB, GB] = [2 ** 20, 2 ** 30];
const firstOf = (body) => parseServices(`services:\n  a:\n${body}`)[0].mounts[0];
const long = (options) => firstOf(`    volumes:\n      - {type: tmpfs, target: /run, ${options}}\n`);
const key = (entry) => firstOf(`    tmpfs:\n      - ${entry}\n`);
const says = (m) => [m.size, m.mode, m.no_size, m.editable];

test('folders kept in memory are read', () => {
  for (const [m, ...want] of [
    [long('tmpfs: {size: 64m}'), 64 * MB, '', false, true],
    [long('tmpfs: {size: 65536k, mode: 0700}'), 64 * MB, '0700', false, true],
    [long('tmpfs: {size: 1.5g, mode: 0o1777}'), 1536 * MB, '1777', false, true],
    [long('tmpfs: {size: 0}'), 0, '', true, true],
    [long('read_only: false'), 0, '', true, true],
    [long('tmpfs: {size: 100k}'), 100 * 1024, '', false, false],
    [long("tmpfs: {size: '${SIZE}'}"), 0, '', false, false],
    [long('tmpfs: {size: 64m, uid: 1}'), 64 * MB, '', false, false],
    [long('tmpfs: {size: 64m}, read_only: true'), 64 * MB, '', false, false],
    [key('/run'), 0, '', true, true],
    [key('/run:mode=700,size=2G'), 2 * GB, '0700', false, true],
    [key('/run:size=0'), 0, '', true, false],
    [key('/run:size=50%'), 0, '', false, false],
    [key('/run:${OPTIONS}'), 0, '', false, false],
    [key('/run:size=64m,size=32m'), 32 * MB, '', false, false],
    [key('/run:size=64m,noexec'), 64 * MB, '', false, false],
    [firstOf('    tmpfs: /run:size=64m\n'), 64 * MB, '', false, true],
  ]) assert.deepEqual(says(m), want, JSON.stringify(m));
  assert.equal(key('/run/${U:-me}:size=64m').target, '/run/${U:-me}');
});

const file = `services:
  app:
    image: x
    volumes:
      - data:/data # here
      - type: tmpfs
        target: /tmp
        tmpfs:
          size: 64m
    tmpfs:
      - /run:mode=755,size=65536k # sockets
      - /plain
volumes:
  data: {}
`;
const change = (edit, text = file) => {
  const mounts = parseServices(text)[0].mounts;
  return editService(text, 'app', { mounts: edit(mounts) ?? mounts });
};

test('folders kept in memory are written where they are', () => {
  for (const [edit, want] of [
    [() => {}, file],
    [(m) => { m[2].mode = '755'; }, file],
    [(m) => { m[1].size = 2 * GB; m[1].mode = '700'; }, file.replace('size: 64m\n', 'size: 2g\n          mode: 0700\n')],
    [(m) => { m[2].size = GB; }, file.replace('size=65536k', 'size=1g')],
    [(m) => { m[2].mode = ''; m[2].target = '/r'; }, file.replace('/run:mode=755,', '/r:')],
    [(m) => { m[3].size = 64 * MB; m[3].mode = '1777'; }, file.replace('/plain', '/plain:size=64m,mode=1777')],
    [(m) => { Object.assign(m[3], { type: 'volume', source: 'data' }); }, file.replace('      - /plain\n', '').replace('size: 64m\n', 'size: 64m\n      - data:/plain\n')],
    [(m) => { Object.assign(m[0], { type: 'tmpfs', source: '', size: 64 * MB }); }, file.replace('- data:/data # here', '- type: tmpfs # here\n        target: /data\n        tmpfs:\n          size: 64m')],
    [(m) => { Object.assign(m[1], { type: 'volume', source: 'data', size: 0 }); }, file.replace('target: /tmp\n        tmpfs:\n          size: 64m', 'source: data\n        target: /tmp').replace('type: tmpfs', 'type: volume')],
  ]) assert.equal(change(edit), want);
  const single = 'services:\n  app:\n    image: x\n    tmpfs: /run:size=64m # sockets\n';
  assert.equal(change((m) => { m[0].size = 128 * MB; }, single), single.replace('64m', '128m'));
});

test('a refused size or mode names its field', () => {
  const refused = (more) => {
    try {
      change((m) => [...m, { type: 'tmpfs', source: '', target: '/m', size: 64 * MB, ...more }]);
    } catch (err) {
      return err.field;
    }
  };
  assert.equal(refused({}), undefined);
  for (const size of [0, -MB, MB - 1, 1.5 * MB]) assert.equal(refused({ size }), 'mounts.4.size');
  for (const mode of ['0800', 'rwx', '77', '17777', '000']) assert.equal(refused({ mode }), 'mounts.4.mode');
  assert.equal(refused({ read_only: true }), 'mounts.4.read_only');
  assert.equal(refused({ sub_folder: 'x' }), 'mounts.4.sub_folder');
  assert.equal(refused({ later_disks: true }), 'mounts.4.later_disks');
  assert.equal(refused({ type: 'volume' }), 'mounts.4.size');
});
