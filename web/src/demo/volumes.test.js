import test from 'node:test';
import assert from 'node:assert/strict';
import { newVolumes, shareIn, stackVolumes } from './volumes.js';

// As TestTheAddressOfAShare in internal/stacks/share_address_test.go.
test('a share gives its address, unless there is a doubt', () => {
  const says = (type, o, device) => { const s = shareIn({ type, o, device }); return s && [s.kind, s.address].filter(Boolean).join(' '); };
  assert.equal(shareIn(undefined), undefined);
  assert.equal(says('none', 'bind', '/srv'), undefined);
  assert.equal(says('nfs', 'addr=nas,nfsvers=4', ':/films'), 'NFS nas:/films');
  assert.equal(says('nfs', 'addr=fd00::10', ':/films'), 'NFS [fd00::10]:/films');
  assert.equal(says('nfs4', 'nfsvers=4', 'nas:/films'), 'NFS');
  assert.equal(says('cifs', 'username=u,password=a,,addr=b,uid=0', '//nas/films'), 'SMB //nas/films');
  assert.equal(says('cifs', 'addr=192.168.1.10', '//nas/films'), 'SMB //192.168.1.10/films');
  assert.equal(says('cifs', 'addr=a,ip=b', '//nas/films'), 'SMB');
  assert.equal(says('cifs', '', '\\\\nas\\films'), 'SMB');
});

test('a deployment creates the volumes that are missing, which go with their stack', () => {
  const stack = { name: 'films', env: 'NAS=nas', compose: 'services: {a: {image: x}}\nvolumes:\n  data: {}\n  old: {external: true}\n  nas:\n    driver_opts: {type: nfs, o: "addr=${NAS}", device: ":/films"}\n' };
  const db = { stacks: [stack], volumes: [{ name: 'films_data', stack: 'films' }] };
  const made = newVolumes(db, stack);
  assert.deepEqual(made.map((v) => [v.name, v.stack, v.share]), [['films_nas', 'films', { kind: 'NFS', address: 'nas:/films' }]]);
  db.volumes.push(...made);
  assert.deepEqual(newVolumes(db, stack), []);
  assert.deepEqual(stackVolumes(db, 'films').going.map((v) => v.name), ['films_data', 'films_nas']);
});
