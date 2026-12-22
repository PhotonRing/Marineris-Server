// The Caddy Override in the static demo: the same operations as
// internal/caddy/override.go, on the sample configuration
// (override-caddy-schema.js has what a payload may contain).
import { RESERVED_FIELDS, decode, envelope, handlerList, hostname, pkiRule, routeRule, serverRule, tlsRule } from './override-caddy-schema.js';

const RESERVED = {
  'marineris-ui': 'the Marineris web interface cannot be changed',
  'authelia-portal': 'the Authelia portal cannot be changed',
  admin: "Caddy's admin endpoint cannot be changed",
  'server:probe': 'the health check server cannot be changed',
  'app:crowdsec': 'CrowdSec is set on its own page',
};
const site = (r) => `site:${r.host}${r.path_prefix || ''}`;
const dropIdentity = () => ({ handler: 'headers', request: { delete: ['Remote-User', 'Remote-Groups', 'Remote-Email', 'Remote-Name'] } });
const chainOf = (route) => route.handle[0].routes[0].handle;

// The generated file as an object. Routes created in the demo are not in the
// sample file: they are added to it.
function generated(db) {
  const cfg = JSON.parse(db.configs.caddy);
  const routes = cfg.apps.http.servers.edge.routes;
  const [crowdsec, authelia] = chainOf(routes.find((r) => r['@id'] === 'site:nas.mars.example'));
  // Those removed or disabled since are gone from it.
  const auto = cfg.apps.http.servers.edge.automatic_https;
  for (const r of db.sampleRoutes.filter((x) => !db.routes.some((y) => y.enabled && site(y) === site(x)))) {
    routes.splice(routes.findIndex((x) => x['@id'] === site(r)), 1);
    auto.skip_certificates = auto.skip_certificates.filter((host) => host !== r.host);
  }
  for (const r of db.routes.filter((x) => x.enabled && !routes.some((y) => y['@id'] === site(x)))) {
    const t = r.target;
    const target = t.folder ? { handler: 'file_server', hide: ['.*'], root: `/srv/static/${t.folder}` } : { handler: 'reverse_proxy', upstreams: [{ dial: t.url ? new URL(t.url).host : `${t.container}:${t.port}` }] };
    const match = { host: [r.host], ...(r.path_prefix ? { path: [r.path_prefix, `${r.path_prefix}/*`] } : {}) };
    routes.splice(-1, 0, { '@id': site(r), handle: [{ handler: 'subroute', routes: [{ handle: [crowdsec, r.auth === 'none' ? dropIdentity() : authelia, target] }] }], match: [match], terminal: true });
  }
  if (!db.settings.crowdsec_enabled) {
    delete cfg.apps.crowdsec;
    delete cfg.apps.http.servers.edge.errors;
    for (const r of routes.filter((x) => x.match)) {
      const inner = r.handle[0].routes[0];
      inner.handle = inner.handle.filter((h) => h.handler !== 'crowdsec');
    }
  }
  return cfg;
}

// Go writes the keys of an object sorted.
const sorted = (v) => (Array.isArray(v) ? v.map(sorted) : v && typeof v === 'object' ? Object.fromEntries(Object.keys(v).sort().map((k) => [k, sorted(v[k])])) : v);
const write = (cfg) => JSON.stringify(sorted(cfg), null, 2);

export const generatedCaddy = (db) => write(generated(db));

const MISSING = 'no such site: it was removed, disabled, or its address changed';

