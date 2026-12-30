// The live logs of the demo: the answers of internal/api/live_logs.go, from the
// sample lines of a container and new ones made up while it runs.

const TURN = 60_000; // ms
const GROUPS = 200; // ms between two groups of lines, as in internal/livelogs
const GROUP_LINES = 500;
const FIRST_LINES = 500;
const KEPT = 10_000; // lines, by container: the oldest leave

// One that writes a lot, and has for a while: ms between two of its lines.
const TALKATIVE = { jellyseerr: 125 };
const BEFORE = 7000; // lines it wrote already

const wait = (ms, signal) =>
  new Promise((resolve) => {
    const timer = setTimeout(resolve, ms);
    signal?.addEventListener('abort', () => { clearTimeout(timer); resolve(); }, { once: true });
  });

const sent = (id, event, data) => `id: ${id}\nevent: ${event}\ndata: ${JSON.stringify(data)}\n\n`;

const COLORS = ['black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white'];

// shown is a line as a container wrote it: on its error output after "stderr: ", with
// the codes of the basic colours, bold and reset. internal/livelogs/colours.go knows
// all the others.
function shown(raw) {
  const output = raw.startsWith('stderr: ') ? 'stderr' : 'stdout';
  let text = '';
  let look = {};
  const styles = [];
  for (const [, code, part] of raw.replace(/^stderr: /, '').matchAll(/(?:\x1b\[(\d+)m)?([^\x1b]*)/g)) {
    const n = Number(code);
    if (n === 0) look = {};
    else if (n === 1) look = { ...look, bold: true };
    else if (n >= 90) look = { ...look, color: `bright-${COLORS[n - 90]}` };
    else if (n >= 30) look = { ...look, color: COLORS[n - 30] };
    if (part && (look.color || look.bold)) styles.push({ from: text.length, to: text.length + part.length, ...look });
    text += part;
  }
  return { output, text, ...(styles.length && { styles }) };
}

// What "Docker" keeps, by container: every view of it reads the same lines.
const logs = new Map();

// What happened to the containers, by name: { at, what }, the oldest first.
const marks = new Map();

// happened says that a container stopped, started or was replaced: "stopped",
// "started" or "replaced". A new container has a log of its own, and replaces
// none when there was no other.
export function happened(name, ...whats) {
  const now = Date.now();
  const first = !marks.has(name) && !logs.has(name);
  if (!marks.has(name)) marks.set(name, []);
  whats.forEach((what, i) => marks.get(name).push({ what: first && what === 'replaced' ? 'started' : what, at: new Date(now + i).toISOString() }));
  const lines = [{ at: new Date(now + whats.length).toISOString(), ...shown(`${name}: started`) }];
  if (whats.includes('replaced')) logs.set(name, { lines, requests: 0, next: now + 500 });
}

// request is what a container says of a request: one in ten fails.
const request = (name, n) => {
  const said = `${name}: request ${n} answered in ${2 + Math.floor(Math.random() * 40)} ms`;
  return n % 10 ? said : `stderr: ${said} \x1b[1m\x1b[31mERROR\x1b[0m \x1b[90mno answer from the database\x1b[0m`;
};

// written gives the lines of a container up to now: { at, output, text, styles }.
function written(c, samples) {
  const now = Date.now();
  const every = TALKATIVE[c.name];
  const pause = () => every ?? 1500 + Math.random() * 1500;
  let log = logs.get(c.name);
  if (!log) {
    log = { lines: samples(c).split('\n').map((l) => ({ at: l.slice(0, l.indexOf(' ')), ...shown(l.slice(l.indexOf(' ') + 1)) })), requests: 0 };
    if (every) log.lines = [];
    log.next = every ? now - BEFORE * every : now + pause();
    logs.set(c.name, log);
  }
  if (c.state !== 'running') log.next = now + pause();
  for (; log.next <= now; log.next += pause()) {
    log.lines.push({ at: new Date(log.next).toISOString(), ...shown(request(c.name, ++log.requests)) });
  }
  if (log.lines.length > KEPT) log.lines = log.lines.slice(-KEPT);
  return log.lines;
}

// wholeLog is all that is kept of a container, as the file the server makes of it.
export const wholeLog = (c, samples) => written(c, samples).map(({ at, text }) => `${at} ${text}\n`).join('');

const byTime = (a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : 0);

// liveLog gives the text of one turn of a view. containers() are those it has now,
// and samples(c) the lines one has at first, each "time text", as the container
// wrote it (shown); position is the time the page has all before of, '' at first: here,
// no line comes late. first is how many lines a new view begins with, and container or
// service what is looked at, if it is not a stack.
export async function* liveLog(containers, samples, position, signal, { first = FIRST_LINES, container, service } = {}) {
  const over = Date.now() + TURN;
  let id = position;
  // Those the view has, or had: what happened to them shows even once they are gone.
  const known = new Map();
  const nothingRuns = () => !containers().some((c) => c.state !== 'exited');
  const about = (c) => ({ container: c.name, ...(c.service && { service: c.service }) });
  const markerOf = (c, { what, at }) => ({
    what, ...about(c), at, ...(what === 'stopped' && { exit_code: 0, ...(nothingRuns() && { nothing_runs: true }) }),
  });
  // rows are the lines written since, and what happened, by time.
  function rows(after) {
    for (const c of containers()) known.set(c.name, c);
    const lines = containers().flatMap((c) => written(c, samples).map((wrote) => ({ at: wrote.at, line: { ...about(c), ...wrote } })));
    const what = [...known.values()].flatMap((c) => (marks.get(c.name) ?? []).map((mark) => ({ at: mark.at, marker: markerOf(c, mark) })));
    return [...lines, ...what].filter(({ at }) => at > after).sort(byTime);
  }
  // send gives them in groups of lines, cut where something happened.
  function* send(list, now) {
    while (list.length) {
      const { at, marker } = list[0];
      const n = marker ? 1 : list.findIndex((row) => row.marker);
      const group = list.splice(0, Math.min(n < 0 ? list.length : n, GROUP_LINES));
      id = marker ? at : group.at(-1).at;
      yield marker ? sent(id, 'marker', marker) : sent(id, 'lines', group.map((row) => row.line));
    }
    if (now > id) id = now;
  }

  let now = new Date().toISOString();
  const found = containers();
  const begin = position ? rows(position) : rows('').filter((row) => row.line).slice(-first);
  if (!found.length) yield sent(id, 'marker', { what: 'absent', ...(container && { container }), ...(service && { service }), nothing_runs: true });
  else if (!begin[0]?.line) yield sent(id, 'lines', []);
  yield* send(begin, now);
  for (const c of found) {
    if (c.state === 'exited') yield sent(id, 'marker', markerOf(c, marks.get(c.name)?.findLast((m) => m.what === 'stopped') ?? { what: 'stopped' }));
  }
  while (Date.now() < over) {
    await wait(Math.min(GROUPS, over - Date.now()), signal);
    if (signal?.aborted) return;
    now = new Date().toISOString();
    yield* send(rows(id), now);
  }
  yield sent(id, 'end', {});
}
