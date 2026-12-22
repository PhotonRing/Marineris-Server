import test from 'node:test';
import assert from 'node:assert/strict';
import { proposed, reproposed } from './clientroute.js';

const domains = [{ id: 1, name: 'mars.example' }, { id: 2, name: 'lab.mars.example' }, { id: 3, name: 'valles.example' }];
const photos = { name: 'Photos', host: 'photos.lab.mars.example', path_prefix: '/app', auth: 'none', allow_list: { groups: [], users: [] } };
const films = { name: 'films', host: 'valles.example', path_prefix: '', auth: 'restricted', allow_list: { groups: [{ id: 3, name: 'family' }], users: [{ id: 2, username: 'lea' }] } };

const options = { pkce: true, id_token_claims: false, refresh_tokens: false, secret_method: 'client_secret_basic' };
const immich = { name: 'Immich', callback_addresses: ['{app}/auth/login', 'app.immich:///oauth-callback'], ...options, secret_method: 'client_secret_post' };
const fromRoute = (route) => proposed({ route }, domains);
const relinked = (form, from, to) => reproposed(form, { route: from }, { route: to }, domains);

test('a new client is filled in from its route', () => {
  assert.deepEqual(fromRoute(null), { name: '', client_id: '', domain_id: 1, callback_addresses: [''], auth: 'authelia', allow_list: { groups: [], users: [] }, ...options });
  assert.deepEqual(fromRoute(photos), { name: 'Photos', client_id: 'photos', domain_id: 2, callback_addresses: ['https://photos.lab.mars.example/app/'], auth: 'authelia', allow_list: { groups: [], users: [] }, ...options });
  assert.deepEqual(fromRoute(films), { name: 'films', client_id: 'films', domain_id: 3, callback_addresses: ['https://valles.example/'], auth: 'restricted', allow_list: { groups: ['family'], users: [2] }, ...options });
});

test('another route replaces what the first filled in, and keeps what was typed', () => {
  assert.deepEqual(relinked(fromRoute(null), null, films), fromRoute(films));
  assert.deepEqual(relinked(fromRoute(films), films, null), fromRoute(null));
  const typed = { ...fromRoute(photos), name: 'Pictures', client_id: 'pictures', callback_addresses: ['https://photos.lab.mars.example/app/callback'] };
  assert.deepEqual(relinked(typed, photos, films), { domain_id: 3, auth: 'restricted', allow_list: { groups: ['family'], users: [2] }, ...options });
});

test('a preset fills in the name, the options and the Callback addresses', () => {
  const of = (choice) => proposed({ preset: immich, ...choice }, domains);
  const app = (address, domain_id) => ({
    name: 'Immich', client_id: 'immich', domain_id, callback_addresses: [`${address}/auth/login`, 'app.immich:///oauth-callback'],
    auth: 'authelia', allow_list: { groups: [], users: [] }, ...options, secret_method: 'client_secret_post',
  });
  assert.deepEqual(of({ route: photos }), app('https://photos.lab.mars.example/app', 2));
  // The route counts, not the address typed before it was chosen.
  assert.deepEqual(of({ route: photos, address: 'elsewhere.example' }), app('https://photos.lab.mars.example/app', 2));
  assert.deepEqual(of({ address: 'photos.valles.example/' }), app('https://photos.valles.example', 3));
  assert.deepEqual(of({}).callback_addresses, ['']);
  // Without a preset, there is no address to type.
  assert.deepEqual(proposed({ address: 'photos.valles.example' }, domains), fromRoute(null));
});

test('another preset or address keeps what was typed', () => {
  const at = { preset: immich, address: 'photos.mars.example' };
  const form = { ...proposed(at, domains), name: 'Pictures', pkce: false };
  const { name, pkce, ...rest } = proposed({}, domains);
  assert.deepEqual(reproposed(form, at, {}, domains), rest);
  const edited = { ...proposed(at, domains), callback_addresses: ['https://photos.mars.example/auth/login'] };
  assert.ok(!('callback_addresses' in reproposed(edited, at, { ...at, address: 'pics.mars.example' }, domains)));
});
