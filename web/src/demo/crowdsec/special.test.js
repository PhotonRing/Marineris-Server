// The cases are those of internal/validate/specialaddress_test.go.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { parseAddress } from './addresses.js';
import { special } from './special.js';

const cases = JSON.parse(readFileSync(new URL('../../../../internal/validate/testdata/special_addresses.json', import.meta.url), 'utf8'));

test('special ranges are named, and public addresses pass', () => {
  for (const [typed, name] of Object.entries(cases.special)) assert.equal(special(parseAddress(typed)), name, typed);
  for (const typed of cases.public) assert.equal(special(parseAddress(typed)), '', typed);
});
