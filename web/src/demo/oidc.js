// The OIDC clients in the static demo: same fields and messages as
// internal/api/oidc_clients.go and internal/validate/oidc.go.
const CLIENT_ID = /^[a-z0-9][a-z0-9._-]{0,62}[a-z0-9]$/;
const NAME = /^[\p{L}\p{N}]([\p{L}\p{N} ._()-]{0,62}[\p{L}\p{N}._()-])?$/u;
const LABEL = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;
const MAX_CALLBACKS = 20;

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
              client_id: ${yaml(c.client_id)}
              client_name: ${yaml(c.name)}
              client_secret: ••••redacted••••
              consent_mode: pre-configured
              grant_types:
                - authorization_code
              pkce_challenge_method: S256
              pre_configured_consent_duration: 1y
              public: false
              redirect_uris:
${c.callback_addresses.map((a) => `                - ${a}\n`).join('')}              require_pkce: true
              response_types:
                - code
              scopes:
                - openid
                - profile
                - email
                - groups
              token_endpoint_auth_method: client_secret_basic
`;
  const enabled = clients.filter((c) => c.enabled);
  const policies = enabled.filter(restricted).map(policy).join('');
  const section = enabled.length ? `identity_providers:\n    oidc:\n${policies && `        authorization_policies:\n${policies}`}        clients:\n${enabled.map(one).join('')}` : '';
  return config.replace(/^identity_providers:\n(?: .*\n)+/m, '').replace(/^log:$/m, () => `${section}log:`);
}

// unconfirmed: the answer asking for a step-up, or null after a recent one.
// resolveAccess, accessText: those of the routes.
export function oidcClients({ db, ok, fail, notFound, audit, applied, unconfirmed, newID, resolveAccess, accessText }) {
  const refuse = (field, why) => fail(400, 'invalid', `${field}: ${why}`, { field });
  const domainOf = (c) => db.domains.find((d) => d.id === c.domain_id);
  const view = (c) => {
    const d = domainOf(c);
    return { ...c, domain: d?.name || '', issuer: d ? `https://${db.settings.auth_subdomain}.${d.name}` : '' };
  };
  const find = (p, fn) => {
    const c = db.oidcClients.find((x) => x.id === +p.id);
    return c ? fn(c) : notFound();
  };

  // Who may sign in, like clientAccess in internal/api/oidc_clients.go.
  const access = (b) => (['authelia', 'restricted'].includes(b.auth) ? resolveAccess('client', b) : { err: refuse('auth', 'must be authelia (any User) or restricted') });
  const accessOf = (c) => (c.auth === 'authelia' ? 'any User' : accessText(c));

  // Every change to db.oidcClients goes through here.
  const change = (clients, reason) => {
    db.oidcClients = clients;
    db.configs.authelia = withClients(db.configs.authelia, clients);
    applied(reason, ['authelia']);
  };
  const allowListsChanged = () => (db.configs.authelia = withClients(db.configs.authelia, db.oidcClients));
  allowListsChanged();

  const routes = [
    ['GET', '/api/oidc-clients', () => ok(db.oidcClients.map(view).sort((a, b) => a.name.localeCompare(b.name)))],
    ['GET', '/api/oidc-clients/{id}', (p) => find(p, (c) => ok(view(c)))],
    ['POST', '/api/oidc-clients', (p, b) => {
      const stepUp = unconfirmed();
      if (stepUp) return stepUp;
      const name = (b.name || '').trim();
      const clientID = (b.client_id || '').trim();
      if (!NAME.test(name)) return refuse('name', "must be 1-64 characters: letters, digits, spaces, '.', '_', '(', ')' or '-', starting with a letter or digit");
      if (!CLIENT_ID.test(clientID)) return refuse('client_id', "must be 2-64 characters: lowercase letters, digits, '.', '_' or '-', starting and ending with a letter or digit");
      const callbacks = [...new Set((b.callback_addresses || []).map((a) => a.trim()))];
      for (const a of callbacks) if (callbackError(a)) return refuse('callback_addresses', `${JSON.stringify(a)} ${callbackError(a)}`);
      if (!callbacks.length) return refuse('callback_addresses', 'at least one is required');
      if (callbacks.length > MAX_CALLBACKS) return refuse('callback_addresses', `at most ${MAX_CALLBACKS} are accepted`);
      const c = { id: newID(), client_id: clientID, name, callback_addresses: callbacks, domain_id: b.domain_id, auth: b.auth, enabled: true, created_at: new Date().toISOString() };
      c.updated_at = c.created_at;
      if (!domainOf(c)) return refuse('domain_id', 'choose one of your domains');
      const { err, allow } = access(b);
      if (err) return err;
      c.allow_list = allow;
      if (db.oidcClients.some((o) => o.client_id === clientID)) return refuse('client_id', 'another client already has this ID');
      change([...db.oidcClients, c], `OIDC client ${name} added`);
      audit('oidc_client.create', name, `client ID ${clientID}; domain ${domainOf(c).name}; Callback addresses: ${callbacks.join(', ')}; access: ${accessOf(c)}`);
      // 256 random bits, as on a real server, and only in this answer.
      const secret = btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(32)))).replaceAll('+', '-').replaceAll('/', '_').replace('=', '');
      return ok({ ...view(c), client_secret: secret });
    }],
    ['PUT', '/api/oidc-clients/{id}', (p, b) => find(p, (c) => {
      const { err, allow } = access(b);
      if (err) return err;
      const next = { ...c, auth: b.auth, allow_list: allow, updated_at: new Date().toISOString() };
      if (next.auth === c.auth && JSON.stringify(allow) === JSON.stringify(c.allow_list)) return ok(view(c));
      change(db.oidcClients.map((x) => (x === c ? next : x)), `access of the OIDC client ${c.name} changed`);
      audit('oidc_client.access', c.name, `from ${accessOf(c)} to ${accessOf(next)}`);
      return ok(view(next));
    })],
    ['DELETE', '/api/oidc-clients/{id}', (p) => unconfirmed() || find(p, (c) => {
      change(db.oidcClients.filter((x) => x !== c), `OIDC client ${c.name} deleted`);
      audit('oidc_client.delete', c.name, `client ID ${c.client_id}`);
      return ok({ ok: true });
    })],
  ];
  // allowListsChanged: call it when a User or a Group is renamed or deleted.
  return { routes, allowListsChanged };
}
