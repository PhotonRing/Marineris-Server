// Durations in seconds, as the API sends them, edited as a number and a unit.

export const units = [
  { size: 60, one: 'minute', many: 'minutes' },
  { size: 3600, one: 'hour', many: 'hours' },
  { size: 86400, one: 'day', many: 'days' },
];

// split gives the number and the largest unit (its size) that divides it.
export function split(seconds) {
  const u = units.findLast((x) => seconds % x.size === 0 && seconds > 0) ?? units[0];
  return { value: seconds / u.size, unit: u.size };
}

export function join({ value, unit }) {
  return Math.round(Number(value) * unit);
}

export function text(seconds) {
  const { value, unit } = split(seconds);
  const u = units.find((x) => x.size === unit);
  return `${value} ${value === 1 ? u.one : u.many}`;
}

// rangeText words a limit of the API: { min, max, duration }.
export function rangeText(l) {
  return l.duration ? `${text(l.min)} to ${text(l.max)}` : `${l.min} to ${l.max}`;
}
