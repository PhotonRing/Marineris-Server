// The demo reads and writes shares as the server does: the same cases are in
// internal/stacks/share_fields_test.go.
import test from 'node:test';
import assert from 'node:assert/strict';
import { editService, parseServices } from './compose.js';
import { editShares, sharesOf } from './shares.js';

const compose = `services:
  app:
    image: app:1
    volumes:
      - films:/films
  web:
    image: web:1
    volumes: ["films:/srv:ro"]
volumes:
  data: {}
  # On the NAS
  films:
    driver_opts:
      type: nfs
      o: "addr=nas.example.com,rw,nfsvers=4.1,soft,timeo=50" # soft: the player hangs otherwise

      device: ":/volume1/films"
  music:
    driver: local
    driver_opts: {type: nfs, o: 'nosuid,nodev,addr=192.168.1.10,vers=3,nolock,ro', device: "nas:/music"}
  photos:
    driver_opts:
      type: cifs
      o: username=u,password=hunter22
      device: nas/photos
`;
const shares = (text) => sharesOf(text, parseServices(text));
const edit = (text, ...sent) => editShares(text, sent).compose;
const share = (name) => shares(compose).find((s) => s.name === name);

test('shares are read, with the services that use them', () => {
  assert.deepEqual(shares(compose).map((s) => [s.name, s.kind, s.server, s.folder, s.version, s.read_only, s.options, s.editable, s.used_by.join(' ')]), [
    ['films', 'NFS', 'nas.example.com', '/volume1/films', '4.1', false, 'soft,timeo=50', true, 'app web'],
    ['music', 'NFS', '192.168.1.10', '/music', '3', true, '', true, ''],
    ['photos', 'SMB', '', '', '', false, '', false, ''],
  ]);
  const one = (o, device = ':/f', more = '') => shares(`services:\nvolumes:\n  s: {${more}driver_opts: {type: nfs, o: "${o}", device: "${device}"}}\n`)[0].editable;
  for (const o of ['addr=10.0.0.2', 'addr=fd00::2,nfsvers=4', 'addr=${NAS:-nas},nfsvers=4', 'addr=10.0.0.2,lock,vers=3']) assert.equal(one(o), true, o);
  for (const o of ['nfsvers=4', 'addr=n,vers=2', 'addr=n,vers=4,nfsvers=3', 'addr=n,ro,rw', 'addr=n,addr=m', 'addr=n, soft', 'addr=n,dev', 'addr=n,${MORE}', 'addr=${NAS:-a,ro}', 'addr=n,password=x', 'addr=n,rslave']) assert.equal(one(o), false, o);
  assert.equal(one('addr=n', '/f'), false);
  assert.equal(one('addr=n', ':/f', 'driver: other, '), false);
});

test('a change writes only that', () => {
  const [films, music] = ['addr=nas.example.com,rw,nfsvers=4.1,soft,timeo=50', 'nosuid,nodev,addr=192.168.1.10,vers=3,nolock,ro'];
  for (const [name, change, old, next] of [
    ['films', {}, '', ''],
    ['films', { server: '10.0.0.2' }, films, 'addr=10.0.0.2,rw,nfsvers=4.1,soft,timeo=50,nosuid,nodev'],
    ['films', { read_only: true }, films, 'addr=nas.example.com,ro,nfsvers=4.1,soft,timeo=50,nosuid,nodev'],
    ['films', { options: 'timeo=50, noexec' }, films, 'addr=nas.example.com,rw,nfsvers=4.1,nosuid,nodev,timeo=50,noexec'],
    ['films', { version: '3' }, films, 'addr=nas.example.com,rw,nfsvers=3,soft,timeo=50,nosuid,nodev,nolock'],
    ['music', { folder: '/more' }, 'nas:/music', 'nas:/more'],
    ['music', { version: '4' }, music, 'nosuid,nodev,addr=192.168.1.10,vers=4,ro'],
  ]) assert.equal(edit(compose, { ...share(name), ...change }), compose.replace(old, next));
});

test('a new share is declared with the mount that uses it', () => {
  const films = { name: 'films', kind: 'NFS', new: true, server: 'nas', folder: '/films', version: '3', read_only: true, options: 'soft' };
  const mounts = [{ type: 'volume', source: 'films', target: '/films', read_only: false }];
  const want = `services:
  app:
    image: x
    volumes:
      - films:/films
volumes:
  films:
    driver: local
    driver_opts:
      type: nfs
      o: "addr=nas,nfsvers=3,ro,nosuid,nodev,soft,nolock"
      device: ":/films"
`;
  assert.equal(editService(editShares('services:\n  app:\n    image: x\n', [films]).compose, 'app', { mounts }), want);
  assert.equal(shares(want)[0].editable, true);
  assert.equal(edit(compose, { ...films, name: 'more' }), `${compose}${want.slice(want.indexOf('  films:\n')).replace('films:', 'more:')}`);
});

test('a refused share names its field', () => {
  const good = { name: 'new', kind: 'NFS', new: true, server: 'nas', folder: '/f', version: '4', read_only: false, options: '' };
  for (const [change, field] of [
    [{ name: 'data' }, 'name'], [{ name: '' }, 'name'], [{ new: false }, 'name'], [{ kind: 'CIFS' }, 'kind'],
    [{ server: '' }, 'server'], [{ server: 'nas:/films' }, 'server'], [{ server: 'nas,ro' }, 'server'], [{ folder: 'films' }, 'folder'], [{ folder: '/a,b' }, 'folder'],
    [{ version: '' }, 'version'], [{ options: 'soft,addr=x' }, 'options'], [{ options: 'suid' }, 'options'], [{ options: 'bind' }, 'options'], [{ options: 'password=x' }, 'options'], [{ options: '${MORE}' }, 'options'],
  ]) assert.throws(() => edit(compose, { ...good, ...change }), (err) => err.field === `shares.0.${field}`, JSON.stringify(change));
  assert.throws(() => edit(compose, good, good), (err) => err.field === 'shares.1.name');
});
