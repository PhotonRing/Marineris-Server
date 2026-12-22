// The Users' e-mail addresses in the static demo: same rules and messages as
// internal/store/emails.go and internal/api/people.go.
const ADDRESS = /^[A-Za-z0-9_+-]+(\.[A-Za-z0-9_+-]+)*@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$/;

const same = (a, b) => a.toLowerCase() === b.toLowerCase();

// Whether another User has u's address too: apps then get none for either.
export const emailShared = (users, u) => !!u.email && users.some((o) => o.id !== u.id && same(o.email, u.email));

// Why an address is refused, or ''. The one its User already has (current)
// stays accepted, shared or not.
export function emailError(address, { users, invites, current = '' }) {
  if (!address) return '';
  if (!ADDRESS.test(address)) return 'must be an e-mail address like name@example.com';
  if (same(address, current)) return '';
  if (users.some((u) => same(u.email, address))) return 'is already used by another User';
  if (invites.some((l) => l.kind === 'invite' && same(l.email, address))) return 'is reserved by a pending Invite';
  return '';
}
