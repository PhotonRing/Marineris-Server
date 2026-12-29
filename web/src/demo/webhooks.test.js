import test from 'node:test';
import assert from 'node:assert/strict';
import { addressError, formatAddressError } from './webhooks.js';

// The same refusals as TestWebhookAddress (internal/validate).
test('a webhook goes to HTTPS addresses on the internet', () => {
  for (const a of ['https://hooks.example.com', 'https://Hooks.Example.com/AbC/d-e_f~g?key=a%20b&x=1', 'https://hooks.example.com:8443/in', 'https://hooks.example.com/@home;v=1']) assert.equal(addressError(a), '', a);
  for (const [a, why] of [
    ['', 'is required'],
    ['hooks.example.com/in', 'must start with https://'],
    ['http://hooks.example.com/in', 'must start with https://'],
    ['https:hooks.example.com', 'must be an address like'],
    ['https://hooks.example.com:/in', 'must be an address like'],
    ['https://hooks.example.com:70000/', 'must be an address like'],
    ['https://hooks.example.com/a b', 'must be an address like'],
    ['https://nas/in', 'must be an address like'],
    ['https://hooks.example.com/in#a', 'must not contain a # part'],
    ['https://me:pw@hooks.example.com/', 'must not contain a username or a password'],
    ['https://10.0.0.5/in', 'must be on the internet'],
    ['https://[::1]/in', 'must be on the internet'],
    ['https://localhost/in', 'must be on the internet'],
  ]) assert.ok(addressError(a).startsWith(why), `${a}: ${addressError(a)}`);
});

// The same as TestTheAddressOfEachFormat (internal/webhooks).
test('each app has its own kind of address', () => {
  for (const [format, good, bad] of [
    ['ntfy', ['/my-topic', ':8443/A_b-1'], ['', '/', '/a/json', '/a/', '/a?auth=x', '/a?', '/a.x', `/${'a'.repeat(65)}`]],
    ['gotify', ['', '/', '/push', '/push/'], ['/message', '/a/message/', '/?token=a']],
    ['discord', ['/api/webhooks/123/aB_-9', '/api/v10/webhooks/123/aB', '/api/webhooks/123/aB?thread_id=5'], ['', '/', '/channels/1/2', '/api/webhooks/123', '/api/webhooks/123/a/slack', '/api/webhooks/a/a']],
    ['generic', ['', '/', '/a/b?c=d'], []],
  ]) {
    for (const path of good) assert.equal(formatAddressError(format, `https://h.example.com${path}`), '', `${format}: ${path}`);
    for (const path of bad) assert.match(formatAddressError(format, `https://h.example.com${path}`), /^must be that of/, `${format}: ${path}`);
  }
});
