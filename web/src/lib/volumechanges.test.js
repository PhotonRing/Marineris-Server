import test from 'node:test';
import assert from 'node:assert/strict';
import { describeVolumeChange, volumeChangesMark } from './volumechanges.js';

test('what Docker has decides what is said', () => {
  const kept = 'This change is not applied: Docker cannot change a volume without deleting its data.';
  assert.equal(describeVolumeChange({ is: '', wants: '' }), kept);
  assert.equal(describeVolumeChange({ is: '', wants: 'SMB' }), `${kept} To use the Network share, declare it under another volume name.`);
  for (const wants of ['', 'NFS']) assert.match(describeVolumeChange({ is: 'NFS', wants }), /^This change is waiting to be applied/);
});

test('the mark names the volumes', () => {
  assert.equal(volumeChangesMark([]), '');
  assert.equal(volumeChangesMark([{ name: 'data' }]), 'volume data: change not applied');
  assert.equal(volumeChangesMark([{ name: 'data' }, { name: 'films' }]), 'volumes data, films: changes not applied');
});
