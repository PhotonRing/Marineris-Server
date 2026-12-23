// The Bans decided on the demo's server.
import { NOT_AN_ADDRESS, addressText, covers, isRange, overlaps, parseAddress } from './addresses.js';

const HOUR = 3600000;

// What the server is asked to ban, as CrowdSec keeps it: several times the
// same address is one Ban. The visitor's own address is 203.0.113.24.
const sample = [
  { address: '198.51.100.23', reason: 'Tried many addresses that do not exist', source: 'detection', since: -0.4, until: 3.6 },
  { address: '198.51.100.23', reason: 'Looked for files that should stay private', source: 'detection', since: -0.5, until: 3.5 },
  { address: '192.0.2.140', reason: 'Used a program known for scanning or attacks', source: 'detection', since: -2.5, until: 1.5 },
  { address: '2001:db8:bad:1::/64', reason: 'Fills the contact form with advertising', source: 'marineris', since: -50, until: 670 },
  { address: '198.51.100.0/24', reason: 'Scans from this hosting company', source: 'command_line', since: -30, until: 138 },
];

// listedBy names the downloaded list that bans an address, '' for none.
export function demoBans({ ok, fail, audit, refused, listedBy }) {
  const start = Date.now();
  let decisions = sample.map((d) => ({ ...d, where: parseAddress(d.address), since: start + d.since * HOUR, until: start + d.until * HOUR }));

  // Every reason, once, with its latest end.
  const reasons = (of) => Object.values(Object.groupBy(of, (d) => JSON.stringify([d.source, d.reason])))
    .map((same) => ({ reason: same[0].reason, source: same[0].source, until: new Date(Math.max(...same.map((d) => d.until))).toISOString() }));

  // Like bansIn in internal/api/crowdsec.go: one Ban per address or range,
  // the latest first.
  function current() {
    decisions = decisions.filter((d) => d.until > Date.now());
    const byAddress = Map.groupBy(decisions, (d) => addressText(d.where));
    return [...byAddress]
      .map(([address, of]) => ({
        address, is_range: isRange(of[0].where), where: of[0].where,
        since: Math.min(...of.map((d) => d.since)), until: Math.max(...of.map((d) => d.until)),
        reasons: reasons(of),
      }))
      .sort((a, b) => b.since - a.since || a.address.localeCompare(b.address));
  }
  const shown = ({ where: _, ...b }) => ({ ...b, since: new Date(b.since).toISOString(), until: new Date(b.until).toISOString() });

  function lift(b) {
    const typed = (b.address || '').trim();
    const where = parseAddress(typed);
    if (!where) return refused('ban.lift', typed.slice(0, 64), fail(400, 'invalid', `address: ${NOT_AN_ADDRESS}`, { field: 'address' }));
    const address = addressText(where);
    const others = current().filter((x) => x.address !== address);
    const covering = others.filter((x) => covers(x.where, where)).map((x) => x.address);
    if (others.length === current().length) {
      const why = covering.length ? `${address} has no Ban of its own: it is in the banned range ${covering.join(', ')}` : `${address} is not banned by this server`;
      return refused('ban.lift', address, fail(404, 'not_banned', why, { still_covered_by: covering }));
    }
    decisions = decisions.filter((d) => addressText(d.where) !== address);
    audit('ban.lift', address);
    return ok({ address, still_covered_by: covering, still_banned_by: isRange(where) ? '' : listedBy(where) });
  }

  // What CrowdSec does by itself for a new Trusted address.
  function liftOverlapping(where) {
    decisions = decisions.filter((d) => !overlaps(d.where, where));
  }

  // add bans an address or range, as an Administrator does; it returns the end.
  function add(where, reason, hours) {
    const now = Date.now();
    const until = now + hours * HOUR;
    decisions.push({ where, reason, source: 'marineris', since: now, until });
    return new Date(until).toISOString();
  }

  return {
    current,
    shown,
    liftOverlapping,
    add,
    routes: [
      ['GET', '/api/crowdsec/bans', () => ok(current().map(shown))],
      ['POST', '/api/crowdsec/bans/lift', (p, b) => lift(b)],
    ],
  };
}
