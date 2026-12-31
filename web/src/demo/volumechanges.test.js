import test from 'node:test';
import assert from 'node:assert/strict';
import { volumesOf } from './policy.js';
import { listed, missingVolumes, renameVolumes, volumeChanges } from './volumechanges.js';

const file = (volumes) => volumesOf({ name: 's', compose: `services:\n  a:\n    image: x\nvolumes:\n${volumes}`, env: 'NAS=nas' });
const nfs = (o) => file(`  v:\n    driver_opts:\n      type: nfs\n      o: "${o}"\n      device: ":/films"\n`);
const plain = file('  v: {}\n');
const deployed = (declared) => missingVolumes([], 's', declared, '');
const changes = (before, after) => volumeChanges(deployed(before), 's', after);

test('a volume is compared with its declaration, as on the server', () => {
  for (const [what, before, after, want] of [
    ['the same', plain, file('  v:\n    driver: local\n'), []],
    ['variables, and another order', nfs('addr=nas,nosuid'), nfs('nosuid,addr=${NAS},'), []],
    ['the last of two wins', nfs('addr=nas,ro,rw'), nfs('addr=nas,rw,ro'), [{ name: 'v', is: 'NFS', wants: 'NFS' }]],
    ['ordinary to share', plain, nfs('addr=nas'), [{ name: 'v', is: '', wants: 'NFS' }]],
    ['share to ordinary', nfs('addr=nas'), plain, [{ name: 'v', is: 'NFS', wants: '' }]],
    ['another driver', plain, file('  v:\n    driver: x\n'), [{ name: 'v', is: '', wants: '' }]],
    ['external', plain, file('  v:\n    external: true\n    name: s_v\n    driver: x\n'), []],
  ]) assert.deepEqual(changes(before, after), want, what);
  assert.deepEqual(volumeChanges([], 's', nfs('addr=nas')), [], 'not created yet');
});

test('a deployment creates what is missing, and a rename changes no volume', () => {
  const volumes = deployed(plain);
  assert.deepEqual(missingVolumes(volumes, 's', nfs('addr=nas'), ''), []);
  renameVolumes(volumes, 's', 't');
  const after = volumesOf({ name: 't', compose: 'services: {a: {image: x}}\nvolumes: {v: {driver: x}}\n' });
  assert.deepEqual(missingVolumes(volumes, 't', after, ''), []);
  assert.deepEqual(volumeChanges(volumes, 't', after), [{ name: 'v', is: '', wants: '' }]);
  assert.deepEqual(Object.keys(listed(volumes)[0]).sort(), ['created_at', 'driver', 'mountpoint', 'name', 'stack', 'system']);
});
