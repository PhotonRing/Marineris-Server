import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { atRoute, callbackError, oidcClients, withClients } from './oidc.js';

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

// The demo's API of the OIDC clients on this data, after a step-up.
function api(data) {
  const db = { settings: { auth_subdomain: 'auth' }, domains: [], routes: [], users: [], oidcPresets: [], oidcClients: [], configs: { authelia: 'log:\n' }, ...data };
  const fail = (status, code, error, details) => ({ ok: false, status, data: { code, error, details } });
  const { routes } = oidcClients({
    db, fail, ok: (answer) => ({ ok: true, data: answer }), notFound: () => fail(404), audit: () => {}, applied: () => {}, unconfirmed: () => null, newID: () => 9,
    resolveAccess: () => ({ allow: { groups: [], users: [] } }), admits: () => true,
  });
  return (method, path, body) => routes.find(([m, p]) => m === method && p === path)[2]({ id: 1 }, body);
}
const allow = (groups = [], usernames = []) => ({ groups: groups.map((name) => ({ name })), users: usernames.map(([id, username]) => ({ id, username })) });
const saved = { id: 1, client_id: 'app', name: 'App', domain_id: 1, route_id: null, auth: 'authelia', allow_list: allow(), callback_addresses: ['https://app.mars.example/'], preset: '', enabled: true };
const warningsOf = (data) => api(data)('GET', '/api/oidc-clients').data.map((c) => c.warnings);

test('a client that admits nobody, or has no domain, is flagged', () => {
  const domains = [{ id: 1, name: 'mars.example' }];
  const flagged = (change) => warningsOf({ domains, oidcClients: [{ ...saved, ...change }] })[0];
  assert.deepEqual(flagged({}), []);
  assert.deepEqual(flagged({ auth: 'restricted', allow_list: allow(['family']) }), []);
  assert.deepEqual(flagged({ auth: 'restricted', allow_list: allow([], [[2, 'lea']]) }), []);
  assert.deepEqual(flagged({ auth: 'restricted' }), [{ code: 'empty_allow_list', values: [] }]);
  assert.deepEqual(flagged({ domain_id: null }), [{ code: 'no_domain', values: [] }]);
});

test('a new client without a domain takes the one of its route', () => {
  const domains = [{ id: 1, name: 'mars.example' }, { id: 2, name: 'lab.mars.example' }];
  const routes = [{ id: 5, name: 'app', host: 'app.lab.mars.example', auth: 'none' }];
  const create = (change) => api({ domains, routes })('POST', '/api/oidc-clients', { name: 'App', client_id: 'app', auth: 'authelia', callback_addresses: saved.callback_addresses, ...change });
  assert.equal(create({ route_id: 5 }).data.domain, 'lab.mars.example');
  assert.equal(create({ route_id: 5, domain_id: 1 }).data.domain, 'mars.example');
  // Neither: it is asked for.
  assert.equal(create({}).data.details.field, 'domain_id');
  // A client whose domain was removed stays without one until it is chosen.
  const without = api({ domains, routes, oidcClients: [{ ...saved, domain_id: null }] });
  assert.equal(without('PUT', '/api/oidc-clients/{id}', { name: 'App', route_id: 5, secret_method: 'client_secret_basic' }).data.domain, '');
});

test('the Users flagged for want of an e-mail are those who could sign in', () => {
  const user = (id, username, change) => ({ id, username, email: '', groups: [], ...change });
  const users = [
    user(1, 'zoe'), user(2, 'lea'), user(3, 'has-one', { email: 'one@mars.example' }),
    user(4, 'off', { disabled: true }), user(5, 'blocked', { reset: { resets: 'password' } }),
  ];
  const immich = { ...saved, preset: 'immich' };
  const data = { domains: [{ id: 1, name: 'mars.example' }], users, oidcPresets: [{ id: 'immich', needs_email: true }] };
  assert.deepEqual(warningsOf({ ...data, oidcClients: [immich] }), [[{ code: 'no_email', values: ['lea', 'zoe'] }]]);
  assert.deepEqual(warningsOf({ ...data, users: users.slice(2), oidcClients: [immich] }), [[]]);
});
