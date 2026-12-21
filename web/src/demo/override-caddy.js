// The Caddy Override in the static demo: a short version of
// internal/caddy/override.go, with its main refusals in the same words.
// Fields are not checked one by one here, as the real server does.
const HANDLERS = ['authentication', 'crowdsec', 'encode', 'error', 'file_server', 'headers', 'rate_limit', 'request_body', 'reverse_proxy', 'rewrite', 'static_response', 'subroute'];
const IDENTITY = ['remote-user', 'remote-groups', 'remote-email', 'remote-name'];
const RESERVED = {
  'marineris-ui': 'the Marineris web interface cannot be changed',
  'authelia-portal': 'the Authelia portal cannot be changed',
  admin: "Caddy's admin endpoint cannot be changed",
  'server:probe': 'the health check server cannot be changed',
  'app:crowdsec': 'CrowdSec is set in the Settings',
};
const HOST = /^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$/;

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
  return cfg;
}

// Go writes the keys of an object sorted.
const sorted = (v) => (Array.isArray(v) ? v.map(sorted) : v && typeof v === 'object' ? Object.fromEntries(Object.keys(v).sort().map((k) => [k, sorted(v[k])])) : v);
const write = (cfg) => JSON.stringify(sorted(cfg), null, 2);

export const generatedCaddy = (db) => write(generated(db));

export function mergeCaddy(db, text) {
  let ops;
  try {
    ops = JSON.parse(text);
  } catch (err) {
    throw { key: '', why: `not valid JSON: ${err.message}` };
  }
  if (!Array.isArray(ops)) throw { key: '', why: 'the Override must be a JSON list of operations' };
  if (!ops.length) throw { key: '', why: 'the Override is empty: delete it instead' };
  const cfg = generated(db);
  const added = {};
  ops.forEach((op, i) => {
    const refuse = (at, why) => {
      const on = op?.action && op?.anchor ? ` (${op.action} on ${op.anchor})` : '';
      throw { key: [`operation ${i + 1}${on}`, at].filter(Boolean).join(': '), why };
    };
    for (const k of ['action', 'anchor', 'payload']) if (op?.[k] === undefined) refuse(k, 'is required');
    apply(db, cfg, added, op, refuse);
  });
  return write(cfg);
}

function checkHandlers(list, at, refuse) {
  if (!Array.isArray(list)) refuse(at, 'must be a list');
  if (!list.length) refuse(at, 'has no handler');
  list.forEach((h, i) => {
    const here = `${at}[${i}]`;
    if (!HANDLERS.includes(h?.handler)) refuse(`${here}.handler`, `"${h?.handler ?? ''}" is not a handler an Override may use (allowed: ${HANDLERS.join(', ')})`);
    const request = (h.handler === 'headers' ? h : h.headers)?.request || {};
    for (const [what, names] of Object.entries(request)) {
      for (const name of Array.isArray(names) ? names : Object.keys(names)) {
        if (IDENTITY.includes(name.toLowerCase().replaceAll('_', '-'))) refuse(`${here}.request.${what}.${name}`, 'is set by the sign-in only: applications trust it to know who is signed in');
      }
    }
    (h.routes || []).forEach((r, j) => checkHandlers(r.handle, `${here}.routes[${j}].handle`, refuse));
  });
}

function apply(db, cfg, added, { action, anchor, payload }, refuse) {
  const http = cfg.apps.http;
  const edge = http.servers.edge;
  const portals = db.domains.map((d) => `${db.settings.auth_subdomain}.${d.name}`);
  const usedBy = (host) => {
    if (host === db.settings.ui_host) return 'the Marineris web interface';
    if (portals.includes(host)) return 'the Authelia portal';
    const r = db.routes.find((x) => x.host === host);
    return r && `the route "${r.name}"`;
  };
  // An added site: exact hosts that Marineris does not manage.
  const newSite = (route, at) => {
    checkHandlers(route?.handle, `${at}.handle`, refuse);
    if (!route.match?.length) refuse(`${at}.match`, 'is required, with the hosts of the site');
    route.match.forEach((set, i) => {
      const where = `${at}.match[${i}].host`;
      if (!set.host?.length) refuse(where, 'is required: without it the route would answer for every host');
      for (const h of set.host) {
        if (!HOST.test(h)) refuse(where, `"${h}" is not valid (one exact name, without wildcard or port)`);
        if (usedBy(h)) refuse(where, `"${h}" is used by ${usedBy(h)}`);
      }
    });
    return { ...route, handle: [{ handler: 'crowdsec' }, dropIdentity(), ...route.handle], terminal: true };
  };

  if (RESERVED[anchor]) refuse('', RESERVED[anchor]);
  if (action === 'add_handlers' && anchor.startsWith('site:')) {
    const own = usedBy(anchor.slice(5).split('/')[0]);
    if (own?.startsWith('the Marineris') || own?.startsWith('the Authelia')) refuse('', `${own} cannot be changed`);
    checkHandlers(payload, 'payload', refuse);
    const route = db.routes.some((r) => r.enabled && site(r) === anchor) && edge.routes.find((r) => r['@id'] === anchor);
    if (!route) refuse('', 'no such site: it was removed, disabled, or its address changed');
    // After CrowdSec and the sign-in, before the target.
    chainOf(route).splice(2 + (added[anchor] || 0), 0, ...payload);
    added[anchor] = (added[anchor] || 0) + payload.length;
  } else if (action === 'add_route' && anchor === 'server:edge') {
    edge.routes.splice(-1, 0, newSite(payload, 'payload'));
  } else if (action === 'add_server' && anchor === 'app:http') {
    const port = payload.listen?.length === 1 && String(payload.listen[0]).match(/^:([1-9]\d{0,4})$/)?.[1];
    if (!port) refuse('payload.listen', 'must be one ":<port>"');
    if (port === '443') refuse('payload.listen', 'port 443 is the server of every site: use add_route on server:edge');
    if (port === '2020') refuse('payload.listen', 'port 2020 is used by Marineris');
    const routes = (payload.routes || []).map((r, i) => newSite(r, `payload.routes[${i}]`));
    if (!routes.length) refuse('payload.routes', 'is empty');
    http.servers[`override-${port}`] = { ...payload, routes, logs: { default_logger_name: 'access' } };
  } else if (action === 'merge' && anchor === 'app:tls') {
    const { automation, certificates, ...options } = payload;
    const policies = cfg.apps.tls.automation.policies;
    policies.splice(-1, 0, ...(automation?.policies || []).map((p) => ({ issuers: policies.at(-1).issuers, ...p })));
    if (certificates?.automate) cfg.apps.tls.certificates = { automate: [...(cfg.apps.tls.certificates?.automate || []), ...certificates.automate] };
    Object.assign(cfg.apps.tls, options);
  } else if (action === 'merge' && anchor === 'app:pki') {
    const all = Object.entries(payload.certificate_authorities || {}).map(([name, ca]) => [name, { ...ca, install_trust: false }]);
    cfg.apps.pki = { certificate_authorities: { ...cfg.apps.pki?.certificate_authorities, ...Object.fromEntries(all) } };
  } else {
    refuse('', 'not allowed: an Override may use add_handlers on site:<address>, add_route on server:edge, add_server on app:http, and merge on app:tls or app:pki');
  }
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
