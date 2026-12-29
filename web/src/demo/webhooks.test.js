// The demo refuses the addresses of webhooks like the server: the cases are those of
// webhook_shared_test.go in internal/validate and of format_addresses_test.go in
// internal/webhooks.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { addressError, formatAddressError, localAddressError } from './webhooks.js';

const read = (file) => JSON.parse(readFileSync(new URL(`../../../internal/${file}`, import.meta.url), 'utf8'));

function agrees({ accepted, refused }, errorOf) {
  for (const address of accepted) assert.equal(errorOf(address), '', address);
  for (const [address, why] of Object.entries(refused)) assert.equal(errorOf(address), why, address);
}

const { internet, local } = read('validate/testdata/webhook_addresses.json');
const tooLong = `https://hooks.example.com/${'a'.repeat(2048)}`; // not in a file to review

test('a webhook goes to HTTPS addresses on the internet', () => {
  agrees(internet, addressError);
  assert.equal(addressError(tooLong), 'is longer than 2048 characters');
});

test('a webhook of the local network goes there only, over HTTP too', () => {
  agrees(local, localAddressError);
  assert.equal(localAddressError(tooLong), 'is longer than 2048 characters');
});

test('each app has its own kind of address', () => {
  for (const [format, cases] of Object.entries(read('webhooks/testdata/format_addresses.json'))) agrees(cases, (address) => formatAddressError(format, address));
});
