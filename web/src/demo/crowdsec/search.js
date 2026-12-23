// The search for an address, the Community list, which the demo keeps to a few
// addresses behind a realistic count, and an address refused without a Ban.
import { addressText, covers, isRange, overlaps, parseAddress } from './addresses.js';

const HOUR = 3600000;

export const COMMUNITY_COUNT = 15000;

const community = [
  { address: '192.0.2.66', reason: 'http:scan', until: 130 },
  { address: '198.51.100.23', reason: 'http:bruteforce', until: 52 },
];
// Asked for a captcha, after its Detection.
const captcha = [{ address: '203.0.113.180', reason: 'Looked for which software the server runs', until: 2.4 }];

// trusted: the Trusted addresses CrowdSec has applied.
export function demoSearch({ ok, fail, bans, trusted }) {
  const start = Date.now();
  const dated = (d) => ({ where: parseAddress(d.address), reason: d.reason, until: new Date(start + d.until * HOUR).toISOString() });
  const listed = community.map(dated);
  const others = captcha.map(dated);
  // Those that cover an address, but for what CrowdSec lifted for a Trusted one.
  const holding = (all, where) => all.filter((d) => Date.parse(d.until) > Date.now() && covers(d.where, where) && !trusted().some((a) => overlaps(a.where, d.where)));
  const found = (by, source, all, where) => holding(all, where)
    .map((d) => ({ by, address: addressText(d.where), is_range: false, until: d.until, reasons: [{ reason: d.reason, source, until: d.until }] }));

  // Like handleBanSearch in internal/api/crowdsec_search.go.
  function search(typed) {
    const where = parseAddress(typed.trim());
    const wrong = (why) => fail(400, 'invalid', `address: ${why}`, { field: 'address' });
    if (!where) return wrong('must be an IP address, such as 192.0.2.7 or 2001:db8::7');
    if (isRange(where)) return wrong('must be one IP address, not a range');
    const all = [
      ...bans.current().filter((b) => covers(b.where, where))
        .sort((a, b) => a.is_range - b.is_range || a.address.localeCompare(b.address))
        .map((b) => ({ by: 'server', address: b.address, is_range: b.is_range, until: new Date(b.until).toISOString(), reasons: b.reasons })),
      ...found('community', 'community', listed, where),
      ...found('other', 'detection', others, where),
    ];
    return ok({ address: addressText(where), banned: all.length > 0, bans: all });
  }

  return { listedBy: (where) => (holding(listed, where).length ? 'community' : ''), routes: [['GET', '/api/crowdsec/bans/search', (p, b, query) => search(query.get('address') ?? '')]] };
}
