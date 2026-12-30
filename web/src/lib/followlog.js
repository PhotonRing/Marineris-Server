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

const PAUSE = 3000; // ms
const sleep = (ms, signal) =>
  new Promise((resolve) => {
    const timer = setTimeout(resolve, ms);
    signal.addEventListener('abort', () => { clearTimeout(timer); resolve(); }, { once: true });
  });

// followLog asks for turn after turn until the function it returns is called, or a
// refusal.
//   ask(position, signal)  gives the text of a turn, piece by piece (lib/api.js)
//   onevent(event)         an event, "end" included
//   onlink(link, err)      'on' once events come, 'lost' when a turn was cut and
//                          will be asked again, 'over' after a refusal, err
export function followLog(ask, { onevent, onlink, pause = sleep }) {
  const stop = new AbortController();
  const { signal } = stop;
  (async () => {
    let position = '';
    while (!signal.aborted) {
      let ended = false;
      try {
        const read = eventsIn();
        for await (const piece of await ask(position, signal)) {
          for (const event of read(piece)) {
            if (signal.aborted) return;
            position = event.id;
            ended = event.event === 'end';
            onlink('on');
            onevent(event);
          }
        }
      } catch (err) {
        if (signal.aborted) return;
        // The server, or what is in front, answered: 5xx passes.
        if (err.status !== undefined && err.status < 500) return onlink('over', err);
      }
      if (ended || signal.aborted) continue;
      onlink('lost');
      await pause(PAUSE, signal);
    }
  })();
  return () => stop.abort();
}
