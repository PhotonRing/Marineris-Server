// The search for an address, and the Community list, which the demo keeps to a
// few addresses behind a realistic count.
import { addressText, covers, isRange, overlaps, parseAddress } from './addresses.js';

const HOUR = 3600000;

export const COMMUNITY_COUNT = 15000;

const community = [
  { address: '192.0.2.66', reason: 'http:scan', until: 130 },
  { address: '198.51.100.23', reason: 'http:bruteforce', until: 52 },
];

// trusted: the Trusted addresses CrowdSec has applied.
export function demoSearch({ ok, fail, bans, trusted }) {
  const start = Date.now();
  const listed = community.map((c) => ({ where: parseAddress(c.address), reason: c.reason, until: new Date(start + c.until * HOUR).toISOString() }));

  // Like handleBanSearch in internal/api/crowdsec_search.go.
  function search(typed) {
    const where = parseAddress(typed.trim());
    const wrong = (why) => fail(400, 'invalid', `address: ${why}`, { field: 'address' });
    if (!where) return wrong('must be an IP address, such as 192.0.2.7 or 2001:db8::7');
    if (isRange(where)) return wrong('must be one IP address, not a range');
    const found = [
      ...bans.current().filter((b) => covers(b.where, where))
        .sort((a, b) => a.is_range - b.is_range || a.address.localeCompare(b.address))
        .map((b) => ({ by: 'server', address: b.address, is_range: b.is_range, until: new Date(b.until).toISOString(), reasons: b.reasons })),
      ...listed.filter((c) => covers(c.where, where) && !trusted().some((a) => overlaps(a.where, c.where)))
        .map((c) => ({ by: 'community', address: addressText(c.where), is_range: false, until: c.until, reasons: [{ reason: c.reason, source: 'community', until: c.until }] })),
    ];
    return ok({ address: addressText(where), banned: found.length > 0, bans: found });
  }

  return { routes: [['GET', '/api/crowdsec/bans/search', (p, b, query) => search(query.get('address') ?? '')]] };
}
