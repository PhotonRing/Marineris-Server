// The demo reports the findings the server reports, in the same words: the Go
// tests record them (go test ./internal/stacks -update-golden).
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { checkStack, imagesOf, isReadable, lockedVolumes } from './policy.js';
import { parseYaml } from './yaml.js';

const recorded = JSON.parse(readFileSync(new URL('../../../internal/stacks/testdata/policy.golden.json', import.meta.url), 'utf8'));
// The server of the Go tests.
const server = {
  roots: ['/srv', '/mnt'],
  ownPaths: ['/srv/marineris/deploy'],
  portalHosts: ['auth.example.com', 'auth.other.org'],
  networks: [{ id: 'beefc0ffee00112233', name: 'marineris_ui', system: true }, { id: '1', name: 'marineris-apps', system: true }],
  containers: [{ id: 'abad1dea0000', name: 'marineris', system: true }, { id: '0123456789ab', name: 'vpn', system: false }],
  volumes: [
    ...['caddy-admin', 'caddy-data', 'crowdsec-db'].map((v) => ({ name: `marineris_${v}`, driver: 'local', system: true })),
    { name: 'by-label', driver: 'local', system: true },
    { name: 'cloud', driver: 'rclone' },
    { name: 's_disk', driver: 'local', options: { type: 'ext4', device: '/dev/sdb1' } },
    { name: 's_docker', driver: 'local', options: { type: 'none', o: 'bind', device: '/var/run/docker.sock' } },
    { name: 's_etc', driver: 'local', options: { type: 'none', o: 'bind', device: '/etc' } },
    { name: 's_media', driver: 'local', options: { type: 'none', o: 'bind', device: '/srv/media' } },
    { name: 's_nas', driver: 'local', options: { type: 'nfs', o: 'addr=192.168.1.2,rw', device: ':/media' } },
  ],
};

test('the stack policy: every finding of the server, in its words', () => {
  assert.ok(recorded.length > 100);
  for (const { compose, roots = server.roots, findings } of recorded) {
    assert.deepEqual(checkStack({ name: 's', compose, ...server, roots }), findings || [], compose);
  }
});

test('values are read after interpolation, and hooks reported once', () => {
  const compose = 'services:\n  a:\n    image: x\n    privileged: ${P}\n    pre_start:\n      - command: x\n        privileged: true\n        cap_add:\n        - ${C:-SYS_ADMIN}\n';
  assert.deepEqual(checkStack({ name: 's', compose, env: 'P=true', ...server }).map((f) => [f.setting, f.value]), [['pre_start', 'x'], ['privileged', 'true'], ['pre_start.cap_add', 'SYS_ADMIN']]);
});

test('the volumes of a locked stack need the Owner', () => {
  const home = { name: 'home', compose: 'services: {a: {image: x}}\nvolumes: {data: {}, shared: {external: true}, theirs: {name: other}}', acceptances: [{ setting: 'volumes.theirs.name', value: 'other' }] };
  const locked = lockedVolumes(home);
  assert.deepEqual(locked.map((v) => v.name), ['home_data']);
  const compose = 'services: {a: {image: x}}\nvolumes: {v: {external: true, name: home_data}, w: {external: true, name: shared}}';
  assert.deepEqual(checkStack({ name: 's', compose, ...server, locked }).map((f) => [f.level, f.setting, f.value]), [['unsafe', 'volumes.v.name', 'home_data']]);
  assert.ok(isReadable(compose) && !isReadable('services: ['));
});

test('a stack does not open the volume of another one by the chance of its name', () => {
  const owned = [{ name: 's_data', stack: 'movies' }];
  const found = (volume) => checkStack({ name: 's', compose: `services: {a: {image: x}}\nvolumes: {data: ${volume}}`, ...server, owned }).map((f) => [f.level, f.setting, f.value]);
  assert.deepEqual(found('{}'), [['refused', 'volumes.data.name', 's_data']]);
  for (const volume of ['{external: true, name: s_data}', '{name: other}']) assert.deepEqual(found(volume), []);
});

test('no stack creates a volume under a name of Marineris', () => {
  const refused = (name, volumes = server.volumes) => checkStack({ name: 's', compose: `services: {a: {image: x}}\nvolumes: {v: {name: ${name}}}`, ...server, volumes }).some((f) => f.level === 'refused');
  assert.deepEqual(['marineris_later', 'marineris_media_data', 'marineris-later', 's_later'].map((n) => refused(n)), [true, false, false, false]);
  assert.equal(refused('marineris_old', [{ name: 'marineris_old', driver: 'local' }]), false);
});

test('the images of a stack, as they will be pulled', () => {
  assert.deepEqual(imagesOf('services: {b: {image: "x:${TAG}"}, a: {image: y}}', 'TAG=2'), [{ service: 'a', image: 'y' }, { service: 'b', image: 'x:2' }]);
  assert.deepEqual(imagesOf('services: ['), []);
});

test('the YAML the demo reads', () => {
  assert.deepEqual(parseYaml('a: "x # y" # note\nb:\n- 1:2\n- c: d\n  e: [f, {g: "h, i"}]\n-\n  - j\nk: |\n  one\n  two\nl: {m: ,\n  n: https://o}\n'), {
    a: 'x # y', b: ['1:2', { c: 'd', e: ['f', { g: 'h, i' }] }, ['j']], k: 'one\ntwo\n', l: { m: null, n: 'https://o' },
  });
  for (const bad of ['a: *b', 'a: &b c', 'a: [b', 'a: 1\n---\nb: 1', 'a: b\n c: d']) assert.throws(() => parseYaml(bad), Error, bad);
  assert.throws(() => parseYaml('a: 1\na: 2'), /already defined/);
});
