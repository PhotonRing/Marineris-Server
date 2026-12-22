// The special ranges that cannot be banned, in the static demo: same list and
// words as internal/validate/specialaddress.go, checked against the same cases.
import { overlaps, parseAddress } from './addresses.js';

const ranges = [
  ['10.0.0.0/8', 'private networks'],
  ['172.16.0.0/12', 'private networks'],
  ['192.168.0.0/16', 'private networks'],
  ['127.0.0.0/8', 'this server itself'],
  ['169.254.0.0/16', 'link-local addresses'],
  ['100.64.0.0/10', 'networks shared behind a provider or a VPN'],
  ['0.0.0.0/8', 'addresses without a host'],
  ['192.0.0.0/24', 'protocol assignments'],
  ['198.18.0.0/15', 'network tests'],
  ['224.0.0.0/4', 'multicast'],
  ['240.0.0.0/4', 'reserved addresses'],
  ['::1/128', 'this server itself'],
  ['::/128', 'addresses without a host'],
  ['fc00::/7', 'private networks'],
  ['fe80::/10', 'link-local addresses'],
  ['ff00::/8', 'multicast'],
  ['::/3', 'addresses not used on the internet'],
  ['4000::/2', 'addresses not used on the internet'],
  ['8000::/1', 'addresses not used on the internet'],
].map(([range, use]) => ({ where: parseAddress(range), text: `${range} (${use})` }));

// special names the special range that r overlaps, with its use, or ''.
export const special = (r) => ranges.find((s) => overlaps(s.where, r))?.text ?? '';
