import test from 'node:test';
import assert from 'node:assert/strict';
import { newShare, nfsVersions, otherUsers, shareError, shareRows, sharesToSend } from './shares.js';

const films = { name: 'films', kind: 'NFS', server: 'nas', folder: '/films', version: '4', read_only: false, options: '', editable: true, used_by: ['app', 'web'] };
const photos = { ...films, name: 'photos', kind: 'SMB', editable: false, used_by: [] };
const mount = (source, more) => ({ type: 'volume', source, target: '/x', newVolume: false, ...more });

test('only new and changed shares are sent, each with the mount that shows it', () => {
  const stored = [films, photos];
  const rows = shareRows(stored);
  assert.deepEqual(sharesToSend([mount('films')], rows, stored), []);
  rows[0].server = '10.0.0.2';
  const mounts = [mount('data'), mount('films'), mount('music', { newVolume: true, share: newShare('NFS') }), mount('plain', { newVolume: true })];
  const sent = sharesToSend(mounts, rows, stored);
  assert.deepEqual(sent.map((s) => [s.row, s.share.name, s.share.new, s.share.server]), [[2, 'music', true, ''], [1, 'films', undefined, '10.0.0.2']]);
  assert.equal('used_by' in sent[1].share, false);
  // The kind was chosen, then another volume.
  assert.deepEqual(sharesToSend([mount('data', { share: newShare('NFS') })], shareRows(stored), stored), []);

  const error = (field) => shareError({ message: 'shares: wrong', details: { field } }, sent);
  assert.deepEqual(error('shares.0.name'), { row: 2, field: 'source', text: 'wrong' });
  assert.deepEqual(error('shares.1.server'), { row: 1, field: 'share-server', text: 'wrong' });
  for (const other of ['shares.7.server', 'mounts.0.target', undefined]) assert.equal(error(other), null);
  assert.equal(shareError({ message: 'x', details: { field: 'shares.0.server' } }, sharesToSend([], rows, stored)), null);
});

test('the versions offered hold that of the file', () => {
  assert.deepEqual(nfsVersions('3').map(([v]) => v), ['4', '3']);
  assert.deepEqual(nfsVersions('4.1').map(([v]) => v), ['4', '3', '4.1']);
  assert.deepEqual(nfsVersions('').map(([v]) => v), ['4', '3', '']);
});

test('the other services of a share', () => assert.deepEqual(otherUsers(films, 'app'), ['web']));
