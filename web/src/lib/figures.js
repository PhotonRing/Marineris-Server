// How figures are written.
export function bytes(n) {
  if (!n) return '0 B';
  if (n < 1) return '< 1 B';
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  const i = Math.min(Math.floor(Math.log(n) / Math.log(1024)), u.length - 1);
  return `${(n / 1024 ** i).toFixed(i ? 1 : 0)} ${u[i]}`;
}

export const rate = (n) => `${bytes(n)}/s`;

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
