// What the card of the Heartbeat says of its calls.

// What is known of a call that failed: the status of the answer, or why there was
// none, when that is known.
export const failureText = ({ status, why }) => why || (status ? `HTTP ${status}` : 'no answer');

// How the call made when an address is saved went.
export function firstCall({ ok, status, why }) {
  if (ok) return { ok, text: `The first call worked: the service answered HTTP ${status}.` };
  const saved = 'The address is saved, and called again every minute.';
  if (why) return { ok, text: `The first call was not made: ${why}. ${saved}` };
  return { ok, text: `The first call failed: ${status ? `the service answered HTTP ${status}` : 'no answer'}. ${saved}` };
}
