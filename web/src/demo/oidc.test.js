import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { callbackError, withClients } from './oidc.js';

// What the server accepts and refuses, and why (internal/validate/oidc_test.go).
const cases = JSON.parse(readFileSync(new URL('../../../internal/validate/testdata/callback_addresses.json', import.meta.url), 'utf8'));

test('the demo refuses the Callback addresses the server refuses, in the same words', () => {
  assert.ok(cases.accepted.length && cases.refused.length);
  for (const text of cases.accepted) assert.equal(callbackError(text), '', text);
  for (const { text, error } of cases.refused) assert.equal(callbackError(text), error, text);
  assert.equal(callbackError('https://' + 'a'.repeat(1024)), 'is longer than 1024 characters');
});

test('the Authelia configuration has the enabled clients, as the server writes them', () => {
  const none = 'authentication_backend:\n    file: {}\nlog:\n    level: info\n';
  const immich = { client_id: 'immich', name: 'Immich', enabled: true, callback_addresses: ['https://photos.mars.example/auth/login', 'app.immich:///oauth-callback'] };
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
  // Replaced, and gone with the last enabled client.
  assert.equal(withClients(one, [immich]), one);
  assert.equal(withClients(one, [{ ...immich, enabled: false }]), none);
});
