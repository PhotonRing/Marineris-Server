import test from 'node:test';
import assert from 'node:assert/strict';
import { concerned, describeFailure, describeUpdate, isPassing, returnOff, sayFollowers, sayReason, sayRecreatedToo, stackUpdateOff, updateOff } from './stackupdate.js';

const now = Date.parse('2026-12-23T12:00:00Z');
const ended = '2026-12-23T11:50:00Z';
const one = { return: false, services: ['app', 'db'], updated: ['app'], actor: 'admin', started_at: ended };
const describe = (update) => describeUpdate({ ...one, ...update }, now);
const text = (update) => { const d = describe(update); return [d.title, ...d.lines].join(' '); };

test('a reason of the API is said without its prefix', () => {
  assert.equal(sayReason('updates: the Previous image is no longer on the server'), 'the Previous image is no longer on the server');
  assert.equal(sayReason('Error response from daemon: port is already allocated.'), 'port is already allocated');
  assert.equal(sayReason('stacks: Error response from daemon: no such image'), 'no such image');
  assert.equal(sayReason('its healthcheck fails'), 'its healthcheck fails');
  assert.equal(sayReason('Post "http://x": context deadline exceeded'), 'this took too long');
});

test('what Docker often says of a download is said as the check says it', () => {
  assert.match(sayReason("Error response from daemon: pull access denied for app, repository does not exist or may require 'docker login'"), /^the registry asks for a sign-in/);
  assert.match(sayReason('Error response from daemon: manifest for app:2 not found: manifest unknown'), /^the registry has no such image or tag/);
  assert.match(sayReason('toomanyrequests: You have reached your pull rate limit'), /^the registry had too many requests/);
});

test('each step of an update says what happens', () => {
  assert.match(text({ step: 'waiting' }), /once the update of another stack is over/);
  assert.match(text({ step: 'downloading', updated: [] }), /run as before/);
  assert.match(text({ step: 'starting' }), /Starting app with its newer image/);
  assert.match(text({ step: 'watching', updated: ['app', 'db'] }), /whether app and db start properly/);
  assert.match(text({ step: 'returning', failure: { service: 'app', reason: 'it restarted' } }), /app did not start properly: it restarted\. .*previous image is coming back/);
  assert.match(text({ return: true, services: ['app'], updated: [], step: 'returning' }), /app .*previous image/);
  assert.deepEqual(describe({ step: 'watching' }).steps, ['downloading', 'starting', 'watching']);
  assert.deepEqual(describe({ step: 'waiting' }).steps, ['waiting', 'downloading', 'starting', 'watching']);
  assert.deepEqual(describe({ step: 'returning' }).steps, ['downloading', 'starting', 'watching', 'returning']);
  assert.deepEqual(describe({ return: true, step: 'returning' }).steps, ['returning']);
});

test('each result has its own title, tone and logs', () => {
  const failure = { service: 'app', reason: 'its healthcheck fails' };
  const worse = { service: 'db', reason: 'it stopped with exit code 1' };
  const hand = { return: true, services: ['app'], updated: [] };
  const over = (update) => { const { tone, title, logs } = describe({ ended_at: ended, ...update }); return [tone, title, logs]; };
  assert.deepEqual(over({ outcome: 'updated' }), ['ok', 'Updated', []]);
  assert.deepEqual(over({ outcome: 'up_to_date', updated: [] }), ['ok', 'Already up to date', []]);
  assert.deepEqual(over({ outcome: 'download_failed', updated: [], failure }), ['warning', 'The update stopped before it changed anything', []]);
  assert.deepEqual(over({ outcome: 'returned', failure }), ['warning', 'The update failed: the previous image is back', ['app']]);
  assert.deepEqual(over({ outcome: 'return_failed', failure, return_failure: worse }), ['error', 'The update failed, and so did the return to the previous image', ['app', 'db']]);
  assert.deepEqual(over({ ...hand, outcome: 'returned' }), ['ok', 'app is back to its previous image', []]);
  assert.deepEqual(over({ ...hand, outcome: 'return_failed', return_failure: failure }), ['error', 'The return of app to its previous image failed', ['app']]);
  // Not an error of the update, and still to be told.
  assert.deepEqual(over({ outcome: 'updated', still_failing: [worse] }), ['warning', 'Updated', ['db']]);
  assert.match(text({ outcome: 'updated', still_failing: [worse] }), /db did not work before either.*it stopped with exit code 1/);
});

test('an automatic update that failed is told by its notice only', () => {
  const failed = { ...one, automatic: true, outcome: 'returned', ended_at: ended, failure: { service: 'app', reason: 'its healthcheck fails' } };
  assert.equal(describeUpdate(failed, now), null);
  const said = describeFailure(failed);
  assert.equal(said.title, 'The automatic update failed: the previous image is back');
  assert.match(said.lines.join(' '), /its healthcheck fails.*not tried again automatically, only a newer one/);
  // An image that was not judged is tried again.
  for (const other of [{ failure: { reason: 'Marineris was restarted before the update was over' } }, { outcome: 'download_failed', updated: [] }]) {
    assert.doesNotMatch(describeFailure({ ...failed, ...other }).lines.join(' '), /not tried again/);
  }
  assert.equal(describe({ automatic: true, outcome: 'updated', ended_at: ended }).title, 'Updated');
  assert.ok(describe({ automatic: true, step: 'returning', failure: failed.failure }).steps);
});

