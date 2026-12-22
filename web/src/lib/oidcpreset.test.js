import test from 'node:test';
import assert from 'node:assert/strict';
import { appAddress, appOf, presetCallbacks, presetSteps } from './oidcpreset.js';

const preset = {
  callback_addresses: ['{app}/oidc/code', '{app}/index.php/oidc/code', 'app.photos:///callback'],
  steps: [
    { title: 'Install', text: 'Do it.' },
    { title: 'Paste', text: '', fields: [
      { label: 'URL', value: '{app}/', help: 'Public' }, { label: 'ID', value: '{client_id}' }, { label: 'Secret', value: '{secret}' },
      { label: 'JSON', value: '{"id":"{client_id}","secret":"{secret}","url":"{issuer}"}' },
    ] },
  ],
};
const client = { client_id: 'photos', issuer: 'https://auth.mars.example', callback_addresses: ['https://photos.mars.example/app/index.php/oidc/code', 'https://photos.mars.example/app/oidc/code'] };

test('the address of an app is accepted as people type it', () => {
  for (const [typed, want] of [
    ['', ''], ['  ', ''], ['photos.mars.example', 'https://photos.mars.example'], [' https://photos.mars.example/ ', 'https://photos.mars.example'],
    ['https://mars.example/photos//', 'https://mars.example/photos'], ['photos.mars.example:8443', 'https://photos.mars.example:8443'], ['http://localhost:3000', 'http://localhost:3000'],
  ]) assert.equal(appAddress(typed), want, typed);
});

test('Callback addresses are worked out from the address of the app, and back', () => {
  const app = 'https://photos.mars.example/app';
  assert.deepEqual(presetCallbacks(preset, app), [`${app}/oidc/code`, `${app}/index.php/oidc/code`, 'app.photos:///callback']);
  assert.deepEqual(presetCallbacks(preset, ''), ['']);
  assert.equal(appOf(preset, client.callback_addresses), app);
  assert.equal(appOf(preset, ['app.photos:///callback', 'https://photos.mars.example/other']), '');
});

test('the steps have the values of the client, and the secret only when it is known', () => {
  const values = (secret) => presetSteps(preset, client, secret)[1].fields.map((f) => [f.value, f.secret, f.partial]);
  assert.deepEqual(values('s3cret'), [
    ['https://photos.mars.example/app/', false, false], ['photos', false, false], ['s3cret', false, false],
    ['{"id":"photos","secret":"s3cret","url":"https://auth.mars.example"}', false, false],
  ]);
  assert.deepEqual(values('').slice(2), [
    ['CLIENT_SECRET', true, false],
    ['{"id":"photos","secret":"CLIENT_SECRET","url":"https://auth.mars.example"}', false, true],
  ]);
  assert.deepEqual(presetSteps(preset, client)[0], { title: 'Install', text: 'Do it.', fields: [] });
});
