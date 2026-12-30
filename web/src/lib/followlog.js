// The connection of a live log. The server sends Server-Sent Events, in turns: it
// ends each one with "end", and is asked again from the last event received.

// eventsIn reads Server-Sent Events: it is given pieces of text as they come, and
// gives the events they complete, as { id, event, data }.
export function eventsIn() {
  let left = '';
  return (piece) => {
    const parts = (left + piece).split('\n\n');
    left = parts.pop();
    return parts.map((part) => {
      const fields = Object.fromEntries(part.split('\n').map((line) => [line.slice(0, line.indexOf(':')), line.slice(line.indexOf(':') + 1).trimStart()]));
      return { id: fields.id ?? '', event: fields.event, data: JSON.parse(fields.data) };
    });
  };
}

const FIRST_PAUSE = 1000; // ms, then twice as long each time
const LONGEST_PAUSE = 30_000;
// The server ends a turn after a minute. One that lasts longer lost its connection
// without a word: a computer that slept, another network.
const LONGEST_TURN = 90_000;

const sleep = (ms, signal) =>
  new Promise((resolve) => {
    const timer = setTimeout(resolve, ms);
    signal.addEventListener('abort', () => { clearTimeout(timer); resolve(); }, { once: true });
  });

// What Marineris answered ends the view. What is in front may only be busy: 5xx, and
// Caddy's rate limit, which has no code.
const refused = (err) => err.status !== undefined && err.status < 500 && !(err.status === 429 && !err.code);

// followLog asks for turn after turn until the function it returns is called, or a
// refusal. A hidden page closes its turn, and goes on when it is shown. So does
// stop.aside(work), stop being that function, while work runs: a page never has two
// views open, which are counted (internal/livelogs/limits.go).
//   ask(position, signal)  gives the text of a turn, piece by piece (lib/api.js)
//   onevent(event)         an event, "end" included
//   onlink(link, err)      'on' once events come, 'lost' when a turn was cut and
//                          will be asked again, 'over' after a refusal, err
export function followLog(ask, { onevent, onlink, pause = sleep, page = document, longest = LONGEST_TURN }) {
  const stop = new AbortController();
  // Ends when the page is hidden or shown, and with the view.
  let seen = new AbortController();
  const changed = () => {
    seen.abort();
    if (!stop.signal.aborted) seen = new AbortController();
  };
  page.addEventListener('visibilitychange', changed);
  stop.signal.addEventListener('abort', () => {
    page.removeEventListener('visibilitychange', changed);
    changed();
  });

  let aside = 0; // how many works run

  let position = '';
  // turn is why it ended: 'end', 'cut' or 'refused'.
  async function turn(signal) {
    let ended = false;
    try {
      const read = eventsIn();
      for await (const piece of await ask(position, signal)) {
        for (const event of read(piece)) {
          if (signal.aborted) return 'cut';
          position = event.id;
          ended = event.event === 'end';
          onlink('on');
          onevent(event);
        }
      }
    } catch (err) {
      if (!signal.aborted && refused(err)) {
        onlink('over', err);
        return 'refused';
      }
      return 'cut';
    }
    return ended ? 'end' : 'cut';
  }

  (async () => {
    let wait = FIRST_PAUSE;
    while (!stop.signal.aborted) {
      const { signal } = seen;
      if (page.hidden || aside) {
        await new Promise((resolve) => signal.addEventListener('abort', resolve, { once: true }));
        continue;
      }
      const late = new AbortController();
      const timer = setTimeout(() => late.abort(), longest);
      const why = await turn(AbortSignal.any([signal, late.signal]));
      clearTimeout(timer);
      if (why === 'refused') return stop.abort();
      if (why === 'end') wait = FIRST_PAUSE;
      if (why === 'end' || signal.aborted) continue;
      onlink('lost');
      await pause(wait, signal);
      wait = Math.min(2 * wait, LONGEST_PAUSE);
    }
  })();
  return Object.assign(() => stop.abort(), {
    async aside(work) {
      aside += 1;
      changed();
      try {
        return await work();
      } finally {
        aside -= 1;
        changed();
      }
    },
  });
}
