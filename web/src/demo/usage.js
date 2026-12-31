// What the sample server and its services use at any moment, made up: a family
// that watches films in the evening, a backup at 03:30 every night, photos sorted
// on Sundays. The same moment always gives the same figures.
const KIB = 1024;
const MIB = 1024 ** 2;
const GIB = 1024 ** 3;
const HOUR = 3600;
const DAY = 24 * HOUR;

export const MEMORY_TOTAL = 32 * GIB;
export const PROCESSORS = 8;

// hash gives a number from 0 to 1 for a whole one, always the same.
function hash(n, seed) {
  let h = Math.imul(n ^ Math.imul(seed, 0x9e3779b1), 0x85ebca77);
  h = Math.imul(h ^ (h >>> 15), 0xc2b2ae3d);
  h = Math.imul(h ^ (h >>> 13), 0x27d4eb2f);
  return ((h ^ (h >>> 16)) >>> 0) / 2 ** 32;
}

const smooth = (x) => (x <= 0 ? 0 : x >= 1 ? 1 : x * x * (3 - 2 * x));

// noise wanders between -1 and 1, turning about every so many seconds. What turns
// too fast for moments that far apart (grain, in seconds) averages to nothing.
function noise(at, seconds, seed) {
  if (seconds < 2 * at.grain) return 0;
  const n = Math.floor(at.t / seconds);
  const from = hash(n, seed);
  return 2 * (from + (hash(n + 1, seed) - from) * smooth(at.t / seconds - n)) - 1;
}

// during is 1 between two hours of the day, 0 outside, with short slopes.
const during = (hour, from, to, slope = 0.05) => Math.min(smooth((hour - from) / slope + 1), smooth((to - hour) / slope + 1));

const zones = new Map(); // seconds to add to have the local time, by day
function zoneAt(t) {
  const day = Math.floor(t / DAY);
  if (!zones.has(day)) zones.set(day, -60 * new Date(day * DAY * 1000).getTimezoneOffset());
  return zones.get(day);
}

// momentAt is what everything uses at a time (in seconds) depends on. grain is the
// time between two moments looked at.
export function momentAt(t, grain) {
  const local = t + zoneAt(t);
  const day = Math.floor(local / DAY);
  const hour = (local - day * DAY) / HOUR;
  const weekday = (day + 4) % 7; // 0 on Sundays: day 0 was a Thursday
  const film = 19.5 + 1.5 * hash(day, 1);
  return {
    t, grain, hour,
    awake: during(hour, 8, 22, 3),
    film: hash(day, 2) < 0.15 ? 0 : during(hour, film, film + 1.6 + 1.2 * hash(day, 3)),
    matinee: weekday === 0 || weekday === 6 ? during(hour, 15, 16.2 + hash(day, 4)) : 0,
    cartoon: during(hour, 17, 17.6 + 0.5 * hash(day, 5)),
    backup: during(hour, 3.5, 4.1 + 0.4 * hash(day, 6)),
    photos: weekday === 0 ? during(hour, 13, 18) : 0,
    // Its memory grows until it is done.
    photosMemory: weekday === 0 && hour > 13 && hour < 18.05 ? ((hour - 13) / 5) * (7 + 3 * hash(day, 7)) * GIB * during(hour, 13, 18) : 0,
  };
}

