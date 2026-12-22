import test from 'node:test';
import assert from 'node:assert/strict';
import { emailError, emailShared } from './emails.js';

const users = [
  { id: 1, email: 'a@mars.example' },
  { id: 2, email: 'us@mars.example' },
  { id: 3, email: 'Us@mars.example' },
  { id: 4, email: '' },
  { id: 5, email: '' },
];
const invites = [{ kind: 'invite', email: 'new@mars.example' }];

test('an address shared by two Users is flagged, whatever its case', () => {
  assert.deepEqual(users.filter((u) => emailShared(users, u)).map((u) => u.id), [2, 3]);
});

test('an address belongs to one User or Invite', () => {
  const error = (address, current) => emailError(address, { users, invites, current });
  assert.equal(error('A@mars.example'), 'is already used by another User');
  assert.equal(error('NEW@mars.example'), 'is reserved by a pending Invite');
  assert.equal(error('nobody'), 'must be an e-mail address like name@example.com');
  assert.equal(error('free@mars.example'), '');
  assert.equal(error(''), '');
  // The one they already have.
  assert.equal(error('US@mars.example', 'us@mars.example'), '');
});
