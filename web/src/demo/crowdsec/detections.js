// What CrowdSec noticed on the demo's server, in the last 7 days.
import { NOT_AN_ADDRESS, overlaps, parseAddress } from './addresses.js';

const MINUTE = 60000;
const PER_PAGE = 50;

// Newest first; ago in minutes. The Bans of bans.js follow from these. A host
// comes from the request: the last sample shows how one that hides characters
// is written by the server (plainText in internal/api/plaintext.go).
const sample = [
  { ago: 24, address: '198.51.100.23', country: 'NL', network: 'Example Hosting', behaviour: 'Tried many addresses that do not exist', hosts: ['media.mars.example'], ban: true, requests: 11 },
  { ago: 30, address: '198.51.100.23', country: 'NL', network: 'Example Hosting', behaviour: 'Looked for files that should stay private', hosts: ['media.mars.example', '203.0.113.10'], ban: true, requests: 5 },
  { ago: 95, address: '203.0.113.180', country: 'FR', network: 'Example Telecom', behaviour: 'Looked for which software the server runs', hosts: ['docs.valles.example'], ban: false, requests: 1 },
  { ago: 150, address: '192.0.2.140', country: 'US', network: 'Example Cloud', behaviour: 'Used a program known for scanning or attacks', hosts: ['203.0.113.10', 'mars.example', 'media.mars.example', 'nas.mars.example', 'docs.valles.example'], ban: true, requests: 2 },
  { ago: 1500, address: '2001:db8:77::5', country: '', network: '', behaviour: 'Tried a known flaw of Log4j (CVE-2021-44228)', hosts: ['nas.mars.example'], ban: true, requests: 1 },
  { ago: 2100, address: '192.0.2.33', country: 'BR', network: 'Example Net', behaviour: 'Looked for weak spots of WordPress', hosts: ['shop\\u202eelpmaxe.example'], ban: true, requests: 4 },
];
// A crawler that comes back every two hours.
const crawler = Array.from({ length: 60 }, (_, i) => ({
  ago: 2200 + i * 120, address: `192.0.2.${200 + (i % 20)}`, country: 'DE', network: 'Example Search', behaviour: 'Went through many pages very quickly', hosts: ['docs.valles.example'], ban: true, requests: 41,
}));

export function demoDetections({ db, ok, fail }) {
  const start = Date.now();
  const all = [...sample, ...crawler].map((d, i, { length }) => ({ ...d, id: length - i, at: start - d.ago * MINUTE, where: parseAddress(d.address) }));

  const target = (host) => {
    const r = db.routes.find((x) => x.host === host);
    return r ? { route_id: r.id, name: r.name, host: r.host + (r.path_prefix || '') } : { host };
  };
  const shown = (d) => ({
    id: d.id, at: new Date(d.at).toISOString(), address: d.address, country: d.country, network: d.network, behaviour: d.behaviour,
    targets: d.hosts.slice(0, 3).map(target), target_count: d.hosts.length, ban_followed: d.ban, requests: d.requests,
  });

  // Like handleDetectionList in internal/api/detections.go.
  function list(query) {
    const typed = (query.get('address') || '').trim();
    const where = typed && parseAddress(typed);
    if (typed && !where) return fail(400, 'invalid', `address: ${NOT_AN_ADDRESS}`, { field: 'address' });
    const route = query.get('route');
    const found = all.filter((d) => d.at > Date.now() - 7 * 24 * 60 * MINUTE && (!where || overlaps(d.where, where))
      && (!route || d.hosts.some((h) => String(target(h).route_id) === route)));
    const pages = Math.max(1, Math.ceil(found.length / PER_PAGE));
    const page = Math.min(Number(query.get('page') || 1), pages);
    return ok({ detections: found.slice((page - 1) * PER_PAGE, page * PER_PAGE).map(shown), total: found.length, page, pages });
  }

  return { routes: [['GET', '/api/crowdsec/detections', (p, b, query) => list(query)]] };
}
