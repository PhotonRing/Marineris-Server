import test from 'node:test';
import assert from 'node:assert/strict';
import { keepAccepted, review, sameSettings, unsafeSettings } from './acceptance.js';

const unsafe = (setting, value = 'true', service = 'app') => ({ service, setting, value, message: '', level: 'unsafe' });
const refused = { setting: 'volumes', value: '/etc', message: '', level: 'refused' };

test('the state of a stack', () => {
  const accepted = unsafeSettings([unsafe('privileged')]);
  for (const [findings, want] of [
    [[], 'clear'],
    [[unsafe('privileged')], 'accepted'],
    [[unsafe('privileged'), unsafe('privileged')], 'waiting'],
    [[unsafe('privileged', 'false')], 'waiting'],
    [[unsafe('privileged', 'true', 'web')], 'waiting'],
    [[unsafe('privileged'), refused], 'refused'],
  ]) assert.equal(review(findings, accepted).policy, want, JSON.stringify(findings));
});

test('acceptances end with their setting, and lists compare in any order', () => {
  const both = unsafeSettings([unsafe('privileged'), unsafe('pid', 'host')]);
  assert.deepEqual(keepAccepted([unsafe('pid', 'host')], both), [both[1]]);
  assert.ok(sameSettings(both, both.toReversed()));
  assert.ok(!sameSettings(both, [...both, both[0]]));
});
