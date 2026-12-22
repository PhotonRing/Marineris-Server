// Addresses and ranges in the static demo: same canonical form, rules and
// messages as internal/validate/addressrange.go, checked against the same cases.
export const NOT_AN_ADDRESS = 'must be an IP address (192.0.2.7) or a range (192.0.2.0/24)';

const V4 = /^(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(?:\.(?!$)|$)){4}$/;
const MAPPED = 0xffffn; // ::ffff:0:0/96, the IPv4 addresses written as IPv6

const v4Value = (s) => s.split('.').reduce((n, part) => (n << 8n) | BigInt(part), 0n);

// The browser reads and shortens IPv6 like Go does.
function shortV6(s) {
  const url = /^[0-9a-f:.]+$/i.test(s) && URL.parse(`http://[${s}]`);
  return url ? url.hostname.slice(1, -1) : '';
}

function v6Value(s) {
  const short = shortV6(s);
  if (!short) return null;
  const [head, tail] = short.split('::').map((half) => half.split(':').filter(Boolean));
  const groups = tail ? [...head, ...Array(8 - head.length - tail.length).fill('0'), ...tail] : head;
  return groups.reduce((n, group) => (n << 16n) | BigInt(`0x${group}`), 0n);
}

// parseAddress reads an address or a range, in any form: { size: 32 or 128,
// bits, value }, host bits cleared, or null.
export function parseAddress(s) {
  const [, typed, length] = s.match(/^([^/]*)(?:\/(0|[1-9]\d{0,2}))?$/) ?? [];
  if (typed === undefined) return null;
  let size = V4.test(typed) ? 32 : 128;
  let value = size === 32 ? v4Value(typed) : v6Value(typed);
  let bits = length === undefined ? size : +length;
  if (value === null || bits > size) return null;
  if (size === 128 && bits >= 96 && value >> 32n === MAPPED) {
    size = 32;
    bits -= 96;
    value &= 0xffffffffn;
  }
  const host = BigInt(size - bits);
  return { size, bits, value: (value >> host) << host };
}

export const isRange = (r) => r.bits < r.size;

export function addressText({ size, bits, value }) {
  const parts = (n, width) => Array.from({ length: n }, (_, i) => (value >> BigInt((n - 1 - i) * width)) & ((1n << BigInt(width)) - 1n));
  const address = size === 32 ? parts(4, 8).join('.') : shortV6(parts(8, 16).map((g) => g.toString(16)).join(':'));
  return bits < size ? `${address}/${bits}` : address;
}

export function overlaps(a, b) {
  const host = BigInt(a.size - Math.min(a.bits, b.bits));
  return a.size === b.size && a.value >> host === b.value >> host;
}

// covers tells whether every address of b belongs to a.
export const covers = (a, b) => overlaps(a, b) && a.bits <= b.bits;

// tooWide: why a range is too wide to be banned or trusted, or ''.
export function tooWide(r) {
  if (r.size === 32) return r.bits < 16 ? 'is too wide: at most a /16' : '';
  if (r.bits < 32) return 'is too wide: at most a /32 for IPv6';
  return overlaps(r, { size: 128, bits: 96, value: MAPPED << 32n }) ? 'holds IPv4 addresses written as IPv6: write it as an IPv4 range' : '';
}
