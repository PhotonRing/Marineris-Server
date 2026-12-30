// The reading tools of a live log: the filter, the looks of a line and its plain
// text. The rows are those of livelog.js, and never change here.
import { markerText, skippedText, speakerOf } from './livelog.js';

const isLine = (row) => row.kind === 'line';

// CUT is said at the end of a line of which only the beginning is shown.
export const CUT = ' … (long line, cut here)';

// filterOf tells whether a row stays with a text typed as a filter; null when none is
// typed. It ignores case, and looks at the line and at the name in front of it (who:
// see speakerOf). Markers and skipped marks always stay.
export function filterOf(typed, who = '') {
  if (!typed) return null;
  const wanted = typed.toLowerCase();
  const known = new WeakMap(); // the rows on screen are asked about at each new group
  return (row) => {
    if (!isLine(row)) return true;
    let stays = known.get(row);
    if (stays === undefined) {
      stays = row.text.toLowerCase().includes(wanted) || speakerOf(row, who).toLowerCase().includes(wanted);
      known.set(row, stays);
    }
    return stays;
  };
}

export const filtered = (rows, filter) => (filter ? rows.filter(filter) : rows);

// matchText is "12 of 500 lines": how many of the lines loaded match.
export function matchText(rows, filter) {
  if (!filter) return '';
  const lines = rows.filter(isLine);
  return `${lines.filter(filter).length.toLocaleString('en')} of ${lines.length.toLocaleString('en')} ${lines.length === 1 ? 'line' : 'lines'}`;
}

// freshMatches is how many of the new lines (view.fresh) match and can still be
// shown. They are the last ones, from the key view.freshFrom on.
export function freshMatches(view, filter) {
  let found = 0;
  if (!view.fresh) return found;
  for (const rows of [view.waiting, view.rows]) {
    for (let i = rows.length - 1; i >= 0; i--) {
      if (rows[i].key < view.freshFrom) return found;
      if (isLine(rows[i]) && filter(rows[i])) found += 1;
    }
  }
  return found;
}

// partsOf cuts a line where its looks change: { text, look }, look being classes of
// LogLine.svelte.
export function partsOf({ text, styles = [] }) {
  const parts = [];
  let at = 0;
  const add = (to, look) => {
    if (to > at) parts.push({ text: text.slice(at, to), look });
    at = to;
  };
  for (const { from, to, color, bold } of styles) {
    add(from, '');
    add(to, [color && `ansi-${color}`, bold && 'bold'].filter(Boolean).join(' '));
  }
  add(text.length, '');
  return parts;
}

// rowText is a row as text alone, for a file: the time in UTC, the name in front of
// the line (who: see speakerOf), and no colour. What a container did not write is
// between brackets.
export function rowText(row, who = '') {
  if (isLine(row)) return [row.at, speakerOf(row, who), row.text + (row.cut ? CUT : '')].filter(Boolean).join(' ');
  const said = `[${row.kind === 'marker' ? markerText(row) : skippedText(row)}]`;
  return row.at ? `${row.at} ${said}` : said;
}
