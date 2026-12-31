// The live logs of the demo: the answers of internal/api/live_logs.go, from what the
// apps of the sample server would write (logscripts.js). Nothing runs by itself: the
// logs catch up with the present time when someone looks at one.
import { scriptOf } from './logscripts.js';

const TURN = 60_000; // ms
const GROUPS = 200; // ms between two groups of lines, as in internal/livelogs
const GROUP_LINES = 200; // past it, lines are skipped. The server lets a burst through
const FIRST_LINES = 500;
const MOST_LINES = 5000; // given at once to a view that comes back
const KEPT = 10_000; // lines, by container: the oldest leave
const MARKS = 100; // by container

// The scanner restarts in a loop: Docker waits a minute between two tries.
const TRY = 6000; // ms
const WAIT = 60_000;
const LAST_TRY = 25_000; // before the page loaded, as its status says (data.js)

const RESTART = 700; // ms from the end of a container to the start of the next one

const wait = (ms, signal) =>
  new Promise((resolve) => {
    const done = () => {
      clearTimeout(timer);
      signal?.removeEventListener('abort', done);
      resolve();
    };
    const timer = setTimeout(done, ms);
    signal?.addEventListener('abort', done, { once: true });
  });

// Whether a container was stopped, or never started.
const isDown = (c) => ['exited', 'created'].includes(c.state);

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

// The times are written as Docker does, to the nanosecond: no two are the same, and
// they compare as texts.
const nano = (ms, more = 0) => `${new Date(ms).toISOString().slice(0, -1)}${String(more).padStart(6, '0')}Z`;
const last = { ms: 0, more: 0 };
function stamp(ms) {
  ms = Math.floor(ms); // a pace drawn at random falls between two
  last.more = ms === last.ms ? last.more + 1 : 1;
  last.ms = ms;
  return nano(ms, last.more);
}

const byTime = (a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : 0);

// after gives the end of a list that is in the order of time: what follows at.
function after(list, at) {
  let from = list.length;
  while (from > 0 && list[from - 1].at > at) from -= 1;
  return list.slice(from);
}

// thinned keeps the newest lines of a group. Those that leave are of the containers that
// have the most, so that a quiet one is still heard.
function thinned(rows, most) {
  const all = new Map();
  for (const { line } of rows) if (line) all.set(line.container, (all.get(line.container) ?? 0) + 1);
  const sum = (level) => [...all.values()].reduce((lines, n) => lines + Math.min(n, level), 0);
  if (sum(Infinity) <= most) return { rows, skipped: 0 };
  let level = most;
  while (sum(level) > most) level -= 1;
  const kept = rows.filter(({ line }) => {
    if (!line) return true;
    const left = all.get(line.container);
    all.set(line.container, left - 1);
    return left <= level;
  });
  return { rows: kept, skipped: rows.length - kept.length };
}

