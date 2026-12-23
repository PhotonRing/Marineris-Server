// The Trusted addresses of the demo's server: the answers of
// internal/api/trusted.go and trusted_changes.go.
// visitor: their own address. elsewhere: the lists managed outside Marineris
// ([{ name, items: [address] }]).
import { visibleTextError, sharedText } from '../../lib/titles.js';
import { NOT_AN_ADDRESS, addressText, covers, isRange, overlaps, parseAddress, tooWide } from './addresses.js';

const DAY = 86400000;
const APPLIES_AFTER = 3000; // ms, as the loop in CrowdSec's container

const until = (end) => (end ? `until ${end}` : 'no end');

export function demoTrusted({ ok, fail, audit, refused, unconfirmed, bans, visitor, elsewhere }) {
  const at = (days) => new Date(Date.now() + days * DAY).toISOString();
  let nextId = 1;
  const entry = (address, note, ends_at, created_at = at(0)) => ({
    id: nextId++, address, note, ends_at, created_by: 'admin', created_at, updated_at: created_at, where: parseAddress(address), appliedAt: Date.parse(created_at) + APPLIES_AFTER,
  });
  let list = [
    entry('2001:db8:40:1::/64', 'Home', at(21), at(-9)),
    entry('192.0.2.32/28', 'Office', null, at(-60)),
  ].reverse();
  const outside = elsewhere.flatMap((l) => l.items.map((address) => ({ address, is_range: isRange(parseAddress(address)), list: l.name, ends_at: null })));

  function current() {
    list = list.filter((a) => !a.ends_at || Date.parse(a.ends_at) > Date.now());
    return list;
  }
  const view = ({ where, appliedAt, ...a }) => ({ ...a, is_range: isRange(where), applied: appliedAt <= Date.now() });

  const invalid = (field, why) => fail(400, 'invalid', `${field}: ${why}`, { field });
  const gone = (action, id) => refused(action, `#${id}`, fail(404, 'not_found', 'this Trusted address is no longer there'));

  // Why an address cannot be added, or null.
  function addressRefusal(where) {
    if (!where) return invalid('address', NOT_AN_ADDRESS);
    if (tooWide(where)) return invalid('address', tooWide(where));
    const address = addressText(where);
    return current().some((a) => a.address === address) ? fail(409, 'already_trusted', `${address} is already a Trusted address`) : null;
  }

  // The note and the end, as saved, or why they are refused.
  function read(b) {
    const note = sharedText(b.note || '');
    if ([...note].length > 200) return { refusal: invalid('note', 'is limited to 200 characters') };
    const why = visibleTextError(note);
    if (why) return { refusal: invalid('note', why) };
    if (b.ends_at && Date.parse(b.ends_at) <= Date.now()) return { refusal: invalid('ends_at', 'must be in the future') };
    return { note, ends_at: b.ends_at || null };
  }

  function add(b) {
    const typed = (b.address || '').trim();
    const where = parseAddress(typed);
    const target = where ? addressText(where) : typed.slice(0, 64);
    const { refusal, note, ends_at } = read(b);
    const no = addressRefusal(where) ?? refusal;
    if (no) return refused('trusted_address.add', target, no);
    const a = entry(target, note, ends_at);
    list.unshift(a);
    // CrowdSec lifts what overlaps a Trusted address when it applies it.
    setTimeout(() => list.includes(a) && bans.liftOverlapping(where), APPLIES_AFTER);
    audit('trusted_address.add', target, until(ends_at));
    return ok(view(a));
  }

  function effect(typed) {
    const where = parseAddress(typed.trim());
    const no = addressRefusal(where);
    if (no) return no;
    const lifts = bans.current().filter((b) => overlaps(b.where, where)).map((b) => ({ ...bans.shown(b), wider: !covers(where, b.where) }));
    return ok({ address: addressText(where), lifts });
  }

  function change(action, id, b, mayExtend) {
    const a = current().find((x) => x.id === +id);
    if (!a) return gone(action, id);
    const { refusal, note, ends_at } = read(b);
    if (refusal) return refused(action, a.address, refusal);
    if (!mayExtend && a.ends_at && (!ends_at || Date.parse(ends_at) > Date.parse(a.ends_at))) {
      return refused(action, a.address, fail(409, 'later_end', 'a later end, or none, is a change of its own: it asks to confirm your identity'));
    }
    const changes = [note !== a.note && 'note', ends_at !== a.ends_at && until(ends_at)].filter(Boolean);
    Object.assign(a, { note, ends_at, updated_at: at(0) });
    audit(action, a.address, changes.join(', '));
    return ok({ address: a.address });
  }

  function remove(id) {
    const a = current().find((x) => x.id === +id);
    if (!a) return gone('trusted_address.remove', id);
    list = list.filter((x) => x !== a);
    audit('trusted_address.remove', a.address);
    return ok({ address: a.address });
  }

  const PATH = '/api/crowdsec/trusted-addresses';
  return {
    current,
    applied: () => current().filter((a) => a.appliedAt <= Date.now()),
    routes: [
      ['GET', PATH, () => ok({ addresses: current().map(view), outside, problem: '' })],
      ['POST', PATH, (p, b) => unconfirmed() ?? add(b)],
      ['GET', `${PATH}/current`, () => ok({ address: visitor, proposed: visitor })],
      ['GET', `${PATH}/effect`, (p, b, q) => effect(q.get('address') ?? '')],
      ['PUT', `${PATH}/{id}`, (p, b) => change('trusted_address.update', p.id, b, false)],
      ['PUT', `${PATH}/{id}/extend`, (p, b) => unconfirmed() ?? change('trusted_address.extend', p.id, b, true)],
      ['DELETE', `${PATH}/{id}`, (p) => remove(p.id)],
    ],
  };
}
