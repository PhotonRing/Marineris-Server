// What the Caddy Override of the static demo may contain: a copy of
// internal/caddy/override_schema.go and of its validators, with the same
// messages. overrides.test.js compares both on the refusals the Go tests
// record.
const refuse = (at, why) => {
  throw { at, why };
};
const join = (at, k) => (at ? `${at}.${k}` : k);
const isObject = (v) => typeof v === 'object' && v !== null && !Array.isArray(v);

// --- The text

const PLACEHOLDERS = ['http.request.', 'http.regexp.', 'http.error.', 'http.auth.user.', 'http.reverse_proxy.', 'time.now'];

function checkPlaceholders(at, s) {
  for (const [, name] of s.matchAll(/\{(?=([^}]*))/g)) {
    if (/^[A-Za-z]/.test(name) && !PLACEHOLDERS.some((p) => name.startsWith(p))) {
      refuse(at, `the placeholder {${name}} is refused (allowed: {${PLACEHOLDERS.join('*}, {')}*}); for a plain brace, write a space after it`);
    }
  }
}

// JSON.parse would keep the last of two equal keys, and says nothing of where
// a value is.
export function decode(text) {
  const invalid = (what) => refuse('', `not valid JSON: ${what}`);
  const tokens = text.match(/"(?:[^"\\]|\\.)*"|[[\]{},:]|[^\s[\]{},:"]+|"/g) || [];
  if (!tokens.length) refuse('', 'the Override is empty: delete it instead');
  let i = 0;
  const literal = (token) => {
    try {
      return JSON.parse(token);
    } catch {
      return invalid(token === undefined ? 'cut short' : `unexpected ${token}`);
    }
  };
  // Reads the items of a list or object up to its closing bracket.
  const items = (close, read) => {
    if (tokens[i] === close) return i++;
    for (;;) {
      read();
      const next = tokens[i++];
      if (next === close) return i;
      if (next !== ',') invalid(next === undefined ? 'cut short' : `unexpected ${next}`);
    }
  };
  const value = (at, level) => {
    if (level > 24) refuse(at, 'is nested too deeply');
    const token = tokens[i++];
    if (token === '[') {
      const list = [];
      items(']', () => list.push(value(`${at}[${list.length}]`, level + 1)));
      return list;
    }
    if (token === '{') {
      const m = Object.create(null);
      items('}', () => {
        const k = literal(tokens[i++]);
        if (typeof k !== 'string') invalid('a name must be a text');
        if (tokens[i++] !== ':') invalid(`no value for ${k}`);
        if (k in m) refuse(join(at, k), 'is given twice');
        if (k === '@id') refuse(join(at, k), 'anchors are set by Marineris only');
        if (/[{}]/.test(k)) refuse(join(at, k), 'a name must not contain a placeholder');
        m[k] = value(join(at, k), level + 1);
      });
      return m;
    }
    const v = literal(token);
    if (typeof v === 'string') checkPlaceholders(at, v);
    return v;
  };
  const v = value('', 0);
  if (i < tokens.length) refuse('', 'the Override must be a single JSON list');
  return v;
}

// --- Validators (internal/validate): each returns what is wrong, or ''

const LABEL = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;
const matches = (re, why) => (s) => (re.test(s) ? '' : why);

// The canonical form of an IP address, or ''.
function ip(s) {
  if (/^((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(?!$)|$)){4}$/.test(s)) return s;
  if (!s.includes(':') || !/^[0-9a-fA-F:.]+$/.test(s)) return '';
  try {
    const host = new URL(`http://[${s}]`).hostname.slice(1, -1);
    const v4 = host.match(/^::ffff:([0-9a-f]+):([0-9a-f]+)$/);
    return v4 ? v4.slice(1).flatMap((h) => [parseInt(h, 16) >> 8, parseInt(h, 16) & 255]).join('.') : host;
  } catch {
    return '';
  }
}

