import test from 'node:test';
import assert from 'node:assert/strict';
import { deletedVolume, deletedWithStack } from './volumedeletion.js';

const data = { name: 'films_data' };
const nfs = { name: 'films_nas', share: { kind: 'NFS', address: 'nas:/films' } };
const smb = { name: 'films_old', share: { kind: 'SMB' } };

test('only the deletion of an ordinary volume destroys data', () => {
  assert.equal(deletedVolume(undefined), 'permanently destroys its data.');
  assert.equal(deletedVolume(nfs.share), 'only removes the volume from this server: the files of the NFS share nas:/films stay on the other machine.');
  assert.equal(deletedVolume(smb.share), 'only removes the volume from this server: the files of the SMB share stay on the other machine.');
});

test('a stack deleted with its volumes speaks of data loss for its ordinary volumes only', () => {
  const says = (volumes) => Object.values(deletedWithStack(volumes));
  assert.deepEqual(says(null), ['Also delete its volumes (data loss)', '']);
  assert.deepEqual(says([data]), ['Also delete its volumes (data loss)', '']);
  assert.deepEqual(says([data, nfs, smb]), ['Also delete its volumes (data loss)', 'Except Network shares, whose files stay on the other machine: films_nas, NFS share nas:/films; films_old, SMB share.']);
  assert.deepEqual(says([nfs]), ['Also delete its volumes', 'Only Network shares, whose files stay on the other machine: films_nas, NFS share nas:/films.']);
  assert.deepEqual(says([]), ['Also delete its volumes', '']); // never deployed: there is nothing to lose
});
