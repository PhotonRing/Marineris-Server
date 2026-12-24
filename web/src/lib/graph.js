// The arithmetic of a graph (components/Graph.svelte). A series is what the API
// gives: a start, a step in seconds, and values where null is a gap.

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
      const y = max > 0 ? height * (1 - Math.min(Math.max(v / max, 0), 1)) : height;
      const at = `${round(i * across)} ${round(y)}`;
      path += drawing ? `L${at}` : `M${at}L${at}`;
    }
    drawing = v !== null;
  });
  return path;
}

// timeOf is when the value at this index was measured.
export const timeOf = (series, index) => new Date(Date.parse(series.start) + index * series.step * 1000);

// currentValue is the last value, or null when the series ends with a gap.
export const currentValue = (series) => series.values.at(-1) ?? null;