test('what is recreated with a service is said', () => {
  assert.equal(sayRecreatedToo({}), '');
  assert.equal(sayRecreatedToo({ followers: ['browser'] }), 'browser is recreated with it, because it shares its network or its processes.');
  assert.match(sayRecreatedToo({ followers: ['a', 'b'] }), /^a and b are recreated with it, because they share/);
});

test('a failure that no service caused is said as it is', () => {
  const said = text({ outcome: 'returned', ended_at: ended, failure: { reason: 'Marineris was restarted before the update was over' } });
  assert.match(said, /Marineris was restarted before the update was over\./);
  assert.doesNotMatch(said, /undefined|did not start properly/);
});

test('a download that could not be undone warns about the next recreation', () => {
  assert.match(text({ outcome: 'download_failed', ended_at: ended, failure: { reason: 'x' }, return_failure: { service: 'app', reason: 'y' } }), /Recreate/);
});

test('a good result is shown for a day, a failure until the next update', () => {
  const old = '2026-12-22T11:00:00Z';
  assert.equal(describe({ outcome: 'updated', ended_at: old }), null);
  assert.equal(describe({ outcome: 'returned', return: true, ended_at: old }), null);
  assert.ok(describe({ outcome: 'returned', ended_at: old }));
  assert.ok(describe({ outcome: 'updated', ended_at: old, still_failing: [{ service: 'db', reason: 'x' }] }));
  assert.equal(describeUpdate(null), null);
});

const container = (health, status = 'Up 2 days', state = 'running') => ({ health, status, state });
const service = (name, extra) => ({ name, containers: [container('none')], update_check: { state: 'up_to_date' }, previous_image: null, ...extra });

test('the services concerned: those with a container that follow a tag', () => {
  const services = [service('app'), service('pinned', { update_check: { state: 'pinned' } }), service('new', { containers: [], update_check: null }),
    service('db', { containers: [container('healthy')] })];
  assert.deepEqual(concerned(services).map((s) => [s.name, s.crashOnly]), [['app', true], ['db', false]]);
  assert.deepEqual(concerned(services, 'db').map((s) => s.name), ['db']);
});

test('no healthcheck is only said of a container that shows it', () => {
  const crashOnly = (...args) => concerned([service('app', { containers: [container(...args)] })])[0].crashOnly;
  // Before Docker 29, the list only tells it in the status.
  assert.equal(crashOnly(undefined, 'Up 2 days'), true);
  assert.equal(crashOnly(undefined, 'Up 2 days (healthy)'), false);
  assert.equal(crashOnly(undefined, 'Up 2 seconds (health: starting)'), false);
  assert.equal(crashOnly('none', 'Exited (0) 2 days ago', 'exited'), false);
});

test('why an update or a return is not offered', () => {
  const summary = { services: [service('app')], pending_changes: false };
  const [app] = summary.services;
  assert.equal(stackUpdateOff(summary), '');
  assert.equal(updateOff(summary, app), '');
  assert.match(stackUpdateOff({ ...summary, pending_changes: true }), /Apply changes/);
  assert.match(stackUpdateOff({ ...summary, update_problem: 'old_compose' }), /compose\.yml/);
  assert.match(updateOff(summary, service('x', { containers: [] })), /deploy/);
  assert.match(updateOff(summary, service('x', { update_check: { state: 'pinned' } })), /pinned/);
  assert.match(stackUpdateOff({ services: [service('x', { update_check: { state: 'pinned' } })] }), /pinned/);
  assert.match(returnOff(summary, app), /No previous image/);
  assert.match(returnOff(summary, service('x', { previous_image: { gone: true } })), /no longer on the server/);
  assert.equal(returnOff(summary, service('x', { previous_image: { gone: false } })), '');
  assert.match(returnOff({ ...summary, pending_changes: true }, service('x', { previous_image: { gone: false } })), /Apply changes/);
});

test('no answer, or one of the proxy in front, may pass; a refusal does not', () => {
  assert.equal(isPassing(new TypeError('Failed to fetch')), true);
  assert.equal(isPassing({ status: 502, code: '' }), true);
  assert.equal(isPassing({ status: 404, code: 'not_found' }), false);
  assert.equal(isPassing({ status: 0, code: 'signed_out_at_portal' }), false);
});

test('what else is recreated with a service is said', () => {
  assert.equal(sayFollowers({ name: 'vpn', followers: [] }), '');
  assert.match(sayFollowers({ name: 'vpn', followers: ['browser'] }), /^Recreating, updating or restarting vpn does the same to browser, which shares its/);
  assert.match(sayFollowers({ name: 'vpn', followers: ['browser', 'debug'] }), /to browser and debug, which share its/);
});
