// The demo reads and writes mounts as the server does: the same cases are in
// internal/stacks/mounts_test.go.
import test from 'node:test';
import assert from 'node:assert/strict';
import { editService, parseServices } from './compose.js';

const compose = `services:
  app:
    image: app:1
    environment:
      - B=2 # a list, its own way
    volumes:
      # The configuration
      - config:/config # small
      - /srv/a:/a:ro,z

      - type: bind
        source: ./data
        target: /data
        read_only: true
      - {type: volume, source: config, target: /b, volume: {nocopy: true}}
    tmpfs:
      - /run:size=64m
      - /tmp
  other:
    image: x
    volumes: [config:/config, "/e"]
    tmpfs: /run
volumes:
  config: {}
`;
const mountsOf = (text, name = 'app') => parseServices(text).find((s) => s.name === name).mounts;
const change = (edit, name = 'app') => {
  const mounts = mountsOf(compose, name);
  return editService(compose, name, { image: name === 'app' ? 'app:1' : 'x', mounts: edit(mounts) ?? mounts });
};
const first = (entry) => mountsOf(`services:\n  a:\n    volumes:\n      - ${entry}\n`, 'a')[0];

test('every mount is read, and says whether it can be edited', () => {
  assert.deepEqual(mountsOf(compose).map((m) => `${m.id} ${m.type} ${m.source}:${m.target} ${m.read_only} ${m.text ?? 'editable'}`), [
    'volumes/0 volume config:/config false editable',
    'volumes/1 bind /srv/a:/a true /srv/a:/a:ro,z',
    'volumes/2 bind ./data:/data true editable',
    'volumes/3 volume config:/b false {type: volume, source: config, target: /b, volume: {nocopy: true}}',
    'tmpfs/0 tmpfs :/run false /run:size=64m',
    'tmpfs/1 tmpfs :/tmp false /tmp',
  ]);
  assert.deepEqual(mountsOf(compose, 'other').map((m) => [m.id, m.target, m.editable]), [['volumes/0', '/config', true], ['volumes/1', '/e', true], ['tmpfs/0', '/run', false]]);
});

test('an entry is editable only when all of it is understood', () => {
  for (const entry of ['data:/data', 'data:/data:rw', '/cache', '.:/app', '/srv/${U:-me}:/data', '{type: bind, source: "${DATA:-/srv}", target: /data}']) assert.equal(first(entry).editable, true, entry);
  for (const entry of ['data:/data:nocopy', '/mnt:/mnt:slave', '/mnt:/mnt:rslave,z', 'data:/data:rslave', '{type: bind, source: /m, target: /m, bind: {propagation: rshared}}', '{type: volume, source: data, target: /d, volume: {subpath: a, nocopy: true}}', '{type: volume, target: /d, volume: {subpath: a}}', '{type: volume, source: data, target: /d, volume: {subpath: ../a}}', 'data:/data:${MODE}', '${DATA:-/srv}:/data', 'data-${ENV}:/data', '~/films:/films', 'a:/data', '/a:/b:/c:/d', '*alias', '{type: volume, target: /data, read_only: true}', '{type: tmpfs, target: /tmp}', '{type: image, source: alpine, target: /a}']) {
    assert.equal(first(entry).editable, false, entry);
    assert.ok(first(entry).text, entry);
  }
  assert.equal(first('${DATA:-/srv}:/data').type, 'other');
});

test('only what was changed is written', () => {
  const cases = [
    [() => {}, compose],
    [(m) => { m[0].read_only = true; }, compose.replace('- config:/config # small', '- config:/config:ro # small')],
    [(m) => { m[2].read_only = false; }, compose.replace('        read_only: true\n', '')],
    [(m) => { [m[0].type, m[0].source] = ['bind', '${FILMS:-/srv/films}']; }, compose.replace('- config:/config # small', '- type: bind # small\n        source: ${FILMS:-/srv/films}\n        target: /config')],
    [(m) => m.filter((x) => x.id !== 'volumes/1'), compose.replace('      - /srv/a:/a:ro,z\n', '')],
    [(m) => m.filter((x) => !x.id.startsWith('tmpfs')), compose.replace('    tmpfs:\n      - /run:size=64m\n      - /tmp\n', '')],
    [(m) => [...m, { type: 'volume', source: 'more', target: '/new', read_only: false }], compose.replace('{nocopy: true}}\n', '{nocopy: true}}\n      - more:/new\n').replace('  config: {}\n', '  config: {}\n  more: {}\n')],
  ];
  for (const [edit, want] of cases) assert.equal(change(edit), want);
  assert.equal(change((m) => m.filter((x) => x.target !== '/e'), 'other'), compose.replace('    volumes: [config:/config, "/e"]\n', '    volumes:\n      - config:/config\n'));
  assert.equal(editService('services:\n  a:\n    image: x\n    tmpfs: /run\n', 'a', { mounts: [{ type: 'volume', source: '', target: '/x', read_only: false }] }), 'services:\n  a:\n    image: x\n    volumes:\n      - /x\n');
});

test('a refused mount names its field', () => {
  const refused = (edit) => {
    try {
      change(edit);
    } catch (err) {
      return err.field;
    }
  };
  assert.equal(refused((m) => { m[1].target = '/b'; }), 'mounts.1');
  assert.equal(refused((m) => { m[4].target = '/b'; }), 'mounts.4');
  assert.equal(refused((m) => { m[1].id = 'volumes/0'; }), 'mounts.1');
  assert.equal(refused((m) => { m[0].id = 'volumes/9'; }), 'mounts.0');
  assert.equal(refused((m) => { m[0].target = 'config'; }), 'mounts.0.target');
  assert.equal(refused((m) => { m[2].source = '/a:/b'; }), 'mounts.2.source');
});
