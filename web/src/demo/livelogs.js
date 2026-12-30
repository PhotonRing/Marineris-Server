// The live logs of the demo: the answers of internal/api/live_logs.go, from the
// sample lines of a container and new ones made up while it runs.

const TURN = 60_000; // ms

const wait = (ms, signal) =>
  new Promise((resolve) => {
    const timer = setTimeout(resolve, ms);
    signal?.addEventListener('abort', () => { clearTimeout(timer); resolve(); }, { once: true });
  });

const sent = (id, event, data) => `id: ${id}\nevent: ${event}\ndata: ${JSON.stringify(data)}\n\n`;

// liveLog gives the text of one turn. lines(c) are the sample lines, each "time text";
// position is the time of the last line the page has, '' at first.
export async function* liveLog(c, lines, position, signal) {
  const line = (at, text) => ({ container: c.name, ...(c.service && { service: c.service }), at, output: 'stdout', text });
  const over = Date.now() + TURN;
  const first = position ? [] : lines(c).split('\n').map((l) => line(l.slice(0, l.indexOf(' ')), l.slice(l.indexOf(' ') + 1)));
  let id = position || first.at(-1)?.at || new Date().toISOString();
  yield sent(id, 'lines', first);
  if (c.state === 'exited') yield sent(id, 'marker', { what: 'stopped', container: c.name, exit_code: 0 });
  for (let n = 1; ; n++) {
    await wait(Math.min(1500 + Math.random() * 1500, over - Date.now()), signal);
    if (signal?.aborted) return;
    if (Date.now() >= over) break;
    if (c.state !== 'running') continue;
    id = new Date().toISOString();
    yield sent(id, 'lines', [line(id, `${c.name}: request ${n} answered in ${2 + Math.floor(Math.random() * 40)} ms`)]);
  }
  yield sent(id, 'end', {});
}
