// What a live log shows, apart from its component (LiveLog.svelte) and from the
// connection (followlog.js).
//
// A view has:
//   rows      what is on screen, the oldest first, each with a key of its own:
//             { kind: 'line', container, service, at, output, text, cut }
//             { kind: 'marker', what, container, service, at, exit_code }
//             { kind: 'skipped', lines }: lines is null when nobody knows
//   begun     the server has said what there is, even if it is nothing
//   stopped   nothing writes: the container does not run

// The most rows on screen: the oldest leave.
export const MOST_ROWS = 5000;

export const newView = () => ({ rows: [], begun: false, stopped: false, key: 0, stoppedNow: false });

const sameMarker = (a, b) => a.kind === 'marker' && a.what === b.what && a.container === b.container && a.at === b.at;

// received is the view once it has an event (followlog.js). The view it is given
// does not change.
export function received(view, { event, data }) {
  switch (event) {
    case 'lines':
      return add({ ...view, begun: true, stopped: view.stopped && !data.length }, data.map((one) => ({ ...one, kind: 'line' })));
    case 'marker': {
      const now = { ...view, begun: true, ...(data.what === 'stopped' && { stopped: true, stoppedNow: true }) };
      // Each turn says again what still holds.
      return view.rows.some((row) => sameMarker(row, data)) ? now : add(now, [{ ...data, kind: 'marker' }]);
    }
    case 'skipped':
      return add(view, [{ ...data, kind: 'skipped' }]);
    case 'end':
      // A turn that did not say that the container is stopped: it runs again.
      return { ...view, stopped: view.stoppedNow, stoppedNow: false };
    default:
      return view;
  }
}

function add(view, rows) {
  if (!rows.length) return view;
  const all = [...view.rows, ...rows.map((row, i) => ({ ...row, key: view.key + i }))];
  return { ...view, key: view.key + rows.length, rows: all.slice(-MOST_ROWS) };
}

// stateOf is the word that says what the view does. link: 'on', 'lost' or 'over'.
export function stateOf(view, link) {
  if (link === 'over') return '';
  if (link === 'lost') return 'Reconnecting';
  if (!view.begun) return 'Loading…';
  if (view.stopped) return 'Stopped';
  // One container, and nothing of it can be read.
  if (view.rows.length && view.rows.every((row) => row.what === 'unreadable')) return 'Not readable';
  return 'Live';
}

export function markerText({ what, container, exit_code }) {
  if (what === 'unreadable') return `The log of ${container} cannot be read: its logging driver (“none”, for example) keeps nothing that Docker can give back.`;
  if (what === 'stopped') return exit_code === undefined ? `${container} has not run yet.` : `${container} stopped, with exit code ${exit_code}.`;
  return `${container}: ${what}.`;
}

export const skippedText = ({ lines }) => (lines === null ? 'Lines are missing here.' : `${lines} ${lines === 1 ? 'line' : 'lines'} skipped.`);

// clock is the time of a line, in the time zone of the browser.
export function clock(at) {
  const d = new Date(at);
  return [d.getHours(), d.getMinutes(), d.getSeconds()].map((n) => String(n).padStart(2, '0')).join(':');
}
