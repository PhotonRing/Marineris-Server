// The certificates an Administrator should look at, out of what the API found
// at each host.
const SOON = 30; // days

// hasEnd: a host that serves no certificate has the zero time of the server.
export const hasEnd = (c) => new Date(c.not_after).getTime() > 0;

const end = (c) => (hasEnd(c) ? new Date(c.not_after).getTime() : -Infinity);

// certificatesToWatch gives the number of certificates that are fine, and the
// others: those with an error or near their end, the soonest end first. A host
// without a certificate comes before them all.
export function certificatesToWatch(certificates) {
  const watched = certificates.filter((c) => !c.ok || c.days_left < SOON);
  // Not a subtraction: two hosts may have no end.
  watched.sort((a, b) => (end(a) === end(b) ? a.host.localeCompare(b.host) : end(a) < end(b) ? -1 : 1));
  return { fine: certificates.length - watched.length, watched };
}
