// "Ban an address" in the demo: the checks and messages of internal/api/ban.go.
import { sharedText, visibleTextError } from '../../lib/titles.js';
import { NOT_AN_ADDRESS, addressText, isRange, overlaps, parseAddress, tooWide } from './addresses.js';
import { special } from './special.js';

const DAY = 24;
const durations = { '4h': 4, '1d': DAY, '7d': 7 * DAY, '30d': 30 * DAY, '1y': 365 * DAY }; // hours
const MOST_NAMED = 3;

// bans: demoBans(). visitor: the visitor's own address. trusted() returns the
// Trusted addresses ([{ address }]), elsewhere() the lists managed outside
// Marineris ([{ name, items: [address] }]).
export function demoBanAdd({ bans, visitor, trusted, elsewhere, ok, fail, audit, refused }) {
  // Why the Ban is refused: [code, what it overlaps], or null.
  function met(where) {
    const reached = (address) => overlaps(parseAddress(address), where);
    if (special(where)) return ['special_address', special(where)];
    if (reached(visitor)) return ['own_address', `your current address, ${visitor}`];
    const names = trusted().map((t) => t.address).filter(reached);
    if (names.length === 1) return ['trusted_address', `the Trusted address ${names[0]}`];
    if (names.length) {
      const more = names.length > MOST_NAMED ? ` and ${names.length - MOST_NAMED} more` : '';
      return ['trusted_address', `the Trusted addresses ${names.slice(0, MOST_NAMED).join(', ')}${more}`];
    }
    for (const list of elsewhere()) {
      const item = list.items.find(reached);
      if (item) return ['trusted_elsewhere', `${item}, never banned either (“${list.name}”, managed outside Marineris)`];
    }
    return null;
  }

  function add(b) {
    const typed = (b.address || '').trim();
    const where = parseAddress(typed);
    const address = where ? addressText(where) : typed.slice(0, 64);
    const invalid = (field, why) => refused('ban.add', address, fail(400, 'invalid', `${field}: ${why}`, { field }));
    if (!where) return invalid('address', NOT_AN_ADDRESS);
    if (tooWide(where)) return invalid('address', tooWide(where));
    const hours = durations[b.duration || '4h'];
    if (!hours) return invalid('duration', `must be one of ${Object.keys(durations).join(', ')}`);
    const reason = sharedText(b.reason);
    if ([...reason].length > 200) return invalid('reason', 'is limited to 200 characters');
    if (visibleTextError(reason)) return invalid('reason', visibleTextError(reason));
    const why = met(where);
    if (why) return refused('ban.add', address, fail(409, why[0], `${address} cannot be banned: it overlaps ${why[1]}`, { field: 'address' }));
    const until = bans.add(where, reason, hours);
    audit('ban.add', address, `until ${until}`);
    return ok({ address, is_range: isRange(where), until });
  }

  return { routes: [['POST', '/api/crowdsec/bans', (p, b) => add(b)]] };
}
