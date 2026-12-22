// The demo refuses what the server refuses, in the same words: the Go tests
// record their refusals (go test ./internal/... -update-golden).
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { mergeCaddy, SAMPLE } from './override-caddy.js';
import { mergeAuthelia, noteAuthelia } from './override.js';

const read = (path) => readFileSync(new URL(path, import.meta.url), 'utf8');
const refusals = (path) => JSON.parse(read(`../../../internal/${path}`));
const configs = JSON.parse(read('./configs.json'));

function refusalOf(merge) {
  try {
    merge();
  } catch (err) {
    if (typeof err.why !== 'string') throw err;
    return err.key ? `${err.key}: ${err.why}` : err.why;
  }
  return 'accepted';
}

const route = (name, host, target, more) => ({ name, host, path_prefix: '', target, auth: 'none', enabled: true, ...more });
const sample = {
  settings: { ui_host: 'mars.example', auth_subdomain: 'auth', crowdsec_enabled: true },
  domains: [{ name: 'mars.example', wildcard: true, dns_profile_id: 1 }, { name: 'valles.example', wildcard: false }],
  routes: [route('nas', 'nas.mars.example', { url: 'http://192.168.1.20:5000' })],
  sampleRoutes: [],
  configs,
};
// The routes of caddyEnv in internal/api/caddy_override_test.go.
const tested = {
  ...sample,
  settings: { ui_host: 'marineris.example.com', auth_subdomain: 'auth', crowdsec_enabled: false },
  domains: [{ name: 'example.com', wildcard: false }],
  routes: [route('app', 'app.example.com', { container: 'web', port: 80 }), route('docs', 'docs.example.com', { folder: 'docs' }), route('off', 'off.example.com', { folder: 'off' }, { enabled: false })],
};

test('the Caddy Override: every refusal of the server, in its words', () => {
  const all = refusals('api/testdata/caddy-override-refusals.golden.json');
  assert.ok(all.length > 100);
  for (const { text, error } of all) {
    const got = refusalOf(() => mergeCaddy(tested, text));
    // Go's JSON reader has its own words.
    const same = error.startsWith('not valid JSON') ? got.startsWith('not valid JSON') : got === error;
    assert.ok(same, `${text}\n  server: ${error}\n  demo:   ${got}`);
  }
});

test('the page of a banned visitor is on every server while CrowdSec is on, and nowhere while it is off', () => {
  const site = (listen) => ({ action: 'add_server', anchor: 'app:http', payload: { listen: [listen], routes: [{ match: [{ host: ['a.olympus.example'] }], handle: [{ handler: 'static_response' }] }] } });
  const text = JSON.stringify([site(':8443')]);
  const { edge, 'override-8443': added } = JSON.parse(mergeCaddy(sample, text)).apps.http.servers;
  assert.match(JSON.stringify(edge.errors), /You are temporarily blocked/);
  assert.deepEqual(added.errors, edge.errors);
  const off = mergeCaddy({ ...sample, settings: { ...sample.settings, crowdsec_enabled: false } }, text);
  assert.doesNotMatch(off, /crowdsec|"errors"/);
});

test('the Authelia Override: every refusal of the server, in its words when the demo reads the text', () => {
  const all = refusals('authelia/testdata/override-refusals.golden.json');
  let same = 0;
  for (const { text, error } of all) {
    const got = refusalOf(() => mergeAuthelia(configs.authelia, text));
    if (got.startsWith('the demo only reads')) continue;
    assert.equal(got, error, text);
    same++;
  }
  assert.ok(same > 25, `${same} texts compared`);
});

