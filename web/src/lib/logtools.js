// The reading tools of a live log: the filter, the looks of a line and its plain
// text. The rows are those of livelog.js, and never change here.
import { isLine } from './livelines.js';
import { markerText, skippedText, speakerOf } from './livelog.js';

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

// downloadsOf says what of a view can be saved: whole, the log Docker keeps of its
// only container (its name, or ''), and shown, the lines on screen: those of several
// containers, or of one that is gone, whose log Docker no longer has.
export function downloadsOf(view, container) {
  const gone = view.absent || view.rows.some((row) => row.what === 'replaced');
  return {
    whole: !!container && view.readable && !view.absent,
    shown: (!container || gone) && view.rows.some(isLine),
  };
}

// holeText gives what a skipped mark of a view says on screen, by row: how many lines, and
// where they can be read. who: see speakerOf; container: see downloadsOf.
export function holeText(view, container, who) {
  const { whole } = downloadsOf(view, container);
  const isReplaced = (row) => row.what === 'replaced';
  // What is above such a marker was in a log that Docker no longer has.
  const last = view.waiting.some(isReplaced) ? view.rows.length : view.rows.findLastIndex(isReplaced);
  const gone = new Set(whole ? view.rows.slice(0, Math.max(0, last)).filter((row) => row.kind === 'skipped') : []);
  return (row) => {
    let help = '';
    if (whole && !gone.has(row)) help = ` Download the whole log to read ${row.lines === 1 ? 'it' : 'them'}.`;
    else if (who && !view.absent) help = ' Open the log of one container to download it whole.';
    return skippedText(row) + help;
  };
}

// fileText is the rows as the file the server makes of a whole log.
export const fileText = (rows, who) => rows.map((row) => `${rowText(row, who)}\n`).join('');

// fileName is as the server's: what it is, and the date in UTC.
export const fileName = (name, now = new Date()) => `${name.replace(/[^\w.-]+/g, '-')}_${now.toISOString().slice(0, 10)}.log`;

// rowText is a row as text alone, for a file: the time in UTC, the name in front of
// the line (who: see speakerOf), and no colour. What a container did not write is
// between brackets.
export function rowText(row, who = '') {
  if (isLine(row)) return [row.at, speakerOf(row, who), row.text + (row.cut ? CUT : '')].filter(Boolean).join(' ');
  const said = `[${row.kind === 'marker' ? markerText(row) : skippedText(row)}]`;
  return row.at ? `${row.at} ${said}` : said;
}
