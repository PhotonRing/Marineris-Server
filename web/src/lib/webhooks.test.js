import test from 'node:test';
import assert from 'node:assert/strict';
import { outcome, webhookBody } from './webhooks.js';

const form = { name: 'Script', format: 'generic', address: '', token: '', removeToken: false };
const saved = { id: 1, name: 'Script', format: 'generic', host: 'a.example', token_set: true };

test('a new webhook always sends its address, and a token only when there is one', () => {
  assert.deepEqual(webhookBody(form), { name: 'Script', format: 'generic', address: '' });
  assert.deepEqual(webhookBody({ ...form, address: 'https://a.example/', token: 't' }), { name: 'Script', format: 'generic', address: 'https://a.example/', token: 't' });
});

test('a changed webhook leaves out what stays', () => {
  assert.deepEqual(webhookBody(form, saved), { name: 'Script', format: 'generic' });
  assert.deepEqual(webhookBody({ ...form, address: ' ' }, saved), { name: 'Script', format: 'generic' });
  assert.deepEqual(webhookBody({ ...form, token: 'typed before', removeToken: true }, saved), { name: 'Script', format: 'generic', token: '' });
});

test('a format without a token sends none, and one that needs it does not remove it', () => {
  const typed = { ...form, token: 'typed before', removeToken: true };
  assert.deepEqual(webhookBody(typed, saved, 'none'), { name: 'Script', format: 'generic' });
  assert.deepEqual(webhookBody(typed, saved, 'required'), { name: 'Script', format: 'generic', token: 'typed before' });
});

test('a test says the status of the answer, or that there was none', () => {
  assert.deepEqual(outcome({ ok: true, status: 204 }), { ok: true, text: 'Test sent: the webhook answered HTTP 204.' });
  assert.deepEqual(outcome({ ok: false, status: 404 }), { ok: false, text: 'The test failed: the webhook answered HTTP 404.' });
  assert.deepEqual(outcome({ ok: false, status: 0 }), { ok: false, text: 'The test failed: no answer.' });
});
