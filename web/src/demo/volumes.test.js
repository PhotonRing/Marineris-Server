import test from 'node:test';
import assert from 'node:assert/strict';
import { listed } from './volumechanges.js';
import { shareIn, stackVolumes } from './volumes.js';

// As TestTheAddressOfAShare in internal/stacks/share_address_test.go.
test('a share gives its address, unless there is a doubt', () => {
  const says = (type, o, device) => { const s = shareIn({ driver: 'local', options: { type, o, device } }); return s && [s.kind, s.address].filter(Boolean).join(' '); };
  assert.equal(shareIn({ driver: 'local' }), undefined);
  assert.equal(shareIn({ driver: 'other', options: { type: 'nfs', o: 'addr=nas', device: ':/films' } }), undefined);
  assert.equal(says('none', 'bind', '/srv'), undefined);
  assert.equal(says('nfs', 'addr=nas,nfsvers=4', ':/films'), 'NFS nas:/films');
  assert.equal(says('nfs', 'addr=fd00::10', ':/films'), 'NFS [fd00::10]:/films');
  assert.equal(says('nfs4', 'nfsvers=4', 'nas:/films'), 'NFS');
  assert.equal(says('cifs', 'username=u,password=a,,addr=b,uid=0', '//nas/films'), 'SMB //nas/films');
  assert.equal(says('cifs', 'addr=192.168.1.10', '//nas/films'), 'SMB //192.168.1.10/films');
  assert.equal(says('cifs', 'addr=a,ip=b', '//nas/films'), 'SMB');
  assert.equal(says('cifs', '', '\\\\nas\\films'), 'SMB');
});

test('the list gives the share of a volume, not its options; and those of a stack go with it', () => {
  const nas = { name: 'films_nas', key: 'nas', driver: 'local', stack: 'films', options: { type: 'cifs', o: 'username=u,password=hunter22', device: '//nas/films' } };
  const db = { stacks: [{ name: 'films', compose: 'services: {a: {image: x}}\n', env: '' }], volumes: [{ name: 'films_data', driver: 'local', stack: 'films' }, nas, { name: 'other', driver: 'local' }] };
  assert.deepEqual(listed(stackVolumes(db, 'films').going), [
    { name: 'films_data', driver: 'local', stack: 'films' },
    { name: 'films_nas', driver: 'local', stack: 'films', share: { kind: 'SMB', address: '//nas/films' } },
  ]);
});