test('ordinary Overrides are accepted', () => {
  const op = (action, anchor, payload) => JSON.stringify([{ action, anchor, payload }]);
  const handlers = (...h) => op('add_handlers', 'site:nas.mars.example', h);
  for (const text of [
    SAMPLE,
    handlers({ handler: 'reverse_proxy', upstreams: [{ dial: 'api:3000' }, { dial: '[fd00::1]:80' }], flush_interval: -1, transport: { protocol: 'http', tls: { server_name: 'api.lan' } } }),
    handlers({ handler: 'subroute', routes: [{ match: [{ client_ip: { ranges: ['10.0.0.0/8', 'fd00::/8', '192.168.1.4'] }, method: ['GET'], path_regexp: { name: 'old', pattern: '(?i)^/a{2,3}(?P<id>x)' } }], handle: [{ handler: 'error', status_code: '404' }] }] }),
    handlers({ handler: 'static_response', body: '{http.request.host} {"json": 1}' }, { handler: 'file_server', root: '/srv/static/docs' }),
    op('add_server', 'app:http', { listen: [':8443'], routes: [{ match: [{ host: ['a.olympus.example'] }], handle: [{ handler: 'static_response' }] }] }),
    op('merge', 'app:tls', { automation: { policies: [{ subjects: ['a.olympus.example', '*.olympus.example'], issuers: [{ module: 'internal', ca: 'home' }] }] } }),
    op('merge', 'app:pki', { certificate_authorities: { home: { name: "Théo's home" } } }),
  ]) assert.equal(refusalOf(() => mergeCaddy(sample, text)), 'accepted', text);
  for (const text of ['totp:\n  issuer: Mars server\n  skew: 2', '# a note\ntheme: "light" # bright', 'webauthn:\n    selection_criteria:\n        user_verification: required\nlog:\n    level: warn', 'definitions:\n  user_attributes:\n    a:\n      expression: x']) {
    assert.equal(refusalOf(() => mergeAuthelia(configs.authelia, text)), 'accepted', text);
  }
});

test('the oidc part of the Authelia Override applies only while a client is enabled', () => {
  const without = 'theme: dark\n';
  const withClient = 'identity_providers:\n    oidc:\n        clients:\n            - client_id: cloud\ntheme: dark\n';
  const text = 'identity_providers:\n  oidc:\n    enable_pkce_plain_challenge: false\n    lifespans:\n      access_token: 2h';
  assert.equal(mergeAuthelia(without, text), without);
  assert.match(noteAuthelia(without, text), /left out while no OIDC client is enabled/);
  const merged = mergeAuthelia(withClient, text);
  assert.match(merged, /\n {8}lifespans:\n {12}access_token: 2h\n/);
  assert.match(merged, /- client_id: cloud\n/);
  assert.equal(noteAuthelia(withClient, text), '');
  for (const generated of [without, withClient]) {
    assert.equal(mergeAuthelia(generated, 'identity_providers:\n  oidc:'), generated);
    assert.equal(noteAuthelia(generated, 'theme: light'), '');
  }
});

test('a duration in the Caddy Override is read as the server reads it', () => {
  const why = 'must be a duration such as "30s", "5m" or "24h"';
  const answer = (d) => refusalOf(() => mergeCaddy(sample, JSON.stringify([{
    action: 'add_handlers', anchor: 'site:nas.mars.example',
    payload: [{ handler: 'reverse_proxy', upstreams: [{ dial: 'api:3000' }], stream_timeout: d }],
  }])));
  for (const d of ['30s', '5m', '24h', '1h30m', '1m1ms1s', '+5m', '1.5h', '1.h', '.5s', '1h.5m', '007s', '0h1s', '1ns', '1us', '1\u00b5s', '1\u03bcs', '1ms']) {
    assert.equal(answer(d), 'accepted', d);
  }
  for (const d of ['', '+', '5', '0', '0s', '0h0m', 's', '.s', '1h.m', '-5m', '++5m', '1h+5m', '1h5', '1.2.3s', '1..5s', '1mss', '1hs', '1d', '1H', '1 h', ' 1h', '1h ', '1h\n', '1,5h', '1e3s', '00h'.repeat(5000) + '1']) {
    assert.ok(answer(d).endsWith(why), JSON.stringify(d.slice(0, 20)));
  }
});
