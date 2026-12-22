// The forms and the demo refuse what the server refuses, in the same words:
// the cases are those of internal/validate/title_test.go.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { sharedText, titleError, visibleTextError } from './titles.js';

const cases = JSON.parse(readFileSync(new URL('../../../internal/validate/testdata/titles.json', import.meta.url), 'utf8'));

for (const [name, check] of [['title', titleError], ['text', visibleTextError]]) {
  test(`${name}: what the server accepts and refuses, in its words`, () => {
    assert.ok(cases[name].accepted.length && cases[name].refused.length);
    for (const s of cases[name].accepted) assert.equal(check(s), '', JSON.stringify(s));
    for (const { text, error } of cases[name].refused) assert.equal(check(text), error, JSON.stringify(text));
  });
}

test('variation selectors and spaces around go without an error', () => {
  assert.equal(sharedText(' \u2764\ufe0f Home \u2600\ufe0e '), '\u2764 Home \u2600');
});
