// The demo reads addresses like the server: the cases are those of
// internal/validate/addressrange_test.go.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { addressText, covers, isRange, overlaps, parseAddress, tooWide } from './addresses.js';

const cases = JSON.parse(readFileSync(new URL('../../../../internal/validate/testdata/address_ranges.json', import.meta.url), 'utf8'));

test('an address or range has one form', () => {
  for (const [typed, form] of Object.entries(cases.forms)) {
    assert.equal(addressText(parseAddress(typed)), form, typed);
    assert.equal(isRange(parseAddress(typed)), form.includes('/'), typed);
  }
  for (const bad of cases.refused) assert.equal(parseAddress(bad), null, JSON.stringify(bad));
});

test('overlap, cover and width', () => {
  for (const c of cases.pairs) {
    const [a, b] = [parseAddress(c.a), parseAddress(c.b)];
    assert.deepEqual([overlaps(a, b), overlaps(b, a), covers(a, b)], [c.overlaps, c.overlaps, c.covers], `${c.a} and ${c.b}`);
  }
  for (const [typed, why] of Object.entries(cases.widths)) assert.equal(tooWide(parseAddress(typed)), why, typed);
});
