// The rows of a live log: what is kept, dropped, waiting and counted. The view
// (livelog.js) holds them, and nothing here changes the view it is given.
//
//   rows     what is on screen, the oldest first; each has a key of its own
//   waiting  what came since and is not on screen, for want of room or because of
//            a Pause. Those that leave it are counted in a "skipped" row, its first
//   fresh    how many lines came since someone left the end of the log, or paused
//   freshFrom  the key of the first of them
//   reading  someone scrolled up; the oldest rows then stay
//   paused   the rows do not change
//   asked    how many lines were last asked for, to have earlier ones
//   whole    Docker had nothing before the first row

// The most rows on screen. Half as many may wait, or more when there is room.
export const MOST_ROWS = 5000;
// How many lines a view begins with (FirstLines, internal/livelogs), then goes to.
export const FIRST_LINES = 500;
const STEPS = [2000, 5000];

export const noLines = () => ({ rows: [], waiting: [], fresh: 0, freshFrom: 0, reading: false, paused: false, asked: 0, whole: false, key: 0 });

const isLine = (row) => row.kind === 'line';

// arrive is the view once new rows came, without a key yet.
export function arrive(view, came) {
  if (!came.length) return view;
  const next = { ...view, key: view.key + came.length };
  const rows = came.map((row, i) => ({ ...row, key: view.key + i }));
  if (!view.reading && !view.paused) return shown(next, rows);
  if (!view.fresh) next.freshFrom = view.key;
  next.fresh += rows.filter(isLine).length;
  const room = view.paused || view.waiting.length ? 0 : MOST_ROWS - view.rows.length;
  next.rows = room ? [...view.rows, ...rows.slice(0, room)] : view.rows;
  next.waiting = bounded([...view.waiting, ...rows.slice(room)], Math.max(MOST_ROWS / 2, MOST_ROWS - next.rows.length));
  return next;
}

// shown adds rows at the end, and the oldest leave.
function shown(view, rows) {
  const all = [...view.rows, ...rows];
  return all.length > MOST_ROWS ? { ...view, rows: all.slice(-MOST_ROWS), whole: false } : { ...view, rows: all };
}

// bounded keeps the newest rows, after one that counts the lines that left.
function bounded(rows, most) {
  if (rows.length <= most) return rows;
  if (rows.slice(0, -most).every((row) => row.kind === 'marker')) return rows.slice(-most);
  const gone = rows.slice(0, rows.length - most + 1);
  const counts = gone.map((row) => (isLine(row) ? 1 : row.kind === 'skipped' ? row.lines : 0));
  const lines = counts.includes(null) ? null : counts.reduce((sum, n) => sum + n, 0);
  return [{ kind: 'skipped', lines, key: gone.at(-1).key }, ...rows.slice(gone.length)];
}

export const readHigher = (view) => ({ ...view, reading: true });

export const pause = (view) => ({ ...view, paused: true });

// toEnd goes back to the end of the log, with the newest lines. Someone who only
// scrolled there does not end a Pause.
export function toEnd(view, { scrolled = false } = {}) {
  if (scrolled && view.paused) return { ...view, reading: false };
  return shown({ ...view, reading: false, paused: false, waiting: [], fresh: 0 }, view.waiting);
}

export function resume(view) {
  if (!view.reading) return toEnd(view);
  const room = MOST_ROWS - view.rows.length;
  return { ...view, paused: false, rows: [...view.rows, ...view.waiting.slice(0, room)], waiting: view.waiting.slice(room) };
}

// when makes the time of a line one that can be compared: Go leaves out the zeros
// at the end of a fraction.
export const when = (at) => at.slice(0, 19) + at.slice(20, -1).padEnd(9, '0');

// prepend adds the lines before those on screen. found is the end of the log, as
// asked for again with more lines: what is on screen is in it, and maybe newer lines
// that come by themselves.
export function prepend(view, found, asked) {
  const next = { ...view, asked };
  const top = view.rows.find(isLine);
  if (!top) return next;
  const before = earlierOf(view.rows, top);
  const foundLines = found.filter(isLine);
  const taken = new Set(foundLines.filter(before(foundLines)));
  if (!taken.size) return { ...next, whole: true };
  // A mark above the first line said that these were missing.
  const rows = view.rows[0].kind === 'skipped' ? view.rows.slice(1) : view.rows;
  let added = [...taken];
  if (found[0].kind === 'skipped') added.unshift(found[0]);
  const room = MOST_ROWS - rows.length;
  added = room > 0 ? added.slice(-room) : [];
  if (!added.length) return next;
  return { ...next, key: view.key + added.length, rows: [...added.map((row, i) => ({ ...row, key: view.key + i })), ...rows] };
}

// earlierOf tells which lines of an answer come before those on screen. In a
// container, that is before its first line on screen, several lines possibly having
// that very time. A container other than that of the top line also has to be
// older than it: the rest is in a hole, or on its way.
const earlierOf = (rows, top) => (found) => {
  const firsts = new Map(); // by container: the time of its first line, how many have it
  for (const row of rows) {
    if (!isLine(row)) continue;
    const first = firsts.get(row.container);
    if (!first) firsts.set(row.container, { at: row.at, lines: 1 });
    else if (first.at === row.at) first.lines += 1;
  }
  for (const [container, first] of firsts) {
    const same = found.filter((row) => row.container === container && row.at === first.at).length;
    first.left = Math.max(0, same - first.lines); // not on screen, though of that time
    first.known = same > 0;
    first.reached = false;
  }
  return (row) => {
    const first = firsts.get(row.container);
    if (row.container !== top.container && when(row.at) > when(top.at)) return false;
    if (!first) return true;
    if (!first.known) return when(row.at) < when(first.at);
    if (!first.reached && row.at === first.at && first.left-- <= 0) first.reached = true;
    return !first.reached;
  };
};

// earlierStep is how many lines to ask for, to have earlier ones; null when there
// can be none.
export function earlierStep(view) {
  const lines = view.rows.filter(isLine).length;
  if (view.whole || lines < FIRST_LINES || view.rows.length >= MOST_ROWS) return null;
  return STEPS.find((step) => step > Math.max(lines, view.asked)) ?? null;
}

// earlierText says why no more can be asked, to whoever reached the top.
export function earlierText(view) {
  if (earlierStep(view)) return '';
  if (view.whole) return 'Docker keeps nothing earlier.';
  return view.asked === STEPS.at(-1) || view.rows.length >= MOST_ROWS ? '5,000 lines at most are shown here.' : '';
}

export const freshText = (n) => `${n.toLocaleString('en')} new ${n === 1 ? 'line' : 'lines'}`;
