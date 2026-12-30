// Earlier lines of a live log. Docker cannot give the lines before a date: the end
// of the log is asked for again, longer, and left once it reached what is on screen.
import { eventsIn } from './followlog.js';
import { when } from './livelines.js';

// earlierLines gives the rows for prepend (livelines.js), or null once signal ends.
//   ask(signal)  gives the text of a view that begins with that many lines
//   quiet        after how long without a word (ms) the answer is taken for whole
export async function earlierLines(ask, view, lines, { signal, quiet = 2000 } = {}) {
  const times = view.rows.filter((row) => row.kind === 'line').map((row) => when(row.at)).sort();
  const [first, last] = [times[0], times.at(-1)];
  const found = [];
  let count = 0;
  let newest = '';
  // When the last line on screen is of a container that is gone, nothing says that
  // the answer is over. One that has not come to the first line yet is only slow.
  const stop = new AbortController();
  const leave = () => stop.abort();
  signal?.addEventListener('abort', leave, { once: true });
  let timer;
  const read = eventsIn();
  try {
    for await (const piece of ask(stop.signal)) {
      clearTimeout(timer);
      for (const { event, data } of read(piece)) {
        if (event === 'end') return found;
        if (event === 'skipped') found.push({ ...data, kind: 'skipped' });
        if (event !== 'lines') continue;
        for (const one of data) {
          found.push({ ...one, kind: 'line' });
          count += 1;
          if (when(one.at) > newest) newest = when(one.at);
        }
        if (count >= lines || (count && newest >= last)) return found;
      }
      if (!count || newest >= first) timer = setTimeout(leave, quiet);
    }
  } catch (err) {
    if (!stop.signal.aborted) throw err;
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener('abort', leave);
    leave();
  }
  if (signal?.aborted) return null;
  if (!count || newest >= first) return found;
  throw new Error('The connection was cut before the earlier lines came: try again.');
}
