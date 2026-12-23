import test from 'node:test';
import assert from 'node:assert/strict';
import { describeOff, describeSkipped, isUnsafe, serviceChoice, stackChoice } from './automatic.js';

const summary = (...services) => ({ may_choose_automatic: true, services: services.map(([name, automatic, pinned = false]) => ({ name, automatic, pinned })) });
const shown = ({ checked, indeterminate }) => (indeterminate ? 'some' : checked ? 'all' : 'none');

test('the checkbox of a stack with several services shows theirs', () => {
  for (const [want, ...services] of [
    ['none', ['app', false], ['db', false]],
    ['some', ['app', true], ['db', false]],
    ['all', ['app', true], ['db', true]],
    ['all', ['app', true], ['db', false, true]],
    ['none', ['app', false], ['db', false, true]],
    ['none', ['app', false, true], ['db', false, true]],
  ]) {
    const c = stackChoice(summary(...services));
    assert.equal(shown(c), want);
    assert.equal(c.service, '');
    assert.match(c.off, services.every((s) => s[2]) ? /pinned/ : /^Choose service by service$/);
  }
});

test('with one service it is that of the service', () => {
  assert.deepEqual(stackChoice(summary(['app', true])), { service: 'app', indeterminate: false, checked: true, off: '' });
  assert.match(stackChoice(summary(['app', false, true])).off, /pinned/);
});

test('it says why it cannot be changed', () => {
  const s = { ...summary(['app', false]), may_choose_automatic: false };
  assert.match(serviceChoice(s, s.services[0], true).off, /unsafe settings/);
  assert.match(serviceChoice(s, s.services[0], false).off, /could not be checked/);
  assert.equal(serviceChoice(summary(['app', false]), { automatic: false }, true).off, '');
});

test('a stack is unsafe from its first setting to the last acceptance', () => {
  assert.equal(isUnsafe({ locked: false, findings: [{ level: 'refused' }] }), false);
  assert.equal(isUnsafe({ locked: false, findings: [{ level: 'unsafe' }] }), true);
  assert.equal(isUnsafe({ locked: true, findings: [] }), true);
});

test('what was turned off is named', () => {
  assert.match(describeOff(['app'], false), /^app is no longer .* only the Owner/);
  assert.match(describeOff(['app', 'db'], true), /^app and db are no longer .* only you, the Owner, can/);
});

test('why the automatic updates skip a stack is said in words', () => {
  assert.equal(describeSkipped(undefined), '');
  for (const why of ['check_off', 'not_checked', 'refused', 'waits_for_owner', 'changes_not_applied', 'old_compose']) {
    assert.match(describeSkipped(why), /^Automatic updates skip this stack for now: [^_]+\.$/);
  }
});
