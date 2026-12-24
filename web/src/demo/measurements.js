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

export function serverMeasurements(period, now = Date.now()) {
  if (!Object.hasOwn(PERIODS, period)) return null;
  const { step, points, row } = PERIODS[period];
  const end = Math.round(now / 1000 / ROUND) * ROUND;
  const start = end - (end % step) - (points - 1) * step;
  // Marineris was restarted 40 minutes ago: two minutes without measurements.
  const measured = (t) => t <= end && (t < end - 2400 || t >= end - 2280);
  // A few moments of each row are enough.
  const rowAt = (at, t) => mean(range(t, t + row, Math.max(row / 5, ROUND)).filter(measured).map(at));
  const series = (at) => {
    const rows = range(start, end + 1, step).map((from) => range(from, from + step, Math.max(row, step / 24)).map((t) => rowAt(at, t)).filter((v) => v !== null));
    return {
      start: new Date(start * 1000).toISOString(),
      step,
      values: rows.map(mean),
      current: at(end),
      average: mean(rows.flat()),
      highest: rows.flat().reduce((a, b) => Math.max(a, b)),
    };
  };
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