// Percent of the whole server, bytes, bytes per second sent, and the memory limit
// of those that have one. more adds what comes at some hours: processor, memory,
// received, sent.
const playing = (at) => Math.max(at.film, at.matinee);
const streamed = (at) => playing(at) * (1.1 + 0.25 * noise(at, 90, 11) + 0.15 * noise(at, 900, 12)) * MIB;
const SERVICES = {
  'media/jellyfin': {
    cpu: 0.6, memory: 610 * MIB, out: 6 * KIB, limit: GIB,
    more: (at) => [playing(at) * (14 + 3 * noise(at, 40, 13) + 2 * noise(at, 600, 14)), playing(at) * 270 * MIB, streamed(at) * 0.02, streamed(at)],
  },
  'media/plex': { cpu: 0.7, memory: 910 * MIB, out: 9 * KIB, more: (at) => [at.cartoon * 9, 0, 0, at.cartoon * 700 * KIB] }, // removed since (data.js)
  'media/jellyseerr': { cpu: 0.2, memory: 210 * MIB, out: 3 * KIB },
  'monitoring/uptime-kuma': { cpu: 0.4, memory: 130 * MIB, out: 5 * KIB, limit: 512 * MIB },
  'devices/probe': { cpu: 0.3, memory: 18 * MIB, out: 2 * KIB },
  'backup/restic': { cpu: 0.02, memory: 24 * MIB, out: 20, more: (at) => [at.backup * (17 + 3 * noise(at, 120, 15)), at.backup * 1100 * MIB, 0, 0] },
  'documents/paperless': { cpu: 0.7, memory: 640 * MIB, out: 6 * KIB },
  'documents/database': { cpu: 0.3, memory: 190 * MIB, out: 12 * KIB },
  'documents/scanner': { cpu: 0.1, memory: 72 * MIB, out: 1 * KIB },
  'music/navidrome': { cpu: 0.15, memory: 92 * MIB, out: 4 * KIB, limit: 512 * MIB },
  'music/audiobookshelf': { cpu: 0.12, memory: 148 * MIB, out: 2 * KIB },
  'cameras/frigate': { cpu: 2.1, memory: 700 * MIB, out: 90 * KIB, limit: GIB }, // does not run (data.js)
  'photos/worker': { cpu: 0.8, memory: 540 * MIB, out: 14 * KIB, more: (at) => [at.photos * (22 + 4 * noise(at, 200, 16)), at.photosMemory, at.photos * 900 * KIB, at.photos * 60 * KIB] },
  'home-assistant': { cpu: 1.1, memory: 420 * MIB, out: 0 }, // counted with the server's network
  whoami: { cpu: 0.02, memory: 8 * MIB, out: 40 },
  // Marineris itself is light. The films go through Caddy.
  'marineris/marineris': { cpu: 0.3, memory: 62 * MIB, out: 7 * KIB, limit: 512 * MIB },
  'marineris/caddy': { cpu: 0.2, memory: 48 * MIB, out: 14 * KIB, more: (at) => [playing(at) * 0.6, 0, streamed(at), streamed(at)] },
  'marineris/authelia': { cpu: 0.1, memory: 41 * MIB, out: 2 * KIB },
  'marineris/crowdsec': { cpu: 0.4, memory: 165 * MIB, out: 2 * KIB },
  'marineris/socket-proxy': { cpu: 0.1, memory: 14 * MIB, out: 9 * KIB },
};
// Linux, Docker, and home-assistant's traffic.
const HOST = { cpu: 1.4, memory: 1.7 * GIB, out: 45 * KIB, more: (at) => [at.backup * 3, 0, at.awake * 70 * KIB, 0] };

const seedOf = (name) => [...name].reduce((sum, letter) => (sum * 31 + letter.charCodeAt(0)) % 9973, 7);

// The others use what their name gives.
function usual(seed) {
  return { cpu: 0.05 + (seed % 20) / 40, memory: (40 + (seed % 300)) * MIB, out: (1 + (seed % 9)) * KIB };
}

export const limitOf = (service) => SERVICES[service]?.limit ?? null;

// usageOf gives what a service uses at a moment, by "stack/service", or by its name
// for a container without one; without a name, what the server uses besides:
//   [processor, memory, received, sent]
export function usageOf(service) {
  const seed = service === undefined ? 1 : seedOf(service);
  const { cpu, memory, out, more } = service === undefined ? HOST : SERVICES[service] ?? usual(seed);
  return (at) => {
    const added = more ? more(at) : [0, 0, 0, 0];
    const traffic = out * (0.6 + 0.5 * at.awake + 0.3 * noise(at, 700, seed + 3) + 0.25 * noise(at, 50, seed + 4));
    return [
      cpu * (0.75 + 0.4 * at.awake + 0.15 * noise(at, 1500, seed) + 0.2 * noise(at, 240, seed + 1) + 0.25 * noise(at, 30, seed + 2)) + added[0],
      memory * (1 + 0.04 * noise(at, 9 * HOUR, seed + 5) + 0.02 * noise(at, 2400, seed + 6) + 0.004 * noise(at, 120, seed + 7)) + added[1],
      traffic * (1.4 + 0.3 * noise(at, 300, seed + 8)) + added[2],
      traffic + added[3],
    ];
  };
}

// The space used on the two disks. now is the present time: what they hold today
// does not depend on the date.
export function disksAt(at, now) {
  const today = momentAt(now, at.grain);
  const local = (m) => (m.t + zoneAt(m.t)) / DAY;
  const daysAgo = local(today) - local(at);
  // Each backup adds to the disk while it is made, and nothing else does.
  const nights = Math.floor(local(today)) - Math.floor(local(at));
  const saved = (m) => smooth((m.hour - 3.5) / 0.7);
  return {
    data: (212 - 0.35 * daysAgo + 1.6 * noise(at, 6 * DAY, 21) + 0.5 * noise(at, 11 * HOUR, 22)) * GIB,
    backup: (1696 - 7.2 * (nights + saved(today) - saved(at))) * GIB,
  };
}
// Since when the backup disk is that full (percent), in seconds.
export function backupFullSince(percent, now) {
  let t = now;
  while (disksAt(momentAt(t, 10), now).backup >= (DISKS.backup * percent) / 100) t -= 60;
  return t + 60;
}
export const DISKS = { data: 480 * GIB, backup: 1863 * GIB };
