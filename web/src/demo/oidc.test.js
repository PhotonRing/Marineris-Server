import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { atRoute, callbackError, withClients } from './oidc.js';

// What the server accepts and refuses, and why (internal/validate/oidc_test.go).
const cases = JSON.parse(readFileSync(new URL('../../../internal/validate/testdata/callback_addresses.json', import.meta.url), 'utf8'));

test('the demo refuses the Callback addresses the server refuses, in the same words', () => {
  assert.ok(cases.accepted.length && cases.refused.length);
  for (const text of cases.accepted) assert.equal(callbackError(text), '', text);
  for (const { text, error } of cases.refused) assert.equal(callbackError(text), error, text);
  assert.equal(callbackError('https://' + 'a'.repeat(1024)), 'is longer than 1024 characters');
});

test('the demo tells the Callback addresses at the route as the server does', () => {
  const { at_the_route, elsewhere, ...route } = JSON.parse(readFileSync(new URL('../../../internal/api/testdata/callback_routes.json', import.meta.url), 'utf8'));
  assert.ok(at_the_route.length && elsewhere.length);
  for (const a of at_the_route) assert.ok(atRoute(route, a), a);
  for (const a of elsewhere) assert.ok(!atRoute(route, a), a);
});

test('the Authelia configuration has the enabled clients, as the server writes them', () => {
  const none = 'authentication_backend:\n    file: {}\nlog:\n    level: info\n';
  const immich = { client_id: 'immich', name: 'Immich', enabled: true, auth: 'authelia', allow_list: { groups: [], users: [] }, callback_addresses: ['https://photos.mars.example/auth/login', 'app.immich:///oauth-callback'], public: false, pkce: true, id_token_claims: false, refresh_tokens: false, secret_method: 'client_secret_basic' };
  const one = withClients(none, [immich, { ...immich, client_id: 'off', enabled: false }]);
  assert.equal(one, `authentication_backend:
    file: {}
identity_providers:
    oidc:
        clients:
            - authorization_policy: two_factor
              client_id: immich
              client_name: Immich
              client_secret: ••••redacted••••
              consent_mode: pre-configured
              grant_types:
                - authorization_code
              pkce_challenge_method: S256
              pre_configured_consent_duration: 1y
              public: false
              redirect_uris:
                - https://photos.mars.example/auth/login
                - app.immich:///oauth-callback
              require_pkce: true
              response_types:
                - code
              scopes:
                - openid
                - profile
                - email
                - groups
              token_endpoint_auth_method: client_secret_basic
log:
    level: info
`);
  assert.match(withClients(none, [{ ...immich, client_id: '42', name: '42' }]), /client_id: "42"\n +client_name: "42"\n/);
  // The options.
  const app = withClients(none, [{ ...immich, public: true, secret_method: '', id_token_claims: true, refresh_tokens: true }]);
  for (const part of [
    '    oidc:\n        claims_policies:\n            marineris:\n                id_token:\n                    - name\n                    - preferred_username\n                    - email\n                    - email_verified\n                    - groups\n        clients:\n',
    '              claims_policy: marineris\n              client_id: immich\n              client_name: Immich\n              consent_mode:',
    '                - authorization_code\n                - refresh_token\n              pkce_challenge_method: S256\n',
    '              public: true\n',
    '                - groups\n                - offline_access\n              token_endpoint_auth_method: none\n',
  ]) assert.ok(app.includes(part), part);
  const old = withClients(none, [{ ...immich, pkce: false, secret_method: 'client_secret_post' }]);
  assert.ok(!old.includes('pkce_challenge_method'));
  assert.match(old, /require_pkce: false\n(.*\n)+ +token_endpoint_auth_method: client_secret_post\n/);
  // A Restricted client has a policy of its own; its empty Allow-list refuses every network.
  const family = { ...immich, auth: 'restricted', allow_list: { groups: [{ id: 3, name: 'family' }], users: [{ id: 2, username: 'lea' }] } };
  const two = withClients(none, [family, { ...family, client_id: 'nobody', allow_list: { groups: [], users: [] } }]);
  assert.ok(two.includes(`    oidc:
        authorization_policies:
            client_immich:
                default_policy: deny
                rules:
                    - policy: two_factor
                      subject:
                        - group:family
                        - user:lea
            client_nobody:
                default_policy: deny
                rules:
                    - networks:
                        - 0.0.0.0/0
                        - ::/0
                      policy: deny
        clients:
            - authorization_policy: client_immich
`), two);
  assert.equal(withClients(two, [immich]), one);
  // Replaced, and gone with the last enabled client.
  assert.equal(withClients(one, [immich]), one);
  assert.equal(withClients(one, [{ ...immich, enabled: false }]), none);
});
