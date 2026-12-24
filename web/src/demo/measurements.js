// Made-up measurements, with the shape of the server's (internal/measurements).
const GIB = 1024 ** 3;
const STEP = 10; // seconds

// The same moment always has the same value.
const wave = (t, minutes, shift = 0) => Math.sin((t / (minutes * 60) + shift) * 2 * Math.PI);
const cpuAt = (t) => 9 + 3 * wave(t, 23) + 2 * wave(t, 5.3, 0.2) + 1.2 * wave(t, 1.1, 0.7);
const memoryAt = (t) => (9.6 + 0.3 * wave(t, 47) + 0.1 * wave(t, 7, 0.4)) * GIB;
const MIB = 1024 ** 2;
const inAt = (t) => (1.9 + 0.9 * wave(t, 17) + 0.5 * wave(t, 3.1, 0.3)) * MIB;
const outAt = (t) => (0.7 + 0.3 * wave(t, 13, 0.5) + 0.2 * wave(t, 2.3)) * MIB;
const diskAt = (t) => (212 + 0.4 * wave(t, 180)) * GIB;

export function serverMeasurements(period, now = Date.now()) {
  if (period !== '1h') return null;
  const points = 360;
  const start = (Math.round(now / 1000 / STEP) - points + 1) * STEP;
  // Marineris was restarted 40 minutes ago: two minutes without measurements.
  const missing = (i) => i >= 120 && i < 132;
  const series = (at) => ({
    start: new Date(start * 1000).toISOString(),
    step: STEP,
    values: Array.from({ length: points }, (_, i) => (missing(i) ? null : at(start + i * STEP))),
  });
  return {
    cpu: series(cpuAt),
    memory: series(memoryAt),
    memory_total: 32 * GIB,
    network: { in: series(inAt), out: series(outAt), container_only: false },
    disks: [{ name: 'Data', used: series(diskAt), total: 480 * GIB }],
  };
}
