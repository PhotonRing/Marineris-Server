// How far a moment is, in words: "in 4 hours", "20 minutes ago".
const words = new Intl.RelativeTimeFormat('en', { numeric: 'always' });

export function fromNow(when, now = Date.now()) {
  const minutes = (new Date(when).getTime() - now) / 60000;
  const far = Math.abs(minutes);
  if (far < 1) return minutes <= 0 ? 'just now' : 'in less than a minute';
  // The next unit from two of it on: "in 90 minutes" says more than "in 2 hours".
  if (far < 120) return words.format(Math.round(minutes), 'minute');
  if (far < 48 * 60) return words.format(Math.round(minutes / 60), 'hour');
  return words.format(Math.round(minutes / 1440), 'day');
}
