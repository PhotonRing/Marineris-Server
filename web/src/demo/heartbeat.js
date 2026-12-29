// The Heartbeat in the static demo: same answers as internal/api/heartbeat.go.
// Nothing is called: every call works.
import { addressError, localAddressError, placeOf } from './webhooks.js';

export function heartbeatRoutes({ db, ok, fail, notFound, audit, unconfirmed }) {
  db.heartbeat ??= null; // { address, place, since }, called every minute since then
  const isOwner = () => !!db.session?.rights?.owner;
  const hostOf = ({ address }) => new URL(address).host;
  const onLocal = (place) => place === 'local';

  const lastCall = (since) => new Date(Date.now() - ((Date.now() - since) % 60000)).toISOString();

  function view() {
    const off = { on: false, scheme: '', host: '', place: '', last_success_at: null, last_failure: null, watching: true };
    if (!db.heartbeat) return off;
    const { address, place, since } = db.heartbeat;
    return { ...off, on: true, scheme: new URL(address).protocol.slice(0, -1), host: hostOf(db.heartbeat), place, last_success_at: lastCall(since) };
  }

  // Like heartbeatDiff.
  function changes(from, to) {
    if (!from) return `on: ${hostOf(to)}${onLocal(to.place) ? '; on the local network' : ''}`;
    const [was, host] = [hostOf(from), hostOf(to)];
    return [
      was === host ? host : `${was} → ${host}`,
      ...(from.address === to.address ? [] : ['address changed']),
      ...(!onLocal(from.place) && onLocal(to.place) ? ['now on the local network'] : []),
      ...(onLocal(from.place) && !onLocal(to.place) ? ['no longer on the local network'] : []),
    ].join('; ');
  }

  return [
    ['GET', '/api/alerts/heartbeat', () => ok(view())],
    ['PUT', '/api/alerts/heartbeat', (p, b) => {
      const stepUp = unconfirmed();
      if (stepUp) return stepUp;
      const local = !!b.local;
      if ((local || onLocal(db.heartbeat?.place)) && !isOwner()) return fail(403, 'not_allowed', 'only the Owner adds or changes a Heartbeat on the local network');
      const address = (b.address || '').trim();
      const malformed = local ? localAddressError(address) : addressError(address);
      const { place, wrong } = malformed ? { wrong: malformed } : placeOf(db, address, local, { routesRefused: true });
      if (wrong) return fail(400, 'invalid', `address: ${wrong}`, { field: 'address' });
      const next = { address, place, since: Date.now() - 80 }; // the first call took a moment
      audit('alert.heartbeat', '', changes(db.heartbeat, next));
      db.heartbeat = next;
      return ok({ ...view(), call: { ok: true, status: 200 } });
    }],
    ['DELETE', '/api/alerts/heartbeat', () => {
      const stepUp = unconfirmed();
      if (stepUp) return stepUp;
      if (!db.heartbeat) return notFound();
      audit('alert.heartbeat', '', `off: ${hostOf(db.heartbeat)}`);
      db.heartbeat = null;
      return ok(view());
    }],
  ];
}
