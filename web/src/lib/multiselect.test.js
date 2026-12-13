// Run with: npm run test:scripts (node --test).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { filterOptions, toggle, removeLast, moveActive } from './multiselect.js';

const options = [
  { value: 'g:friends', label: 'friends' },
  { value: 'u:2', label: 'Léa Martin', hint: 'lea' },
  { value: 'u:3', label: 'Bob', hint: 'bobby' },
];

test('typing filters the options, ignoring case and accents, label or hint', () => {
  assert.deepEqual(filterOptions(options, 'LEA').map((o) => o.value), ['u:2']);
  assert.deepEqual(filterOptions(options, 'léa').map((o) => o.value), ['u:2']);
  assert.deepEqual(filterOptions(options, 'bobby').map((o) => o.value), ['u:3']);
  assert.deepEqual(filterOptions(options, 'zz'), []);
});

test('an empty query shows every option', () => {
  assert.deepEqual(filterOptions(options, '  ').map((o) => o.value), ['g:friends', 'u:2', 'u:3']);
});

test('choosing an item adds it, choosing it again removes it', () => {
  assert.deepEqual(toggle(['a'], 'b'), ['a', 'b']);
  assert.deepEqual(toggle(['a', 'b'], 'a'), ['b']);
});

test('Backspace removes the last chip that is not locked', () => {
  assert.deepEqual(removeLast(['a', 'b', 'c'], new Set()), ['a', 'b']);
  assert.deepEqual(removeLast(['a', 'b', 'c'], new Set(['c'])), ['a', 'c']);
  assert.deepEqual(removeLast(['a'], new Set(['a'])), ['a']);
  assert.deepEqual(removeLast([], new Set()), []);
});

test('the arrows move through the options and wrap around', () => {
  assert.equal(moveActive(-1, 1, 3), 0);
  assert.equal(moveActive(-1, -1, 3), 2);
  assert.equal(moveActive(2, 1, 3), 0);
  assert.equal(moveActive(0, -1, 3), 2);
  assert.equal(moveActive(1, 1, 0), -1);
});
