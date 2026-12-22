import test from 'node:test';
import assert from 'node:assert/strict';
import { accessBody, accessChange, accessForm, admittedText, allowText } from './access.js';

const list = (groups, users) => ({
  groups: groups.map((name, i) => ({ id: i + 1, name })),
  users: users.map((username, i) => ({ id: i + 10, username, display_name: username.toUpperCase() })),
});

test('an Allow-list is shown by its names, abridged when long', () => {
  assert.equal(allowText(list(['family'], ['lea'])), 'family, lea');
  assert.equal(allowText(list(['admins', 'family'], ['lea', 'marc', 'zoe'])), 'admins, family, lea +2');
  assert.equal(allowText(list([], [])), '');
});

test('it is edited by Group names and User ids, and sent only when Restricted', () => {
  const form = accessForm({ auth: 'restricted', allow_list: list(['family'], ['lea', 'marc']) });
  assert.deepEqual(form, { auth: 'restricted', allow_list: { groups: ['family'], users: [10, 11] } });
  assert.deepEqual(accessBody(form), form);
  assert.deepEqual(accessBody({ ...form, auth: 'authelia' }), { auth: 'authelia' });
  assert.deepEqual(accessForm(), { auth: 'authelia', allow_list: { groups: [], users: [] } });
});

test('a changed access is sent whole, and one left as it was is not sent', () => {
  const none = { groups: [], users: [] };
  const family = { auth: 'restricted', allow_list: { groups: ['family', 'friends'], users: [10, 11] } };
  const open = { auth: 'authelia', allow_list: none };
  assert.deepEqual(accessChange(family, family), {});
  assert.deepEqual(accessChange({ auth: 'restricted', allow_list: { groups: ['friends', 'family'], users: [11, 10] } }, family), {});
  assert.deepEqual(accessChange({ ...family, auth: 'authelia' }, family), open);
  assert.deepEqual(accessChange(family, open), family);
  const fewer = { auth: 'restricted', allow_list: { groups: ['family'], users: [10, 11] } };
  assert.deepEqual(accessChange(fewer, family), fewer);
  // An empty Allow-list left alone; emptying one is a change, for the server to refuse.
  const nobody = { auth: 'restricted', allow_list: none };
  assert.deepEqual(accessChange(nobody, nobody), {});
  assert.deepEqual(accessChange(nobody, family), nobody);
  // A list picked, then given up by going back to any User.
  assert.deepEqual(accessChange({ ...family, auth: 'authelia' }, open), {});
});

test('how a User is admitted', () => {
  assert.equal(admittedText({ direct: true, groups: [] }), 'directly');
  assert.equal(admittedText({ direct: true, groups: ['family', 'friends'] }), 'directly and through family, friends');
});