// logsOf gives the logs of the containers of db. unreadable(c) tells whether Docker
// keeps nothing of one.
export function logsOf(db, unreadable) {
  const loaded = Date.now();
  // What "Docker" keeps, by container: { lines, soon, next, app, script, broken }. lines are
  // { at, raw }; soon is what will happen at a time, in order: [time, what to do];
  // next is when its script goes on.
  const logs = new Map();
  // What happened to the containers, by name: { at, what }, the oldest first. They
  // remain once the container is gone.
  const marks = new Map();

  function mark(c, t, what, more) {
    if (!marks.has(c.name)) marks.set(c.name, []);
    const all = marks.get(c.name);
    all.push({ what, at: stamp(t), ...more });
    if (all.length > MARKS) all.shift();
  }

  function write(log, t, lines) {
    for (const raw of [lines ?? []].flat()) log.lines.push({ at: stamp(t), raw });
    if (log.lines.length > 1.1 * KEPT) {
      log.lines = log.lines.slice(-KEPT);
      log.left = true;
    }
  }

  const said = (line, app, t) => (typeof line === 'function' ? line(app, t) : line);
  const gapOf = ({ script: { gap = Infinity }, app }, t) => (typeof gap === 'function' ? gap(app, t) : gap);

  // plan makes a container write lines from a time on, [ms after the one before, line],
  // and gives the time of the last one.
  function plan(log, t, lines) {
    for (const [ms, line] of lines) {
      t += ms;
      log.soon.push([t, (now) => write(log, now, said(line, log.app, now))]);
    }
    return t;
  }

  const upSince = (c) => db.restarted[c.name] ?? c.created * 1000;
  // Those that were stopped before the page loaded.
  const stoppedAt = (c) => db.before.find((b) => b.name === (c.stack ? c.service : c.name) && b.stack === c.stack)?.until ?? loaded;

  function newLog(c) {
    const peers = (service) => db.containers.filter((x) => x.stack === c.stack && x.service === service && x.state === 'running');
    const app = {
      n: 0,
      number: Number(/-(\d+)$/.exec(c.name)?.[1] ?? 1),
      peer: (service) => peers(service).length > 0,
      tell: (service, line) => peers(service).forEach((x) => logs.has(x) && !logs.get(x).soon.length && write(logs.get(x), last.ms, line)),
      ran: (name, t) => {
        const x = db.containers.find((one) => one.name === name);
        return !!x && (x.state === 'running' || (!marks.get(name)?.length && t < stoppedAt(x)));
      },
    };
    const log = { app, script: scriptOf(c.image), lines: [], soon: [], next: Infinity, audited: 0 };
    logs.set(c, log);
    return log;
  }

  // begin gives a container of the sample data the log it had when the page loaded.
  function begin(c) {
    const log = newLog(c);
    const { starts, tries, past = Infinity, idle } = log.script;
    if (c.state === 'restarting' && tries) {
      const looping = loaded - stoppedAt(c);
      log.next = loaded - LAST_TRY - TRY - (WAIT + TRY) * Math.floor(looping / (WAIT + TRY));
      return;
    }
    if (c.state === 'created') return;
    const since = upSince(c);
    const from = Math.max(since, loaded - past);
    const started = from === since || idle ? plan(log, since, starts) : from;
    if (c.state === 'exited') {
      const end = Math.max(started, stoppedAt(c));
      log.soon.push([end, (t) => write(log, t, (log.script.stops ?? []).map((line) => said(line, log.app, t)))], [end, (t) => mark(c, t, 'stopped', { exit_code: 0 })]);
      return;
    }
    const first = Math.max(from, started);
    log.next = first + (first === from ? 0 : gapOf(log, first));
  }

  // tryAgain is one more start of a container that restarts in a loop.
  function tryAgain(c, log, t) {
    log.soon.push([t, (now) => mark(c, now, 'started')]);
    const end = plan(log, t, log.script.tries);
    log.soon.push([end, (now) => mark(c, now, 'stopped', { exit_code: 1 })]);
    log.next = t + TRY + WAIT;
  }

  // Those of a page that was hidden for long: only the newest lines are made.
  function catchUp(log, now) {
    if (!Number.isFinite(log.next)) return;
    // The first gap can be a part of one only: until a fixed time of the clock.
    const gap = gapOf(log, log.next + gapOf(log, log.next));
    const steps = Math.floor((now - log.next) / gap - KEPT / (log.script.atOnce ?? 1));
    if (steps <= 0) return;
    log.next += steps * gap;
    log.app.n += steps;
    Object.assign(log, { lines: [], left: true });
  }

  // play makes all that the containers wrote up to now, in the order of time.
  function play(now) {
    for (const c of logs.keys()) if (!db.containers.includes(c)) logs.delete(c);
    for (const c of db.containers) if (!logs.has(c)) begin(c);
    for (const [c, log] of logs) {
      if (!log.script.audited || c.state !== 'running') continue;
      const news = db.audit.filter((entry) => entry.id > log.audited && Date.parse(entry.at) >= upSince(c)).reverse();
      for (const entry of news) log.soon.push([Date.parse(entry.at), (t) => write(log, t, log.script.audited(entry)(log.app, t))]);
      log.soon.sort((a, b) => a[0] - b[0]);
      log.audited = db.audit[0]?.id ?? 0;
    }
    for (const log of logs.values()) catchUp(log, now);
    for (;;) {
      let [first, when, c] = [null, Infinity, null];
      for (const [one, log] of logs) {
        const t = Math.min(log.soon[0]?.[0] ?? Infinity, isDown(one) ? Infinity : log.next);
        if (t < when) [first, when, c] = [log, t, one];
      }
      if (when > now) return;
      if (first.soon[0]?.[0] === when) first.soon.shift()[1](when);
      else if (c.state === 'restarting' && first.script.tries) tryAgain(c, first, when);
      else {
        last.ms === when || stamp(when); // what it makes another one write is of that time
        write(first, when, first.script.writes(first.app, when));
        first.next = when + gapOf(first, when);
      }
    }
  }

  // happens is called before a container stops, starts, restarts or is replaced:
  // "stop", "start", "restart", "replace", or "create" for one that replaces it and
  // does not start. broken: what replaces it does not work.
  // A new container has a log of its own, and replaces none when there was no other.
  function happens(c, what, { broken = false } = {}) {
    const now = Date.now();
    const isNew = !logs.has(c) && !db.containers.includes(c);
    play(now);
    const ran = !isNew && !isDown(c);
    const log = logs.get(c) ?? newLog(c);
    // What it was about to do is done at once, or never for one that has yet to start again.
    const waiting = c.state === 'restarting' && marks.get(c.name)?.at(-1)?.what === 'stopped';
    if (c.state !== 'restarting') for (const [, does] of log.soon) does(now);
    log.soon = [];
    if (ran && what === 'start') return;
    if (ran && !waiting) {
      if (c.state === 'running' && !log.broken) for (const line of log.script.stops ?? []) write(log, now, said(line, log.app, now));
      mark(c, now, 'stopped', { exit_code: c.state === 'restarting' || log.broken ? 1 : 0 });
    }
    log.broken = broken;
    log.app.n = 0;
    log.next = Infinity;
    if (what === 'create') Object.assign(log, { script: scriptOf(c.image), lines: [], left: false });
    if (['stop', 'create'].includes(what)) return;
    log.soon.push([now + (ran ? RESTART : 0), (t) => {
      if (what === 'replace') Object.assign(log, { script: scriptOf(c.image), lines: [], left: false });
      mark(c, t, what === 'replace' && marks.has(c.name) ? 'replaced' : 'started');
      const { starts, broken: fails } = log.script;
      const end = plan(log, t, (broken && fails) || starts);
      if (!broken) log.next = end + gapOf(log, end);
    }]);
  }

  const name = (c) => ({ container: c.name, ...(c.service && { service: c.service }) });

  // liveLog gives the text of one turn of a view. containers() are those it has now;
  // position is the time the page has all before of, '' at first: here, no line comes
  // late. first is how many lines a new view begins with, and container or service what
  // is looked at, if it is not a stack.
  async function* liveLog(containers, position, signal, { first = FIRST_LINES, container, service } = {}) {
    const over = Date.now() + TURN;
    let id = position;
    // Those the view has, or had: what happened to them shows even once they are gone.
    const known = new Map();
    const nothingRuns = () => !containers().some((c) => !isDown(c));
    const markerOf = (c, m) => ({ what: m.what, ...name(c), at: m.at, ...(m.what === 'stopped' && { exit_code: m.exit_code, ...(nothingRuns() && { nothing_runs: true }) }) });
    // rows are the lines written since, and what happened, by time.
    function rows(since, now = Date.now()) {
      play(now);
      const found = containers();
      for (const c of found) known.set(c.name, c);
      const lines = found.filter((c) => !unreadable(c)).flatMap((c) => after(logs.get(c).lines, since).map((wrote) => ({ at: wrote.at, line: { ...name(c), at: wrote.at, raw: wrote.raw } })));
      const what = [...known.values()].flatMap((c) => after(marks.get(c.name) ?? [], since).map((m) => ({ at: m.at, c, marker: markerOf(c, m) })));
      return [...lines, ...what].sort(byTime);
    }
    // send gives them in groups of lines, cut where something happened.
    function* send(list, now) {
      while (list.length) {
        const { at, marker, c } = list[0];
        const n = marker ? 1 : list.findIndex((row) => row.marker);
        const group = list.splice(0, Math.min(n < 0 ? list.length : n, FIRST_LINES));
        id = marker ? at : group.at(-1).at;
        yield marker ? sent(id, 'marker', marker) : sent(id, 'lines', group.map(({ line: { raw, ...line } }) => ({ ...line, ...shown(raw) })));
        if (marker && marker.what !== 'stopped' && unreadable(c)) yield sent(id, 'marker', { what: 'unreadable', ...name(c) });
      }
      if (now > id) id = now;
    }
    // some gives the newest rows, after how many lines were skipped: null when nobody
    // knows.
    function* some(list, most, now, hole = false) {
      const { rows: kept, skipped } = thinned(list, most);
      if (hole || skipped) yield sent(id, 'skipped', { lines: hole ? null : skipped });
      yield* send(kept, now);
    }

    let now = Date.now();
    const found = containers();
    if (!found.length) yield sent(id, 'marker', { what: 'absent', ...(container && { container }), ...(service && { service }), nothing_runs: true });
    if (position) {
      const missed = rows(position, now);
      const hole = found.some((c) => logs.get(c).left && logs.get(c).lines[0].at > position);
      if (found.some((c) => !unreadable(c)) && !missed[0]?.line) yield sent(id, 'lines', []);
      yield* some(missed, MOST_LINES, nano(now), hole);
    } else {
      const begin = rows('', now).filter((row) => row.line).slice(-first);
      if (!begin.length && found.some((c) => !unreadable(c))) yield sent(id, 'lines', []);
      yield* send(begin, nano(now));
    }
    for (const c of found) {
      const stopped = marks.get(c.name)?.at(-1);
      if (c.state !== 'running' && stopped?.what === 'stopped') yield sent(id, 'marker', markerOf(c, stopped));
      if (unreadable(c)) yield sent(id, 'marker', { what: 'unreadable', ...name(c) });
    }
    while (Date.now() < over) {
      await wait(Math.min(GROUPS, over - Date.now()), signal);
      if (signal?.aborted) return;
      now = Date.now();
      yield* some(rows(id, now), GROUP_LINES, nano(now));
    }
    yield sent(id, 'end', {});
  }

  return {
    happens,
    liveLog,
    // Marks are by name.
    renamed(from, to) {
      if (!marks.has(from)) return;
      marks.set(to, marks.get(from));
      marks.delete(from);
    },
    // wholeLog is all that is kept of a container, as the file the server makes of it.
    wholeLog(c) {
      play(Date.now());
      return logs.get(c).lines.map(({ at, raw }) => `${at} ${shown(raw).text}\n`).join('');
    },
    // statusOf is what Docker says of a container that restarts in a loop.
    statusOf(c) {
      const seconds = Math.floor(((Date.now() - loaded + LAST_TRY) % (WAIT + TRY)) / 1000);
      return `Restarting (1) ${seconds < 1 ? 'Less than a second' : seconds === 1 ? '1 second' : seconds < 60 ? `${seconds} seconds` : 'About a minute'} ago`;
    },
  };
}