export function mergeCaddy(db, text) {
  const whole = (why) => {
    throw { key: '', why };
  };
  if (new TextEncoder().encode(text).length > 64 << 10) whole('the Override is longer than 64 KiB');
  // A refusal of the schema, as the server words it.
  const located = (prefix, run) => {
    try {
      return run();
    } catch (err) {
      if (err.at === undefined) throw err;
      throw { key: [prefix, err.at].filter(Boolean).join(': '), why: err.why };
    }
  };
  const ops = located('', () => decode(text));
  if (!Array.isArray(ops)) whole('the Override must be a JSON list of operations');
  if (!ops.length) whole('the Override is empty: delete it instead');
  if (ops.length > 50) whole('the Override has more than 50 operations');
  ops.forEach((op, i) => located(`operation ${i + 1}`, () => envelope(db, '', op)));
  const cfg = generated(db);
  const state = { added: {}, subjects: new Set() };
  ops.forEach((op, i) => located(`operation ${i + 1}${op.action && op.anchor ? ` (${op.action} on ${op.anchor})` : ''}`, () => apply(db, cfg, state, op)));
  return write(cfg);
}

function apply(db, cfg, { added, subjects }, { action, anchor, payload }) {
  const refuse = (at, why) => {
    throw { at, why };
  };
  const http = cfg.apps.http;
  const edge = http.servers.edge;
  const portals = db.domains.map((d) => `${db.settings.auth_subdomain}.${d.name}`);
  const usedBy = (host) => {
    if (host === db.settings.ui_host) return 'the Marineris web interface';
    if (portals.includes(host)) return 'the Authelia portal';
    const r = db.routes.find((x) => x.host === host);
    return r && `the route "${r.name}"`;
  };
  const unmanaged = (at, host) => {
    const why = hostname(host);
    if (why) refuse(at, `"${host}" ${why} (one exact name, without wildcard or port)`);
    if (usedBy(host)) refuse(at, `"${host}" is used by ${usedBy(host)}`);
  };
  // The names an Override may manage certificates for.
  const certificateName = (at, name) => {
    const inZone = (host, zone) => host === zone || host.endsWith(`.${zone}`);
    if (!name.startsWith('*.')) {
      const covered = db.domains.some((d) => d.wildcard && d.dns_profile_id && (name === d.name || (inZone(name, d.name) && name.split('.').length === d.name.split('.').length + 1)));
      if (!usedBy(name) && covered) refuse(at, `"${name}" is covered by the wildcard certificate of its domain`);
      return unmanaged(at, name);
    }
    const zone = name.slice(2);
    const why = hostname(zone);
    if (why) refuse(at, `"${name}" ${why}`);
    const d = db.domains.find((x) => inZone(zone, x.name) || inZone(x.name, zone));
    return d && refuse(at, `"${name}" overlaps the domain ${d.name}, whose certificates are set on the Domains page`);
  };
  // An added site: exact hosts that Marineris does not manage.
  const newSite = (at, route) => {
    if (!route.match?.length) refuse(`${at}.match`, 'is required, with the hosts of the site');
    route.match.forEach((set, i) => {
      const where = `${at}.match[${i}].host`;
      if (!set.host?.length) refuse(where, 'is required: without it the route would answer for every host');
      for (const h of set.host) unmanaged(where, h);
    });
    return { ...route, handle: [...(db.settings.crowdsec_enabled ? [{ handler: 'crowdsec' }] : []), dropIdentity(), ...hideDotFiles(route.handle)], terminal: true };
  };
  const authority = (name = 'local') => {
    cfg.apps.pki ??= { certificate_authorities: {} };
    return (cfg.apps.pki.certificate_authorities[name] ??= { install_trust: false });
  };

  if (Object.hasOwn(RESERVED, anchor)) refuse('', RESERVED[anchor]);
  if (action === 'add_handlers' && anchor.startsWith('site:')) {
    const host = anchor.slice(5).split('/')[0];
    const why = hostname(host);
    if (why) refuse('', `the site's host ${why}`);
    if (host === db.settings.ui_host) refuse('', RESERVED['marineris-ui']);
    if (portals.includes(host)) refuse('', RESERVED['authelia-portal']);
    handlerList(db, 'payload', payload);
    const route = db.routes.some((r) => r.enabled && site(r) === anchor) && edge.routes.find((r) => r['@id'] === anchor);
    if (!route) refuse('', MISSING);
    // After CrowdSec and the sign-in, before the target.
    chainOf(route).splice((db.settings.crowdsec_enabled ? 2 : 1) + (added[anchor] || 0), 0, ...hideDotFiles(payload));
    added[anchor] = (added[anchor] || 0) + payload.length;
  } else if (action === 'add_route' && anchor === 'server:edge') {
    routeRule(db, 'payload', payload);
    edge.routes.splice(-1, 0, newSite('payload', payload));
  } else if (action === 'add_server' && anchor === 'app:http') {
    serverRule(db, 'payload', payload);
    const port = payload.listen.length === 1 && payload.listen[0].match(/^:([1-9]\d{0,4})$/)?.[1];
    if (!port || +port > 65535) refuse('payload.listen', 'must be one ":<port>"');
    if (port === '443') refuse('payload.listen', 'port 443 is the server of every site: use add_route on server:edge');
    if (port === '2020') refuse('payload.listen', 'port 2020 is used by Marineris');
    if (http.servers[`override-${port}`]) refuse('payload.listen', `another operation already uses port ${port}`);
    const routes = payload.routes.map((r, i) => newSite(`payload.routes[${i}]`, r));
    if (!routes.length) refuse('payload.routes', 'is empty');
    http.servers[`override-${port}`] = { ...payload, routes, logs: { default_logger_name: 'access' }, ...(edge.errors ? { errors: edge.errors } : {}) };
  } else if (action === 'merge' && anchor === 'app:tls') {
    tlsRule(db, 'payload', payload);
    const { automation, certificates, ...options } = payload;
    const names = certificates?.automate || [];
    names.forEach((n, i) => certificateName(`payload.certificates.automate[${i}]`, n));
    if (names.length) cfg.apps.tls.certificates = { automate: [...(cfg.apps.tls.certificates?.automate || []), ...names] };
    const policies = cfg.apps.tls.automation.policies;
    (automation?.policies || []).forEach((p, i) => {
      const at = `payload.automation.policies[${i}].subjects`;
      if (!p.subjects.length) refuse(at, 'is empty: the policy would apply to every site');
      p.subjects.forEach((s, j) => {
        certificateName(`${at}[${j}]`, s);
        if (subjects.has(s)) refuse(`${at}[${j}]`, `"${s}" already has a policy`);
        subjects.add(s);
      });
      for (const is of p.issuers || []) if (is.module === 'internal') authority(is.ca);
      policies.splice(-1, 0, { ...p, issuers: p.issuers?.length ? p.issuers : policies.at(-1).issuers });
    });
    Object.assign(cfg.apps.tls, options);
  } else if (action === 'merge' && anchor === 'app:pki') {
    pkiRule(db, 'payload', payload);
    for (const [name, ca] of Object.entries(payload.certificate_authorities)) Object.assign(authority(name), ca);
  } else {
    if (anchor === 'server:edge' && payload?.errors != null) refuse('payload.errors', RESERVED_FIELDS.errors);
    refuse('', 'not allowed: an Override may use add_handlers on site:<address>, add_route on server:edge, add_server on app:http, and merge on app:tls or app:pki');
  }
}

// As in static routes, at any depth.
function hideDotFiles(v) {
  if (Array.isArray(v)) return v.map(hideDotFiles);
  if (!v || typeof v !== 'object') return v;
  const out = Object.fromEntries(Object.entries(v).map(([k, x]) => [k, hideDotFiles(x)]));
  return v.handler === 'file_server' ? { ...out, hide: ['.*'] } : out;
}

// The Override the demo starts with.
export const SAMPLE = `[
  {
    "action": "add_handlers",
    "anchor": "site:nas.mars.example",
    "payload": [
      { "handler": "headers", "response": { "set": { "X-Robots-Tag": ["noindex"] } } }
    ]
  },
  {
    "action": "add_route",
    "anchor": "server:edge",
    "payload": {
      "match": [{ "host": ["status.olympus.example"] }],
      "handle": [{ "handler": "static_response", "body": "All systems go" }]
    }
  }
]
`;
