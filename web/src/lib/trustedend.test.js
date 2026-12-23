import test from 'node:test';
import assert from 'node:assert/strict';
import { dayIn, dayOf, endFor, isLater } from './trustedend.js';

test('a day ends with its last second, where the Administrator is', () => {
  assert.equal(new Date(endFor('2027-01-05')).getTime(), new Date(2027, 0, 5, 23, 59, 59).getTime());
  assert.equal(dayOf(endFor('2027-01-05')), '2027-01-05');
  assert.equal(endFor(''), null);
  assert.equal(dayOf(null), '');
  assert.equal(dayIn(30, new Date(2026, 11, 22, 23, 30)), '2027-01-21');
});

test('an end whose day is not changed stays as it was', () => {
  const was = new Date(2027, 0, 5, 10, 20, 30).toISOString();
  assert.equal(endFor('2027-01-05', was), was);
  assert.notEqual(endFor('2027-01-04', was), was);
});

test('a later end, or none, is later; a first end is not', () => {
  const [jan, feb] = ['2027-01-05T00:00:00Z', '2027-02-05T00:00:00Z'];
  assert.equal(isLater(jan, feb), true);
  assert.equal(isLater(jan, null), true);
  assert.equal(isLater(feb, jan), false);
  assert.equal(isLater(jan, jan), false);
  assert.equal(isLater(null, jan), false);
  assert.equal(isLater(null, null), false);
});
