// The arithmetic of a graph (components/Graph.svelte), and its words. A series
// is what the API gives: a start, a step in seconds, and values where null is a
// gap.

// linePath is the SVG path of values in a box of this size, whose bottom is zero
// and whose top is max. It breaks at each gap; a value between two gaps is a dot,
// which a round line cap draws.
export function linePath(values, max, width, height) {
  const across = width / Math.max(values.length - 1, 1);
  const round = (n) => +n.toFixed(2);
  let path = '';
  let drawing = false;
  values.forEach((v, i) => {
    if (v !== null) {
      const at = `${round(i * across)} ${round(height * (1 - heightOf(v, max)))}`;
      path += drawing ? `L${at}` : `M${at}L${at}`;
    }
    drawing = v !== null;
  });
  return path;
}

// heightOf is where a value is between zero and max, from 0 to 1.
export const heightOf = (value, max) => (max > 0 ? Math.min(Math.max(value / max, 0), 1) : 0);

// highestDrawn is the highest point of these series, or null without any.
export function highestDrawn(series) {
  const known = series.flatMap((s) => s.values).filter((v) => v !== null);
  return known.length ? Math.max(...known) : null;
}

// figuresOf gives the current value, the average and the highest value of a
// series; null is what is not known. The API's own come from every measurement,
// not only from the points of the graph.
export function figuresOf(series) {
  if ('highest' in series) return { current: series.current, average: series.average, highest: series.highest };
  const known = series.values.filter((v) => v !== null);
  return {
    current: series.values.at(-1) ?? null,
    average: known.length ? known.reduce((sum, v) => sum + v, 0) / known.length : null,
    highest: highestDrawn([series]),
  };
}

// isAveraged: over 7 and 90 days, whose points are 30 minutes apart or more,
// only averages are kept, and the highest value is the highest of them.
export const isAveraged = (series) => series.step >= 1800;

// timeOf is when the value at this index was measured.
export const timeOf = (series, index) => new Date(Date.parse(series.start) + index * series.step * 1000);

const within = (index, count) => Math.min(Math.max(index, 0), count - 1);

// indexAt is the point nearest to a place across the graph, from 0 to 1.
export const indexAt = (place, count) => within(Math.round(place * (count - 1)), count);

// indexOfTime is the point nearest to a time, in milliseconds.
export const indexOfTime = (series, time) =>
  within(Math.round((time - Date.parse(series.start)) / 1000 / series.step), series.values.length);

// keyIndex is the point a key leads to from another one, or null when the key
// does nothing.
export function keyIndex(key, index, count) {
  const far = Math.max(Math.round(count / 10), 1);
  const moves = { ArrowLeft: -1, ArrowDown: -1, ArrowRight: 1, ArrowUp: 1, PageDown: -far, PageUp: far, Home: -count, End: count };
  return key in moves ? within(index + moves[key], count) : null;
}

// Times are in the reader's language and time zone unless told otherwise.
const DAY = { month: 'short', day: 'numeric' };
const MINUTE = { hour: '2-digit', minute: '2-digit' };
const writers = new Map();
function write(date, options, locale, timeZone) {
  const key = JSON.stringify([options, locale, timeZone]);
  if (!writers.has(key)) writers.set(key, new Intl.DateTimeFormat(locale, { ...options, timeZone }));
  return writers.get(key).format(date);
}

// writeTime dates one point of a series of this step.
export const writeTime = (date, step, locale, timeZone) =>
  write(date, step < 60 ? { ...MINUTE, second: '2-digit' } : { ...DAY, ...MINUTE }, locale, timeZone);

// writeAxisTime dates an end of the axis.
export const writeAxisTime = (date, step, locale, timeZone) =>
  write(date, step < 60 ? MINUTE : step < 1800 ? { ...DAY, ...MINUTE } : DAY, locale, timeZone);

// writeFigure writes a value, or that there is none.
export const writeFigure = (value, format, none = 'Not measured') => (value === null ? none : format(value));

// summary says what a graph shows, for who does not see it. lines have a name
// when there are two, and their figures (figuresOf).
export function summary(title, when, lines, format, averaged = false) {
  const highest = averaged ? 'highest average' : 'highest';
  const say = (value) => writeFigure(value, format, 'not measured');
  const said = lines.map(({ name, figures: f }) =>
    name
      ? `${name}: now ${say(f.current)}, average ${say(f.average)}, ${highest} ${say(f.highest)}.`
      : `Now: ${say(f.current)}. Average: ${say(f.average)}. ${highest[0].toUpperCase()}${highest.slice(1)}: ${say(f.highest)}.`,
  );
  return `${title} ${when}. ${said.join(' ')}`;
}
