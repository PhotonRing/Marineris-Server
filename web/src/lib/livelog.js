// What a live log shows, apart from its component (LiveLog.svelte) and from the
// connection (followlog.js). What is kept, waits and is counted: livelines.js.
//
// A view has:
//   rows      what is on screen, the oldest first, each with a key of its own:
//             { kind: 'line', container, service, at, output, text, cut }
//             { kind: 'marker', what, container, service, at, exit_code }
//             { kind: 'skipped', lines }: lines is null when nobody knows
//   begun     the server has said what there is, even if it is nothing
//   stopped   nothing writes: the container does not run
//   marked    the time of the last marker of each kind, by container
//   and the rest of livelines.js
import { arrive, noLines } from './livelines.js';

export const newView = () => ({ ...noLines(), begun: false, stopped: false, stoppedNow: false, marked: {} });

// received is the view once it has an event (followlog.js). The view it is given
// does not change.
export function received(view, { event, data }) {
  switch (event) {
    case 'lines':
      return arrive({ ...view, begun: true, stopped: view.stopped && !data.length }, data.map((one) => ({ ...one, kind: 'line' })));
    case 'marker': {
      const now = { ...view, begun: true, ...(data.what === 'stopped' && { stopped: true, stoppedNow: true }) };
      // Each turn says again what still holds, even once its row has left.
      const about = `${data.what} ${data.container}`;
      if (about in view.marked && view.marked[about] === data.at) return now;
      return arrive({ ...now, marked: { ...view.marked, [about]: data.at } }, [{ ...data, kind: 'marker' }]);
    }
    case 'skipped':
      return arrive(view, [{ ...data, kind: 'skipped' }]);
    case 'end':
      // A turn that did not say that the container is stopped: it runs again.
      return { ...view, stopped: view.stoppedNow, stoppedNow: false };
    default:
      return view;
  }
}

// stateOf is the word that says what the view does. link: 'on', 'lost' or 'over'.
export function stateOf(view, link) {
  if (link === 'over') return '';
  if (link === 'lost') return 'Reconnecting';
  if (!view.begun) return 'Loading…';
  if (view.paused) return 'Paused';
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

export const skippedText = ({ lines }) => (lines === null ? 'Lines are missing here.' : `${lines.toLocaleString('en')} ${lines === 1 ? 'line' : 'lines'} skipped.`);

// clock is the time of a line, in the time zone of the browser.
export function clock(at) {
  const d = new Date(at);
  return [d.getHours(), d.getMinutes(), d.getSeconds()].map((n) => String(n).padStart(2, '0')).join(':');
}
