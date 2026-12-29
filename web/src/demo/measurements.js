// The history of the sample server, with the shape of the server's
// (internal/measurements): which service ran when, and what they used (usage.js).
import { DISKS, disksAt, limitOf, MEMORY_TOTAL, momentAt, usageOf } from './usage.js';

const ROUND = 10; // seconds

// Seconds between two points, how many there are, the seconds a row of the history
// covers (the highest value is that of a row), and those between the moments a row
// is made from: all of them over a day, a few further back.
const PERIODS = {
  '1h': { step: 10, points: 360, row: 10, grain: 10 },
  '24h': { step: 5 * 60, points: 288, row: 10, grain: 10 },
  '7d': { step: 30 * 60, points: 336, row: 60, grain: 60 },
  '90d': { step: 6 * 3600, points: 360, row: 15 * 60, grain: 450 },
};
export const knownPeriod = (period) => Object.hasOwn(PERIODS, period);

const [CPU, MEMORY, IN, OUT] = [0, 1, 2, 3];
const key = (stack, name) => `${stack}/${name}`;
// The service of a container, or itself when it has none.
const ownerOf = (c) => (c.stack && c.service ? [c.stack, c.service] : ['', c.name]);
const isUp = (c) => c.state === 'running';

// measurements follows the containers of the demo, as the rounds of the server do.
// db.before holds the services that ran until some time ago.
export function measurements(db) {
  // When each service ran, in seconds: { stack, name, as, from, until }. as is the
  // name it had first, which gives what it uses. The history of a deleted stack
  // (stack: null) only counts for the server.
  const lives = [];
  let version = 0; // of lives
  for (const { stack, name, until } of db.before) lives.push({ stack, name, as: stack ? key(stack, name) : name, from: 0, until: until / 1000 });
  observe(0);

  // observe notes what started or stopped since the last time.
  function observe(now = Date.now() / 1000) {
    const running = new Map(db.containers.filter(isUp).map((c) => [key(...ownerOf(c)), ownerOf(c)]));
    for (const life of lives) {
      if (life.until !== Infinity) continue;
      if (!running.delete(key(life.stack, life.name))) {
        life.until = now;
        version++;
      }
    }
    for (const [id, [stack, name]] of running) {
      const before = lives.findLast((l) => l.stack === stack && l.name === name);
      const from = Math.max(Math.floor(now / ROUND) * ROUND, before?.until ?? 0);
      lives.push({ stack, name, as: before?.as ?? (stack ? id : name), from, until: Infinity });
      version++;
    }
  }

  function forget(stack) {
    const now = Date.now() / 1000;
    for (const life of lives) if (life.stack === stack) Object.assign(life, { stack: null, until: Math.min(life.until, now) });
    version++;
  }
  function rename(from, to) {
    forget(to); // of a project made outside Marineris
    for (const life of lives) if (life.stack === from) life.stack = to;
  }

  // The moments of the last period asked for, and what each service used then.
  let last = {};
  function over(period, now = Date.now()) {
    const end = Math.round(now / 1000 / ROUND) * ROUND;
    if (last.period === period && last.end === end) return last;
    const { step, points, row, grain } = PERIODS[period];
    const start = end - (end % step) - (points - 1) * step;
    // Two times without measurements: the server was off before it last started,
    // and Marineris was restarted 40 minutes ago.
    const on = db.started / 1000;
    const missed = (t) => (t >= on - 6600 && t < on) || (t >= end - 2400 && t < end - 2280);
    const moments = [];
    for (let t = start + (grain === ROUND ? 0 : grain / 2); t <= end; t += grain) if (!missed(t)) moments.push(momentAt(t, grain));
    // The last round comes last, as precise over every period: it is the current value.
    if (moments.at(-1).t !== end || grain !== ROUND) moments.push(momentAt(end, ROUND));
    last = { period, now, start, end, step, points, row, moments, regular: grain === ROUND ? moments.length : moments.length - 1, used: new Map() };
    return last;
  }

  // What a service would use at each of these moments: four lists.
  function usedBy(span, as) {
    if (!span.used.has(as)) {
      const usage = usageOf(as);
      const lists = [CPU, MEMORY, IN, OUT].map(() => new Float64Array(span.moments.length));
      span.moments.forEach((at, i) => usage(at).forEach((value, figure) => (lists[figure][i] = value)));
      span.used.set(as, lists);
    }
    return span.used.get(as);
  }

  // series averages a list into rows, then into points. ran tells the moments that
  // count.
  function series({ start, end, step, points, row, moments, regular }, list, ran = () => true) {
    const values = Array(points).fill(null);
    const out = { start: new Date(start * 1000).toISOString(), step, values, current: null, average: null, highest: null };
    if (!list) return out;
    const at = moments.length - 1;
    if (ran(end)) out.current = list[at];
    let [all, count] = [0, 0];
    let [point, sum, n] = [0, 0, 0];
    let [slot, rowSum, rowCount] = [-1, 0, 0];
    const closeRow = () => {
      if (rowCount) out.highest = Math.max(out.highest ?? -Infinity, rowSum / rowCount);
      [rowSum, rowCount] = [0, 0];
    };
    const closePoint = () => {
      if (n) values[point] = sum / n;
      [all, count, sum, n] = [all + sum, count + n, 0, 0];
    };
    const add = (i) => {
      const { t } = moments[i];
      if (!ran(t)) return;
      const [toSlot, toPoint] = [Math.floor((t - start) / row), Math.floor((t - start) / step)];
      if (toSlot !== slot) closeRow();
      if (toPoint !== point) closePoint();
      [slot, point] = [toSlot, toPoint];
      sum += list[i];
      rowSum += list[i];
      n++;
      rowCount++;
    };
    for (let i = 0; i < regular; i++) add(i);
    // The row under way may have no other moment yet.
    if (regular === at && slot !== Math.floor((end - start) / row)) add(at);
    closeRow();
    closePoint();
    if (count) out.average = all / count;
    return out;
  }

  const during = (own) => (t) => own.some((l) => t >= l.from && t < l.until);
  const livesOf = (stack, name) => lives.filter((l) => l.stack === stack && l.name === name);

  function server(period) {
    const span = over(period);
    const { moments, now } = span;
    if (span.totalOf !== version) {
      const total = usedBy(span).map((list) => list.slice()); // what no service uses
      for (const { as, from, until } of lives) {
        const lists = usedBy(span, as);
        for (let i = 0; i < moments.length; i++) {
          const { t } = moments[i];
          if (t >= from && t < until) for (const figure of [CPU, MEMORY, IN, OUT]) total[figure][i] += lists[figure][i];
        }
      }
      Object.assign(span, { total, totalOf: version, disks: span.disks ?? moments.map((at) => disksAt(at, now / 1000)) });
    }
    const { total, disks } = span;
    return {
      cpu: series(span, total[CPU]),
      memory: series(span, total[MEMORY]),
      memory_total: MEMORY_TOTAL,
      network: { in: series(span, total[IN]), out: series(span, total[OUT]), container_only: false },
      disks: [
        { name: 'Data', used: series(span, disks.map((d) => d.data)), total: DISKS.data, with_data: false },
        { name: 'Backup', used: series(span, disks.map((d) => d.backup)), total: DISKS.backup, with_data: false },
      ],
    };
  }

  // What a container uses, with its service. elsewhere tells whose network it uses
  // instead of its own. All is empty when it never ran.
  function service([stack, name], elsewhere, period) {
    const span = over(period);
    const own = livesOf(stack, name);
    const lists = own.length ? usedBy(span, own[0].as) : [];
    const of = (list) => series(span, list, during(own));
    return {
      cpu: of(lists[CPU]),
      memory: of(lists[MEMORY]),
      memory_limit: own.length ? limitOf(own[0].as) : null,
      network: { in: of(elsewhere ? null : lists[IN]), out: of(elsewhere ? null : lists[OUT]), elsewhere },
    };
  }

  // What every service used: those that have figures over the period, and those that
  // run, by stack then name. Same answer as internal/measurements/services.go, but
  // for service_page.
  function services(period, elsewhereOf) {
    const known = new Map(lives.filter((l) => l.stack !== null).map((l) => [key(l.stack, l.name), [l.stack, l.name]]));
    const summed = ({ current, average, highest }) => ({ current, average, highest });
    const out = [];
    for (const [stack, name] of known.values()) {
      const own = db.containers.filter((c) => key(...ownerOf(c)) === key(stack, name)).sort((a, b) => isUp(b) - isUp(a) || (a.name < b.name ? -1 : 1));
      const running = own.some(isUp);
      const elsewhere = own.length ? elsewhereOf(own[0]) : null;
      const { cpu, memory, network } = service([stack, name], elsewhere, period);
      if (cpu.average === null && !running) continue;
      out.push({
        stack, name, container: own[0]?.name ?? '', running, system: !!own[0]?.system, cpu: summed(cpu), memory: summed(memory),
        network: { in: network.in.current, out: network.out.current, elsewhere },
      });
    }
    return out.sort((a, b) => (key(a.stack, a.name) < key(b.stack, b.name) ? -1 : 1));
  }

  // What the server uses at this instant, for the Hub's widgets.
  function present() {
    const t = Date.now() / 1000;
    const at = momentAt(t, ROUND);
    const total = usageOf()(at);
    for (const l of lives) if (t >= l.from && t < l.until) usageOf(l.as)(at).forEach((value, figure) => (total[figure] += value));
    return { cpu: total[CPU], memory: total[MEMORY], in: total[IN], out: total[OUT], disk: disksAt(at, t).data };
  }

  return { observe, forget, rename, server, service: (c, elsewhere, period) => service(ownerOf(c), elsewhere, period), services, present };
}
