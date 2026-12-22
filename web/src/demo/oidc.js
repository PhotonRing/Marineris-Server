import { domainOfHost } from '../lib/clientroute.js';
import { emailShared } from './emails.js';

// The OIDC clients in the static demo: same fields and messages as
// internal/api/oidc_clients.go and internal/validate/oidc.go.
const CLIENT_ID = /^[a-z0-9][a-z0-9._-]{0,62}[a-z0-9]$/;
const NAME = /^[\p{L}\p{N}]([\p{L}\p{N} ._()-]{0,62}[\p{L}\p{N}._()-])?$/u;
const LABEL = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;
const MAX_CALLBACKS = 20;
const SECRET_METHODS = ['client_secret_basic', 'client_secret_post'];

const REFUSED_SCHEMES = [
  'about', 'blob', 'chrome', 'chrome-extension', 'content', 'data', 'file', 'filesystem', 'ftp', 'intent',
  'jar', 'javascript', 'mailto', 'moz-extension', 'resource', 'vbscript', 'view-source', 'ws', 'wss',
];

// Why a Callback address is refused, or ''.
export function callbackError(raw) {
  const whole = 'must be a whole address, like https://app.example.com/callback';
  if (!raw) return 'is required';
  if (new TextEncoder().encode(raw).length > 1024) return 'is longer than 1024 characters';
  if (!/^[A-Za-z0-9:/?[\]@!$&'()*+,;=._~%#-]*$/.test(raw)) return 'has a character that is not allowed in an address (encode it, like %20 for a space)';
  const [, scheme, rest] = raw.match(/^([^:/?#[]+):(.*)$/) || [];
  if (!scheme) return whole;
  if (!/^[a-z][a-z0-9+.-]*$/.test(scheme)) return `must start with a scheme in lowercase, not "${scheme}"`;
  if (REFUSED_SCHEMES.includes(scheme)) return `must not use the scheme "${scheme}": it is not an app's own`;
  if (!rest.startsWith('/')) return whole;
  if (raw.includes('*')) return 'must be an exact address: wildcards (*) are refused';
  if (raw.includes('#')) return 'must not have a fragment (what follows "#")';
  if (/%(?![0-9A-Fa-f]{2})/.test(raw)) return 'has a "%" that is not followed by two hexadecimal digits';
  const authority = rest.match(/^\/\/([^/?]*)/)?.[1] ?? '';
  if (authority.includes('@')) return 'must not contain a username or password';

  // The host and port, as Go reads them.
  const [, ipv6, name = '', port] = authority.match(/^(?:\[([^[\]]*)\]|([^:[\]]*))(?::(\d*))?$/) || [null, null, null];
  const [address = '', zone] = ipv6?.split('%25') ?? [];
  if (name === null || /%/.test(ipv6 === undefined ? name : address) || (ipv6 !== undefined && !URL.canParse(`http://[${address}]/`))) return 'is not a valid address: check its host and port';
  if (scheme !== 'https' && scheme !== 'http') return '';
  if (scheme === 'http' && !(ipv6 === undefined ? ['localhost', '127.0.0.1'].includes(name) : ipv6 === '::1')) return 'must use https: http is accepted for localhost, 127.0.0.1 and [::1] only';
  if (zone !== undefined) return 'has an invalid host';
  if (ipv6 === undefined && (name.length > 253 || !name.toLowerCase().split('.').every((l) => LABEL.test(l)))) return 'has a missing or invalid host';
  if (port !== undefined && !(+port >= 1 && +port <= 65535)) return 'has an invalid port';
  return '';
}

// What YAML would read as something else than text is quoted.
const yaml = (v) => (/^([\d.+-][\d._:+-]*|true|false|yes|no|on|off|y|n|null)$/i.test(v) ? `"${v}"` : v);

const items = (list) => list.map((v) => `                - ${v}\n`).join('');

// The Authelia configuration with these clients instead of its own: like
// oidcDoc in internal/authelia/oidc.go, without a section when none is enabled.
export function withClients(config, clients) {
  const restricted = (c) => c.auth === 'restricted';
  // The policy of a Restricted client; with an empty Allow-list, it refuses every network.
  const policy = (c) => {
    const subjects = [...c.allow_list.groups.map((g) => `group:${g.name}`), ...c.allow_list.users.map((u) => `user:${u.username}`)];
    const rule = subjects.length
      ? ['- policy: two_factor', '  subject:', ...subjects.map((x) => `    - ${x}`)]
      : ['- networks:', '    - 0.0.0.0/0', '    - ::/0', '  policy: deny'];
    return `            client_${c.client_id}:
                default_policy: deny
                rules:
${rule.map((l) => `                    ${l}\n`).join('')}`;
  };
  const one = (c) => `            - authorization_policy: ${restricted(c) ? `client_${c.client_id}` : 'two_factor'}
${c.id_token_claims ? '              claims_policy: marineris\n' : ''}              client_id: ${yaml(c.client_id)}
              client_name: ${yaml(c.name)}
${c.public ? '' : '              client_secret: ••••redacted••••\n'}              consent_mode: pre-configured
              grant_types:
${items(['authorization_code', ...(c.refresh_tokens ? ['refresh_token'] : [])])}${c.pkce ? '              pkce_challenge_method: S256\n' : ''}              pre_configured_consent_duration: 1y
              public: ${c.public}
              redirect_uris:
${items(c.callback_addresses)}              require_pkce: ${c.pkce}
              response_types:
                - code
              scopes:
${items(['openid', 'profile', 'email', 'groups', ...(c.refresh_tokens ? ['offline_access'] : [])])}              token_endpoint_auth_method: ${c.public ? 'none' : c.secret_method}
`;
  const enabled = clients.filter((c) => c.enabled);
  const claims = enabled.some((c) => c.id_token_claims)
    ? `        claims_policies:\n            marineris:\n                id_token:\n${['name', 'preferred_username', 'email', 'email_verified', 'groups'].map((v) => `                    - ${v}\n`).join('')}`
    : '';
  const policies = enabled.filter(restricted).map(policy).join('');
  const section = enabled.length ? `identity_providers:\n    oidc:\n${policies && `        authorization_policies:\n${policies}`}${claims}        clients:\n${enabled.map(one).join('')}` : '';
  return config.replace(/^identity_providers:\n(?: .*\n)+/m, '').replace(/^log:$/m, () => `${section}log:`);
}

const LOCAL = ['localhost', '127.0.0.1', '[::1]'];

// Whether a Callback address is at the address of the route: like atRoute in
// internal/api/oidc_warnings.go.
export function atRoute(route, callback) {
  if (!/^https?:/.test(callback)) return true;
  const u = new URL(callback);
  if (LOCAL.includes(u.hostname)) return true;
  return u.hostname === route.host.toLowerCase() && !u.port && `${u.pathname}/`.startsWith(`${route.path_prefix || ''}/`);
}

// unconfirmed: the answer asking for a step-up, or null after a recent one.
// resolveAccess: that of the routes.
export function oidcClients({ db, ok, fail, notFound, audit, applied, unconfirmed, newID, resolveAccess }) {
  const refuse = (field, why) => fail(400, 'invalid', `${field}: ${why}`, { field });
  const domainOf = (c) => db.domains.find((d) => d.id === c.domain_id);
  const routeOf = (c) => db.routes.find((r) => r.id === c.route_id);
  const presetOf = (id) => db.oidcPresets.find((p) => p.id === id);
  // Like Admits in internal/store/access.go.
  const admits = (c, u) => c.auth !== 'restricted' || c.allow_list.users.some((x) => x.id === u.id) || c.allow_list.groups.some((g) => u.groups.includes(g.name));
  // A User who is disabled or blocked by a Reset link cannot sign in anyway.
  const withoutEmail = (c) => (presetOf(c.preset)?.needs_email
    ? db.users.filter((u) => !u.disabled && !u.reset && (!u.email || emailShared(db.users, u)) && admits(c, u)).map((u) => u.username).sort()
    : []);
  const warnings = (c) => {
    const r = routeOf(c);
    const elsewhere = r ? c.callback_addresses.filter((a) => !atRoute(r, a)) : [];
    return [
      ...(domainOf(c) ? [] : [{ code: 'no_domain', values: [] }]),
      ...(c.auth === 'restricted' && !c.allow_list.groups.length && !c.allow_list.users.length ? [{ code: 'empty_allow_list', values: [] }] : []),
      ...(elsewhere.length ? [{ code: 'address_mismatch', values: elsewhere }] : []),
      ...(r && r.auth !== 'none' ? [{ code: 'route_access', values: [] }] : []),
      ...(withoutEmail(c).length ? [{ code: 'no_email', values: withoutEmail(c) }] : []),
    ];
  };
  const view = ({ route_id, ...c }) => {
    const d = domainOf(c);
    const r = routeOf({ route_id });
    return { ...c, route: r ? { id: r.id, name: r.name } : null, warnings: warnings({ ...c, route_id }), domain: d?.name || '', issuer: d ? `https://${db.settings.auth_subdomain}.${d.name}` : '' };
  };
  const find = (p, fn) => {
    const c = db.oidcClients.find((x) => x.id === +p.id);
    return c ? fn(c) : notFound();
  };

  // Every change to db.oidcClients goes through here.
  const change = (clients, reason) => {
    db.oidcClients = clients;
    db.configs.authelia = withClients(db.configs.authelia, clients);
    applied(reason, ['authelia']);
  };
  const allowListsChanged = () => (db.configs.authelia = withClients(db.configs.authelia, db.oidcClients));
  allowListsChanged();

  // What the creation and the general update both set: like applyTo in
  // internal/api/oidc_clients.go. The refusal, or null.
  const applyFields = (c, b) => {
    const name = (b.name || '').trim();
    if (!NAME.test(name)) return refuse('name', "must be 1-64 characters: letters, digits, spaces, '.', '_', '(', ')' or '-', starting with a letter or digit");
    // A new client takes the domain of its route, unless one is chosen.
    const route = !c.id && routeOf(b);
    const domain_id = b.domain_id ?? (route ? domainOfHost(route.host, db.domains)?.id : null) ?? null;
    if ((domain_id !== null || c.domain_id !== null) && !domainOf({ domain_id })) return refuse('domain_id', 'choose one of your domains');
    if (!c.id || b.auth || b.allow_list) {
      if (!['authelia', 'restricted'].includes(b.auth)) return refuse('auth', 'must be authelia (any User) or restricted');
      const { err, allow } = resolveAccess('client', b);
      if (err) return err;
      Object.assign(c, { auth: b.auth, allow_list: allow });
    }
    if (b.route_id !== undefined) {
      if (b.route_id !== null && !routeOf(b)) return refuse('route_id', 'no such route');
      const other = b.route_id !== null && db.oidcClients.find((o) => o.route_id === b.route_id && o.id !== c.id);
      if (other) return refuse('route_id', `this route already has a client: ${other.name}`);
      c.route_id = b.route_id;
    }
    // An option left out stays as it is; a Public client has no secret to send
    // and always uses PKCE.
    if (!c.public && !SECRET_METHODS.includes(b.secret_method ?? c.secret_method)) return refuse('secret_method', `must be ${SECRET_METHODS.join(' or ')}`);
    for (const option of ['id_token_claims', 'refresh_tokens', ...(c.public ? [] : ['pkce', 'secret_method'])]) c[option] = b[option] ?? c[option];
    Object.assign(c, { name, domain_id });
    return null;
  };
  const applyCallbacks = (c, b) => {
    const callbacks = [...new Set((b.callback_addresses || []).map((a) => a.trim()))];
    for (const a of callbacks) if (callbackError(a)) return refuse('callback_addresses', `${JSON.stringify(a)} ${callbackError(a)}`);
    if (!callbacks.length) return refuse('callback_addresses', 'at least one is required');
    if (callbacks.length > MAX_CALLBACKS) return refuse('callback_addresses', `at most ${MAX_CALLBACKS} are accepted`);
    c.callback_addresses = callbacks;
    return null;
  };
  // 256 random bits, as on a real server, and only in the answer that made them.
  const newSecret = () => btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(32)))).replaceAll('+', '-').replaceAll('/', '_').replace('=', '');

  // Like clientAccessText.
  const accessText = (c) => {
    if (c.auth !== 'restricted') return 'any User';
    const names = [...c.allow_list.groups.map((g) => `Group ${g.name}`), ...c.allow_list.users.map((u) => `User ${u.username}`)];
    return `Restricted to ${names.join(', ') || 'no one'}`;
  };

  const defaultOptions = (isPublic) => ({ pkce: true, id_token_claims: false, refresh_tokens: false, secret_method: isPublic ? '' : SECRET_METHODS[0] });
  const onOff = (on) => (on ? 'on' : 'off');
  const optionValues = (c) => ({
    PKCE: onOff(c.pkce),
    'claims in the ID token': onOff(c.id_token_claims),
    'refresh tokens': onOff(c.refresh_tokens),
    'secret sent with': c.secret_method,
  });
  // The values of a client that can change, as the audit log names them.
  const values = (c) => ({
    name: c.name,
    domain: domainOf(c)?.name || 'none',
    route: routeOf(c)?.name || 'none',
    access: accessText(c),
    'Callback addresses': c.callback_addresses.join(', '),
    state: onOff(c.enabled),
    ...optionValues(c),
  });
  // Like changeOIDCClient: edit changes a copy, or returns a refusal.
  const edited = (action, done, edit, secret) => (p, b) => find(p, (old) => {
    const c = { ...old };
    const refusal = edit(c, b || {});
    if (refusal) return refusal;
    const [before, after] = [values(old), values(c)];
    const details = Object.keys(before).filter((k) => before[k] !== after[k]).map((k) => `${k}: ${before[k]} → ${after[k]}`);
    if (details.length || secret) {
      c.updated_at = new Date().toISOString();
      change(db.oidcClients.map((x) => (x === old ? c : x)), `OIDC client ${old.name} ${done}`);
      audit(`oidc_client.${action}`, old.name, [`client ID ${c.client_id}`, ...details].join('; '));
    }
    return ok(secret ? { ...view(c), client_secret: newSecret() } : view(c));
  });
  const setEnabled = (on) => (c) => {
    c.enabled = on;
    return null;
  };
  const replaceSecret = edited('secret', 'has a new secret', () => null, true);
  const confirmed = (handler) => (p, b) => unconfirmed() || handler(p, b);

  const routes = [
    ['GET', '/api/oidc-presets', () => ok(db.oidcPresets)],
    ['GET', '/api/oidc-clients', () => ok(db.oidcClients.map(view).sort((a, b) => a.name.localeCompare(b.name)))],
    ['GET', '/api/oidc-clients/{id}', (p) => find(p, (c) => ok(view(c)))],
    ['POST', '/api/oidc-clients', (p, b) => {
      const stepUp = unconfirmed();
      if (stepUp) return stepUp;
      const clientID = (b.client_id || '').trim();
      const now = new Date().toISOString();
      // Like applyPreset in internal/api/oidc_presets.go.
      const preset = presetOf(b.preset);
      if (b.preset && !preset) return refuse('preset', 'no such preset');
      if (preset && b.public) return refuse('preset', `${preset.name} keeps a secret, so it cannot be a Public client`);
      const options = defaultOptions(b.public);
      if (preset) for (const option of Object.keys(options)) options[option] = preset[option];
      const c = { id: 0, client_id: clientID, public: !!b.public, preset: preset?.id ?? '', ...options, enabled: true, created_at: now, updated_at: now };
      const refusal = applyFields(c, b);
      if (refusal) return refusal;
      if (!CLIENT_ID.test(clientID)) return refuse('client_id', "must be 2-64 characters: lowercase letters, digits, '.', '_' or '-', starting and ending with a letter or digit");
      const badCallbacks = applyCallbacks(c, b);
      if (badCallbacks) return badCallbacks;
      if (db.oidcClients.some((o) => o.client_id === clientID)) return refuse('client_id', 'another client already has this ID');
      c.id = newID();
      change([...db.oidcClients, c], `OIDC client ${c.name} added`);
      const usual = optionValues(defaultOptions(c.public));
      audit('oidc_client.create', c.name, [
        `client ID ${clientID}`, ...(c.public ? ['Public client'] : []), ...(c.preset ? [`preset ${c.preset}`] : []), `domain ${domainOf(c).name}`, ...(routeOf(c) ? [`route ${routeOf(c).name}`] : []), `Callback addresses: ${c.callback_addresses.join(', ')}`, `access: ${accessText(c)}`,
        ...Object.entries(optionValues(c)).filter(([k, v]) => v !== usual[k]).map(([k, v]) => `${k}: ${v}`),
      ].join('; '));
      return ok(c.public ? view(c) : { ...view(c), client_secret: newSecret() });
    }],
    ['PUT', '/api/oidc-clients/{id}', edited('update', 'changed', applyFields)],
    ['PUT', '/api/oidc-clients/{id}/callback-addresses', confirmed(edited('callbacks', 'has other Callback addresses', applyCallbacks))],
    ['POST', '/api/oidc-clients/{id}/secret', confirmed((p, b) => find(p, (c) => (c.public ? fail(409, 'public_client', 'a Public client has no secret') : replaceSecret(p, b))))],
    ['POST', '/api/oidc-clients/{id}/enable', edited('enable', 'turned on', setEnabled(true))],
    ['POST', '/api/oidc-clients/{id}/disable', edited('disable', 'turned off', setEnabled(false))],
    ['DELETE', '/api/oidc-clients/{id}', (p) => unconfirmed() || find(p, (c) => {
      change(db.oidcClients.filter((x) => x !== c), `OIDC client ${c.name} deleted`);
      audit('oidc_client.delete', c.name, `client ID ${c.client_id}`);
      return ok({ ok: true });
    })],
  ];
  // allowListsChanged: call it when a User or a Group is renamed or deleted.
  return { routes, allowListsChanged };
}
