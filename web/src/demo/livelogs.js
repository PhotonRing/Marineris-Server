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

// liveLog gives the text of one turn of a view. containers() are those it has now,
// and samples(c) the lines one has at first, each "time text", as the container wrote it (shown); position is the time
// of the last line the page has, '' at first: here, no line comes late. first is how
// many lines a new view begins with, and service the one looked at, if any.
export async function* liveLog(containers, samples, position, signal, { first = FIRST_LINES, service } = {}) {
  const line = (c) => ({ at, ...wrote }) => ({ container: c.name, ...(c.service && { service: c.service }), at, ...wrote });
  const all = () => containers().flatMap((c) => written(c, samples).map(line(c))).sort((a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : 0));
  const over = Date.now() + TURN;
  const start = all();
  let lines = position ? start.filter(({ at }) => at > position) : start.slice(-first);
  let id = position || new Date().toISOString();
  const send = (group) => {
    id = group.at(-1)?.at ?? id;
    return sent(id, 'lines', group);
  };
  const found = containers();
  const nothingRuns = !found.some((c) => c.state !== 'exited');
  if (found.length) yield send(lines.slice(0, GROUP_LINES));
  else yield sent(id, 'marker', { what: 'absent', ...(service && { service }), nothing_runs: true });
  for (let i = GROUP_LINES; i < lines.length; i += GROUP_LINES) yield send(lines.slice(i, i + GROUP_LINES));
  for (const c of found) {
    if (c.state === 'exited') yield sent(id, 'marker', { what: 'stopped', container: c.name, ...(c.service && { service: c.service }), exit_code: 0, ...(nothingRuns && { nothing_runs: true }) });
  }
  while (Date.now() < over) {
    await wait(Math.min(GROUPS, over - Date.now()), signal);
    if (signal?.aborted) return;
    lines = all().filter(({ at }) => at > id);
    if (lines.length) yield send(lines);
  }
  yield sent(id, 'end', {});
}
