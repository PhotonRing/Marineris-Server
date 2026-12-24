// Made-up measurements, with the shape of the server's (internal/measurements).
const GIB = 1024 ** 3;
const MIB = 1024 ** 2;
const ROUND = 10; // seconds
const DAY = 24 * 60; // minutes

// Seconds between two points, how many there are, and the seconds a row of the
// history covers: the highest value is that of a row.
const PERIODS = {
  '1h': { step: 10, points: 360, row: 10 },
  '24h': { step: 5 * 60, points: 288, row: 10 },
  '7d': { step: 30 * 60, points: 336, row: 60 },
  '90d': { step: 6 * 3600, points: 360, row: 15 * 60 },
};

// The same moment always has the same value.
const wave = (t, minutes, shift = 0) => Math.sin((t / (minutes * 60) + shift) * 2 * Math.PI);
const cpuAt = (t) => 12 + 3 * wave(t, DAY, 0.7) + 3 * wave(t, 23) + 2 * wave(t, 5.3, 0.2) + 1.2 * wave(t, 1.1, 0.7);
const memoryAt = (t) => (9.6 + 0.5 * wave(t, DAY, 0.6) + 0.3 * wave(t, 47) + 0.1 * wave(t, 7, 0.4)) * GIB;
const inAt = (t) => (1.9 + 0.9 * wave(t, 17) + 0.5 * wave(t, 3.1, 0.3)) * MIB;
const outAt = (t) => (0.7 + 0.3 * wave(t, 13, 0.5) + 0.2 * wave(t, 2.3)) * MIB;
const diskAt = (t) => (212 + 0.4 * wave(t, 180)) * GIB;
const backupAt = (t) => (1310 + 0.6 * wave(t, 240, 0.3)) * GIB;

const mean = (values) => (values.length ? values.reduce((a, b) => a + b, 0) / values.length : null);
const range = (from, to, step) => Array.from({ length: Math.max(Math.ceil((to - from) / step), 0) }, (_, i) => from + i * step);

// over gives what writes the series of a period, null for an unknown one. Nothing
// is measured before since.
function over(period, now, since = 0) {
  if (!Object.hasOwn(PERIODS, period)) return null;
  const { step, points, row } = PERIODS[period];
  const end = Math.round(now / 1000 / ROUND) * ROUND;
  const start = end - (end % step) - (points - 1) * step;
  // Marineris was restarted 40 minutes ago: two minutes without measurements.
  const first = Math.floor(since / 1000 / ROUND) * ROUND;
  const measured = (t) => t >= first && t <= end && (t < end - 2400 || t >= end - 2280);
  // A few moments of each row are enough.
  const rowAt = (at, t) => mean(range(t, t + row, Math.max(row / 5, ROUND)).filter(measured).map(at));
  return (at) => {
    const from = { start: new Date(start * 1000).toISOString(), step };
    if (!at) return { ...from, values: Array(points).fill(null), current: null, average: null, highest: null };
    const rows = range(start, end + 1, step).map((t) => range(t, t + step, Math.max(row, step / 24)).map((r) => rowAt(at, r)).filter((v) => v !== null));
    return {
      ...from,
      values: rows.map(mean),
      current: at(end),
      average: mean(rows.flat()),
      highest: rows.flat().reduce((a, b) => Math.max(a, b), null),
    };
  };
}

export function serverMeasurements(period, now = Date.now()) {
  const series = over(period, now);
  if (!series) return null;
  return {
    cpu: series(cpuAt),
    memory: series(memoryAt),
    memory_total: 32 * GIB,
    network: { in: series(inAt), out: series(outAt), container_only: false },
    disks: [
      { name: 'Data', used: series(diskAt), total: 480 * GIB, with_data: false },
      { name: 'Backup', used: series(backupAt), total: 1863 * GIB, with_data: false },
    ],
  };
}

// What some services use: percent of the whole server, bytes, and the memory
// limit of those that have one. The others use what their name gives.
const SERVICES = {
  'media/jellyfin': { cpu: 3.4, memory: 780 * MIB, limit: GIB },
  'media/jellyseerr': { cpu: 0.3, memory: 210 * MIB },
  // Marineris itself is light.
  'marineris/marineris': { cpu: 0.4, memory: 62 * MIB, limit: 512 * MIB },
  'marineris/caddy': { cpu: 0.2, memory: 48 * MIB },
  'home-assistant': { cpu: 1.1, memory: 420 * MIB },
  'photos/worker': { cpu: 2.2, memory: 640 * MIB },
  'monitoring/uptime-kuma': { cpu: 0.6, memory: 130 * MIB, limit: 512 * MIB },
};

function usual(service) {
  const n = [...service].reduce((sum, letter) => (sum * 31 + letter.charCodeAt(0)) % 997, 7);
  return { cpu: 0.05 + (n % 20) / 20, memory: (40 + (n % 300)) * MIB };
}

// serviceMeasurements are those of a service, by "stack/service", or of a
// container without one, by its name; empty when it was never measured. elsewhere
// tells whose network it uses instead of its own. A stack made in the demo has a
// history since then only.
export function serviceMeasurements(service, measured, elsewhere, period, since, now = Date.now()) {
  const series = over(period, now, since);
  if (!series) return null;
  const network = (at) => ({ in: series(at && ((t) => 4 * at(t))), out: series(at), elsewhere });
  if (!measured) return { cpu: series(null), memory: series(null), memory_limit: null, network: network(null) };
  const { cpu, memory, limit = null } = SERVICES[service] ?? usual(service);
  const shift = (cpu * 7) % 1;
  return {
    cpu: series((t) => cpu * (1 + 0.3 * wave(t, 19, shift) + 0.2 * wave(t, 4.1) + 0.1 * wave(t, 1.3, shift))),
    memory: series((t) => memory * (1 + 0.06 * wave(t, DAY, shift) + 0.04 * wave(t, 37, shift) + 0.01 * wave(t, 3))),
    memory_limit: limit,
    network: network(elsewhere ? null : (t) => cpu * 40 * 1024 * (1 + 0.4 * wave(t, 11, shift) + 0.3 * wave(t, 2.7) + 0.1 * wave(t, 0.9, shift))),
  };
}
