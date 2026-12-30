// What a live log shows, apart from its component (LiveLog.svelte) and from the
// connection (followlog.js). What is kept, waits and is counted: livelines.js.
//
// A view has:
//   rows      what is on screen, the oldest first, each with a key of its own:
//             { kind: 'line', container, service, at, output, text, styles, cut }
//             { kind: 'marker', what, container, service, at, exit_code, nothing_runs }
//             { kind: 'skipped', lines }: lines is null when nobody knows
//   begun     the server has said what there is, even if it is nothing
//   readable  the log of a container at least can be read
//   stopped   nothing writes: no container runs
//   absent    there was no container the last time: none yet, or it is gone
//   marked    the time of the last marker of each kind, by container
//   and the rest of livelines.js
import { arrive, noLines } from './livelines.js';

export const newView = () => ({ ...noLines(), begun: false, readable: false, stopped: false, stoppedNow: false, absent: false, marked: {} });

const STARTS = ['started', 'replaced'];

// received is the view once it has an event (followlog.js). The view it is given
// does not change.
export function received(view, { event, data }) {
  switch (event) {
    case 'lines':
      // Each turn begins with lines, even none, and then says whether all is stopped:
      // what a turn that was cut said no longer counts.
      return arrive({ ...view, begun: true, readable: true, absent: false, stopped: view.stopped && !data.length, stoppedNow: false }, data.map((one) => ({ ...one, kind: 'line' })));
    case 'marker': {
      const now = { ...view, begun: true, ...(data.nothing_runs && { stopped: true, stoppedNow: true }) };
      if (data.what === 'absent') return view.absent ? now : arrive({ ...now, absent: true }, [{ ...data, kind: 'marker' }]);
      // Each turn says again what still holds, even once its row has left.
      const about = `${data.what} ${data.container}`;
      if (about in view.marked && view.marked[about] === data.at) return now;
      const next = { ...now, marked: { ...view.marked, [about]: data.at } };
      if (STARTS.includes(data.what)) Object.assign(next, { stopped: false, stoppedNow: false, absent: false });
      return arrive(next, [{ ...data, kind: 'marker' }]);
    }
    case 'skipped':
      // Before all the rest: what a view begins with did not all fit. In a log that was
      // empty, it is only that its container writes fast.
      return arrive({ ...view, full: view.full || !view.begun }, [{ ...data, kind: 'skipped' }]);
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
  if (!view.readable && view.rows.some((row) => row.what === 'unreadable')) return 'Not readable';
  return 'Live';
}

export function markerText({ what, container, service, exit_code }) {
  if (what === 'absent' && container) return `${container} was removed, and its log with it: the lines above are gone once you leave this view. If a container with this name starts, its log comes here.`;
  if (what === 'absent') return `${service ? `The service ${service}` : 'This stack'} has no container: deploy the stack to create ${service ? 'it' : 'its containers'}. Its log then comes here.`;
  if (what === 'unreadable') return `The log of ${container} cannot be read: its logging driver (“none”, for example) keeps nothing that Docker can give back, or the log is damaged.`;
  if (what === 'stopped') return exit_code === undefined ? `${container} has not run yet.` : `${container} stopped, with exit code ${exit_code}.`;
  if (what === 'left_out') return `${container} is not shown: this server already reads as many logs as it can. Close a tab that shows logs, and its lines come here within a minute.`;
  if (what === 'replaced') return `${container} is a new container, in place of the one before. Docker no longer has the log of that one: its lines above are gone once you leave this view.`;
  return `${container} started.`;
}

export const skippedText = ({ lines }) => (lines === null ? 'Lines are missing here.' : `${lines.toLocaleString('en')} ${lines === 1 ? 'line' : 'lines'} skipped.`);

// speakerOf is the name in front of a line, in a view of several containers. who is
// 'service', 'container', or '' for none. Compose puts the stack in front of the
// names it gives, which says nothing here: "shop-worker-2" is "worker-2".
export function speakerOf({ container, service }, who) {
  if (!who) return '';
  if (who === 'service' && service) return service;
  const at = service ? container.lastIndexOf(`-${service}-`) : -1;
  return at < 0 ? container : container.slice(at + 1);
}

// clock is the time of a line, in the time zone of the browser.
export function clock(at) {
  const d = new Date(at);
  return [d.getHours(), d.getMinutes(), d.getSeconds()].map((n) => String(n).padStart(2, '0')).join(':');
}
