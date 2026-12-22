import test from 'node:test';
import assert from 'node:assert/strict';
import { fromRoute, relinked } from './clientroute.js';

const domains = [{ id: 1, name: 'mars.example' }, { id: 2, name: 'lab.mars.example' }, { id: 3, name: 'valles.example' }];
const photos = { name: 'Photos', host: 'photos.lab.mars.example', path_prefix: '/app', auth: 'none', allow_list: { groups: [], users: [] } };
const films = { name: 'films', host: 'valles.example', path_prefix: '', auth: 'restricted', allow_list: { groups: [{ id: 3, name: 'family' }], users: [{ id: 2, username: 'lea' }] } };

test('a new client is filled in from its route', () => {
  assert.deepEqual(fromRoute(null, domains), { name: '', client_id: '', domain_id: 1, callback_addresses: [''], auth: 'authelia', allow_list: { groups: [], users: [] } });
  assert.deepEqual(fromRoute(photos, domains), { name: 'Photos', client_id: 'photos', domain_id: 2, callback_addresses: ['https://photos.lab.mars.example/app/'], auth: 'authelia', allow_list: { groups: [], users: [] } });
  assert.deepEqual(fromRoute(films, domains), { name: 'films', client_id: 'films', domain_id: 3, callback_addresses: ['https://valles.example/'], auth: 'restricted', allow_list: { groups: ['family'], users: [2] } });
});

test('another route replaces what the first filled in, and keeps what was typed', () => {
  assert.deepEqual(relinked(fromRoute(null, domains), null, films, domains), fromRoute(films, domains));
  assert.deepEqual(relinked(fromRoute(films, domains), films, null, domains), fromRoute(null, domains));
  const typed = { ...fromRoute(photos, domains), name: 'Pictures', client_id: 'pictures', callback_addresses: ['https://photos.lab.mars.example/app/callback'] };
  assert.deepEqual(relinked(typed, photos, films, domains), { domain_id: 3, auth: 'restricted', allow_list: { groups: ['family'], users: [2] } });
});
