import test from 'node:test';
import assert from 'node:assert/strict';
import { accessBody, accessForm, admittedText, allowText } from './access.js';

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

test('how a User is admitted', () => {
  assert.equal(admittedText({ direct: true, groups: [] }), 'directly');
  assert.equal(admittedText({ direct: true, groups: ['family', 'friends'] }), 'directly and through family, friends');
});
