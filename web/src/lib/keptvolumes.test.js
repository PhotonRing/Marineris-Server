import test from 'node:test';
import assert from 'node:assert/strict';
import { deletedToast } from './keptvolumes.js';

test('a deleted stack tells which volumes stay, and why', () => {
  for (const nothing of [undefined, { ok: true }, { kept_volumes: [] }]) assert.deepEqual(deletedToast('films', nothing), ['Stack films deleted']);
  const [text, kind] = deletedToast('films', { kept_volumes: [{ name: 'films_data', stack: 'movies' }, { name: 'films_more', stack: 'series', unread: true }, { name: 'films_old', container: 'by-hand' }] });
  assert.equal(kind, 'warn');
  assert.deepEqual(text.split('\n'), [
    'Stack films deleted, except:',
    'Volume films_data: the stack movies uses it',
    'Volume films_more: the file of the stack series cannot be read, and may name it',
    'Volume films_old: the container by-hand uses it',
  ]);
});
