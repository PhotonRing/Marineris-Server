import test from 'node:test';
import assert from 'node:assert/strict';
import { proposeClientID } from './clientid.js';

test('a client ID is proposed from the name, in the characters the server accepts', () => {
  for (const [name, id] of [
    ['Nextcloud', 'nextcloud'],
    ['Home Assistant', 'home-assistant'],
    ['  Médiathèque (2) ', 'mediatheque-2'],
    ['a.b_c', 'a.b_c'],
    ['.hidden.', 'hidden'],
    ['Фото', ''], // nothing to keep: the Administrator types one
    ['X', ''], // two characters at least
    ['a'.repeat(63) + ' b', 'a'.repeat(63)], // 64 at most, without a "-" at the end
  ]) {
    assert.equal(proposeClientID(name), id, name);
  }
});
