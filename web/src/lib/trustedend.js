// The end of a Trusted address: a day in the form, a moment for the API.

const two = (n) => String(n).padStart(2, '0');

// dayOf is the local day of a moment, as a date field holds it; '' for none.
export function dayOf(when) {
  if (!when) return '';
  const d = new Date(when);
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`;
}

export function dayIn(days, now = new Date()) {
  return dayOf(new Date(now.getFullYear(), now.getMonth(), now.getDate() + days));
}

// endFor is the end to save for a day: the last second of it, or `was` while
// its day has not changed. null for no end.
export function endFor(day, was = null) {
  if (!day) return null;
  if (day === dayOf(was)) return was;
  return new Date(`${day}T23:59:59`).toISOString();
}

// isLater tells whether going from one end to the other trusts for longer.
export function isLater(was, end) {
  if (!was) return false;
  return !end || new Date(end) > new Date(was);
}
