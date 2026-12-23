import test from 'node:test';
import assert from 'node:assert/strict';
import { hubForm, hubVisibility, routeSummary } from './hubvisibility.js';

test('the sentence sums up who can open the app and who sees it on the Hub', () => {
  const table = {
    none: {
      hidden: 'Anyone with the address can open this app. Nobody sees it on the Hub.',
      users: 'Anyone with the address can open this app. Only signed-in Users see it on the Hub.',
      everyone: 'Anyone with the address can open this app. Everyone sees it on the Hub, even without signing in.',
    },
    authelia: {
      hidden: 'Any User can open this app after signing in. Nobody sees it on the Hub.',
      users: 'Any User can open this app after signing in, and sees it on the Hub.',
    },
    restricted: {
      hidden: 'Only the people you chose can open this app, after signing in. Nobody sees it on the Hub.',
      users: 'Only the people you chose can open this app, after signing in. Only they see it on the Hub.',
    },
  };
  for (const [auth, row] of Object.entries(table)) {
    for (const [visibility, sentence] of Object.entries(row)) {
      assert.equal(routeSummary({ auth, visibility, enabled: true }, true), sentence);
      assert.equal(
        routeSummary({ auth, visibility, enabled: true }, false),
        visibility === 'everyone' ? 'Anyone with the address can open this app. Only signed-in Users see it on the Hub until you open it in the Settings.' : sentence,
      );
      for (const open of [true, false]) {
        assert.equal(routeSummary({ auth, visibility, enabled: false }, open), 'This route is off: nobody can open the app or see it on the Hub.');
      }
    }
  }
});

test('the boxes of the form give the Hub visibility, and everyone only for a Public route', () => {
  assert.equal(hubVisibility({ auth: 'none', hub_shown: true, hub_everyone: true }), 'everyone');
  assert.equal(hubVisibility({ auth: 'none', hub_shown: true, hub_everyone: false }), 'users');
  assert.equal(hubVisibility({ auth: 'none', hub_shown: false, hub_everyone: true }), 'hidden');
  assert.equal(hubVisibility({ auth: 'authelia', hub_shown: true, hub_everyone: true }), 'users');
  assert.equal(hubVisibility({ auth: 'restricted', hub_shown: true, hub_everyone: true }), 'users');
});

test('the form opens with the boxes of the route, and a new route is shown to Users', () => {
  assert.deepEqual(hubForm(), { hub_shown: true, hub_everyone: false });
  assert.deepEqual(hubForm('hidden'), { hub_shown: false, hub_everyone: false });
  assert.deepEqual(hubForm('users'), { hub_shown: true, hub_everyone: false });
  assert.deepEqual(hubForm('everyone'), { hub_shown: true, hub_everyone: true });
});