export function hostname(h) {
  if (!h) return 'is required';
  if (h.length > 253) return 'is longer than 253 characters';
  if (h !== h.toLowerCase()) return 'must be lowercase';
  if (ip(h)) return 'must be a hostname, not an IP address';
  const labels = h.split('.');
  if (labels.length < 2) return 'must be a fully-qualified name (e.g. app.example.com)';
  const bad = labels.find((l) => !LABEL.test(l));
  if (bad !== undefined) return `label ${JSON.stringify(bad)} is not valid`;
  return /^\d+$/.test(labels.at(-1)) ? 'top-level label must not be numeric' : '';
}

const upstreamHostname = (h) => (h && h.length <= 253 && h.split('.').every((l) => LABEL.test(l)) ? '' : 'has an invalid host');

function ipRange(s) {
  const [address, bits, more] = s.split('/');
  const good = ip(address) && more === undefined && (bits === undefined || (/^(0|[1-9]\d{0,2})$/.test(bits) && +bits <= (address.includes(':') ? 128 : 32)));
  return good ? '' : 'must be an IP address or a range such as "192.168.0.0/16"';
}

export const accountName = matches(/^[\p{L}\p{N}._@+=%/\\~#!-]([\p{L}\p{M}\p{N} ._@+=%/\\~#!-]{0,254}[\p{L}\p{M}\p{N}._@+=%/\\~#!-])?$/u, 'must be 1-256 characters: letters, digits, spaces inside, or any of . _ @ + - = % / \\ ! ~ #');
const headerName = matches(/^[A-Za-z0-9][A-Za-z0-9_-]*$/, 'is not a header name (letters, digits, "-" and "_")');
const zone = matches(/^override_[a-z0-9_]{1,64}$/, 'must be named "override_<name>": the whole server shares rate limits by name');
const bcrypt = matches(/^\$2[aby]\$[0-9]{2}\$[./A-Za-z0-9]{53}$/, 'must be a bcrypt hash (see "caddy hash-password"), never the password itself');
const caName = matches(/^[a-z0-9][a-z0-9-]{0,31}$/, "must be 1-32 characters: lowercase letters, digits or '-'");
const method = matches(/^[A-Z]{1,20}$/, 'must be a method in capitals, such as "GET"');
const matcherName = matches(/^[A-Za-z0-9_-]{1,64}$/, 'must be 1-64 characters: letters, digits, "_" or "-"');
const commonName = matches(/^[\p{L}\p{N}(]([\p{L}\p{M}\p{N} ._()'’&,-]{0,62}[\p{L}\p{M}\p{N}._)'’])?$/u, "must be 1-64 characters: letters, digits, spaces, '.', '_', '(', ')', '&', ',', '-' or apostrophes");
const matchedHost = (h) => hostname(h.replace(/^\*\./, ''));
const serverName = (n) => (ip(n) ? '' : upstreamHostname(n));
const folder = (n) => /^[a-z0-9][a-z0-9._-]{0,63}$/.test(n) && !n.includes('..');
const email = (e) => {
  const [, local, domain] = e.match(/^([^@]*)@(.*)$/) || [];
  const good = e.length <= 254 && local?.length <= 64 && /^[A-Za-z0-9_+-]+(\.[A-Za-z0-9_+-]+)*$/.test(local) && !hostname(domain.toLowerCase());
  return good ? '' : 'must be an e-mail address like name@example.com';
};
const httpsURL = (s) => {
  try {
    const u = new URL(s);
    if (/^https:\/\/[^/]/i.test(s) && !u.username && !u.password) return '';
  } catch {
    // not an address at all
  }
  return 'must be an https:// address';
};

// --- Targets (internal/caddy/own.go)

const OWN = ['marineris', 'caddy', 'authelia', 'valkey', 'crowdsec', 'socket-proxy'];
const OWN_ALIASES = ['marineris-ui', 'marineris-crowdsec-side'];

// Refuses a host that is, or may be, one of Marineris's own containers.
export function checkTarget(target) {
  const host = target.replace(/^\//, '').toLowerCase();
  const dot = host.indexOf('.');
  const [name, network] = dot < 0 ? [host, ''] : [host.slice(0, dot), host.slice(dot + 1)];
  const container = !network || (network.startsWith('marineris') && !network.includes('.')) ? name : host;
  if (OWN.includes(container.replace(/^marineris-/, '')) || OWN_ALIASES.includes(container)) return "is one of Marineris's own services";
  if (/^([0-9a-f]{12}|[0-9a-f]{64})$/.test(name) && (!network || network.startsWith('marineris'))) return 'looks like the ID of a container: give its name';
  return '';
}

function dialAddress(s) {
  const authority = s.split(/[/?#]/)[0];
  if (authority.includes('@')) return 'must not contain credentials';
  const m = authority.match(/^(?:\[([^\]]*)\]|([^:[\]\s%]*))(?::(\d*))?$/);
  if (!m) return 'is not a valid URL';
  const rest = s.slice(authority.length);
  if (rest && rest !== '/') return 'must not contain a path, query or fragment';
  const [, v6, name, port] = m;
  if (port && !(+port >= 1 && +port <= 65535)) return 'has an invalid port';
  const host = v6 ?? name;
  const address = ip(host);
  if (address) {
    if (/^(127\.|169\.254\.|0\.0\.0\.0$|22[4-9]\.|23\d\.|::1?$|fe[89ab][0-9a-f]:|ff[0-9a-f]{2}:)/.test(address)) return 'must not target a loopback, link-local, multicast or unspecified address';
  } else {
    if (host === 'localhost' || host.endsWith('.localhost')) return 'must not target localhost';
    const why = v6 === undefined ? upstreamHostname(host) : 'has an invalid host';
    if (why) return why;
  }
  if (rest || !port || String(+port) !== port) return 'must be host:port';
  return checkTarget(host);
}

const staticFolder = (s) => (s.startsWith('/srv/static/') && folder(s.slice('/srv/static/'.length)) ? '' : 'must be a static folder: /srv/static/<name>');

// Fields Marineris sets itself, with the reason.
export const RESERVED_FIELDS = { errors: 'error answers are set by Marineris only: the page of a banned visitor is one of them' };

// --- Rules: each takes (db, at, value) and throws { at, why }

const object = (fields, ...required) => (db, at, v) => {
  if (!isObject(v)) refuse(at, 'must be an object');
  for (const k of Object.keys(v).sort()) {
    if (!Object.hasOwn(fields, k) && Object.hasOwn(RESERVED_FIELDS, k)) refuse(join(at, k), RESERVED_FIELDS[k]);
    if (!Object.hasOwn(fields, k)) refuse(join(at, k), `is not a field an Override may set (allowed: ${Object.keys(fields).sort().join(', ')})`);
    fields[k](db, join(at, k), v[k]);
  }
  for (const k of required) if (!(k in v)) refuse(join(at, k), 'is required');
};
const list = (item) => (db, at, v) => {
  if (!Array.isArray(v)) refuse(at, 'must be a list');
  v.forEach((x, i) => item(db, `${at}[${i}]`, x));
};
const dict = (key, value) => (db, at, v) => {
  if (!isObject(v)) refuse(at, 'must be an object');
  for (const k of Object.keys(v).sort()) {
    const why = key(k);
    if (why) refuse(join(at, k), why);
    value(db, join(at, k), v[k]);
  }
};
const text = (db, at, v) => typeof v === 'string' || refuse(at, 'must be a text');
const boolean = (db, at, v) => typeof v === 'boolean' || refuse(at, 'must be true or false');
const textOf = (check) => (db, at, v) => {
  text(db, at, v);
  if (/[{}]/.test(v)) refuse(at, 'must not contain a placeholder');
  const why = check(v);
  if (why) refuse(at, why);
};
const anyName = () => '';
const plain = textOf(anyName);
const oneOf = (...values) => textOf((s) => (values.includes(s) ? '' : `must be one of: ${values.join(', ')}`));
const number = (lo, hi) => (db, at, v) => (Number.isInteger(v) && v >= lo && v <= hi) || refuse(at, `must be a number between ${lo} and ${hi}`);
const fraction = (db, at, v) => (typeof v === 'number' && v > 0 && v < 1) || refuse(at, 'must be a number between 0 and 1');
// Amounts, each followed by its unit: cut at the units, only amounts are left,
// and nothing after the last unit.
const duration = textOf((s) => {
  const amounts = s.replace(/^\+/, '').split(/ns|us|µs|μs|ms|s|m|h/);
  const good = amounts.pop() === '' && amounts.every((n) => /^(\d+(\.\d*)?|\.\d+)$/.test(n)) && /[1-9]/.test(s);
  return good ? '' : 'must be a duration such as "30s", "5m" or "24h"';
});
const flushInterval = (db, at, v) => v === -1 || duration(db, at, v);
const status = (db, at, v) => number(100, 599)(db, at, typeof v === 'string' && /^\d+$/.test(v) ? +v : v);
const pattern = (db, at, v) => {
  text(db, at, v);
  // Go has neither look-around nor back-references.
  let why = /\(\?<?[=!]|\\[1-9]/.test(v) ? 'look-around and back-references are not supported' : '';
  try {
    new RegExp(v.replace(/^\(\?[ims]+\)/, '').replaceAll('(?P<', '(?<'));
  } catch (err) {
    why = err.message;
  }
  if (why) refuse(at, `is not a valid regular expression: ${why}`);
};

const IDENTITY = ['remote-user', 'remote-groups', 'remote-email', 'remote-name'];
const requestHeaderName = (k) => headerName(k) || (IDENTITY.includes(k.toLowerCase().replaceAll('_', '-')) ? 'is set by the sign-in only: applications trust it to know who is signed in' : '');

const headerOps = (name, more) =>
  object({
    add: dict(name, list(text)),
    set: dict(name, list(text)),
    delete: list(textOf(name)),
    replace: dict(name, list(object({ search: text, search_regexp: pattern, replace: text }))),
    ...more,
  });
const headerFields = {
  request: headerOps(requestHeaderName),
  response: headerOps(headerName, { deferred: boolean, require: object({ status_code: list(number(1, 599)), headers: dict(headerName, list(text)) }) }),
};

const ranges = object({ ranges: list(textOf(ipRange)) }, 'ranges');
const re = object({ name: textOf(matcherName), pattern }, 'pattern');
const matcherSets = (db, at, v) => list(object(matcherFields))(db, at, v);
const matcherFields = {
  host: list(textOf(matchedHost)), path: list(text), path_regexp: re, method: list(textOf(method)),
  header: dict(headerName, list(text)), header_regexp: dict(headerName, re), query: dict(anyName, list(text)),
  protocol: oneOf('http', 'https', 'grpc', 'http/1.0', 'http/1.0+', 'http/1.1', 'http/1.1+', 'http/2', 'http/2+', 'http/3', 'http/3+'),
  remote_ip: ranges, client_ip: ranges, not: matcherSets,
};

export const routeRule = (db, at, v) => object({ match: matcherSets, handle: handlerList, terminal: boolean }, 'handle')(db, at, v);

export function handlerList(db, at, v) {
  list(handlerRule)(db, at, v);
  if (!v.length) refuse(at, 'has no handler');
}

function handlerRule(db, at, v) {
  if (!isObject(v)) refuse(at, 'must be an object');
  const name = typeof v.handler === 'string' ? v.handler : '';
  if (!Object.hasOwn(HANDLERS, name)) refuse(join(at, 'handler'), `${JSON.stringify(name)} is not a handler an Override may use (allowed: ${Object.keys(HANDLERS).sort().join(', ')})`);
  if (name === 'crowdsec' && !db.settings.crowdsec_enabled) refuse(at, 'CrowdSec is off: it is turned on from its own page');
  const [fields, ...required] = HANDLERS[name];
  object({ ...fields, handler: plain }, ...required)(db, at, v);
}

const upstreams = (db, at, v) => {
  list(object({ dial: textOf(dialAddress), max_requests: number(0, 1_000_000) }, 'dial'))(db, at, v);
  if (!v.length) refuse(at, 'is empty');
};
const rewrite = {
  method: textOf(method), uri: text, strip_path_prefix: text, strip_path_suffix: text,
  uri_substring: list(object({ find: text, replace: text, limit: number(0, 1000) }, 'find')),
  path_regexp: list(object({ find: pattern, replace: text }, 'find')),
};
const HANDLERS = {
  headers: [headerFields],
  encode: [{ encodings: object({ gzip: object({ level: number(1, 9) }), zstd: object({ level: oneOf('fastest', 'default', 'better', 'best') }) }), prefer: list(oneOf('gzip', 'zstd')), minimum_length: number(0, 2 ** 30) }, 'encodings'],
  static_response: [{ status_code: status, headers: dict(headerName, list(text)), body: text, close: boolean, abort: boolean }],
  error: [{ status_code: status, error: text }],
  rewrite: [rewrite],
  request_body: [{ max_size: number(1, 2 ** 40) }, 'max_size'],
  rate_limit: [{ rate_limits: dict(zone, object({ key: text, window: duration, max_events: number(1, 1_000_000) }, 'window', 'max_events')) }, 'rate_limits'],
  crowdsec: [{}],
  authentication: [{ providers: object({ http_basic: object({ accounts: list(object({ username: textOf(accountName), password: textOf(bcrypt) }, 'username', 'password')), realm: textOf(commonName) }, 'accounts') }, 'http_basic') }, 'providers'],
  subroute: [{ routes: list(routeRule) }, 'routes'],
  file_server: [{ root: textOf(staticFolder), index_names: list(textOf((s) => (folder(s) ? '' : 'must be a file name'))), status_code: status, pass_thru: boolean, canonical_uris: boolean }, 'root'],
  reverse_proxy: [
    {
      upstreams, headers: object(headerFields), rewrite: object(rewrite), flush_interval: flushInterval, stream_timeout: duration,
      load_balancing: object({ selection_policy: object({ policy: oneOf('random', 'round_robin', 'least_conn', 'first', 'ip_hash', 'uri_hash') }, 'policy'), retries: number(0, 100), try_duration: duration, try_interval: duration }),
      transport: object(
        {
          protocol: oneOf('http'), dial_timeout: duration, response_header_timeout: duration, read_timeout: duration, write_timeout: duration,
          versions: list(oneOf('1.1', '2', 'h2c')), tls: object({ server_name: textOf(serverName), insecure_skip_verify: boolean, handshake_timeout: duration }),
        },
        'protocol',
      ),
    },
    'upstreams',
  ],
};

export const envelope = object({ action: plain, anchor: plain, payload: () => {} }, 'action', 'anchor', 'payload');

export const serverRule = object(
  {
    listen: list(plain), routes: list(routeRule), read_timeout: duration, read_header_timeout: duration, write_timeout: duration, idle_timeout: duration,
    max_header_bytes: number(1024, 2 ** 20), automatic_https: object({ disable: boolean, disable_redirects: boolean }),
  },
  'listen',
  'routes',
);

function issuerRule(db, at, v) {
  if (!isObject(v)) refuse(at, 'must be an object');
  const off = object({ disabled: boolean });
  if (v.module === 'internal') return object({ module: plain, ca: textOf(caName), lifetime: duration })(db, at, v);
  if (v.module !== 'acme') refuse(join(at, 'module'), 'must be "acme" or "internal"');
  return object({
    module: plain, ca: textOf(httpsURL), profile: textOf(caName), email: textOf(email),
    preferred_chains: object({ smallest: boolean, root_common_name: list(textOf(commonName)), any_common_name: list(textOf(commonName)) }),
    challenges: object({ http: off, 'tls-alpn': off }),
  })(db, at, v);
}

export const tlsRule = object({
  automation: object({ policies: list(object({ subjects: list(plain), key_type: oneOf('ed25519', 'p256', 'p384', 'rsa2048', 'rsa4096'), must_staple: boolean, renewal_window_ratio: fraction, issuers: list(issuerRule) }, 'subjects')) }),
  certificates: object({ automate: list(plain) }),
  session_tickets: object({ disabled: boolean }),
  cache: object({ capacity: number(1000, 1_000_000) }),
});

export const pkiRule = object(
  {
    certificate_authorities: dict(caName, object({
      name: textOf(commonName), root_common_name: textOf(commonName), intermediate_common_name: textOf(commonName), intermediate_lifetime: duration,
      install_trust: (db, at, v) => v === false || refuse(at, "must be false: Caddy's container has no trust store to install it in"),
    })),
  },
  'certificate_authorities',
);
