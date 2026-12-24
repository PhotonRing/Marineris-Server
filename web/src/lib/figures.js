// How figures are written.
const UNITS = ['B', 'KB', 'MB', 'GB', 'TB'];
const unitOf = (n) => (n < 1 ? 0 : Math.min(Math.floor(Math.log(n) / Math.log(1024)), UNITS.length - 1));

// bytes uses the unit that suits n, or the one that suits another value: the
// figures of one axis have the same.
export function bytes(n, like) {
  if (!n) return `0 ${UNITS[unitOf(like ?? 0)]}`;
  if (n < 1) return '< 1 B';
  const i = unitOf(like ?? n);
  return `${(n / 1024 ** i).toFixed(i ? 1 : 0)} ${UNITS[i]}`;
}

export const rate = (n, like) => `${bytes(n, like)}/s`;

export function percent(n) {
  if (n > 0 && n < 0.1) return '< 0.1 %';
  return n ? `${n.toFixed(1)} %` : '0 %';
}

// short drops a decimal that says nothing: "100.0 %" is "100 %" on an axis.
export const short = (figure) => figure.replace('.0 ', ' ');

// bytesTop is where an axis of bytes ends when nothing bounds it: a round
// figure, at or above the highest value, and never under 1 KB.
export function bytesTop(highest) {
  let unit = 1024;
  while (highest > unit * 1000) unit *= 1024;
  const round = [1, 2, 5, 10, 20, 50, 100, 200, 500, 1000].find((n) => n * unit >= highest);
  // 1024 KB rather than 1000: it is written 1 MB.
  return (round === 1000 ? 1024 : round) * unit;
}

// limitTop is bytesTop for what has a limit: the axis ends at the limit once half
// of it is reached, so that what is left can be seen.
export const limitTop = (highest, limit) => (highest !== null && highest <= limit && highest * 2 >= limit ? limit : bytesTop(highest));

// percentTop is where an axis of percentages ends when its line would be flat
// under 100 %: a round figure, at or above the highest value, and never under 1 %.
export const percentTop = (highest) => [1, 2, 5, 10, 20, 50, 100].find((n) => n >= highest) ?? 100;
