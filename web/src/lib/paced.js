// paced gives what comes to apply in groups, and leaves the page twice the time that
// it needed to show the last one: it answers clicks however slow the device is, and
// however much comes. On a fast one, nothing waits.
//   apply(all)  changes the page
//   shown(then) calls then once the page is drawn
// It returns push(one), and push.stop() after which nothing is applied.
export function paced(apply, { now = () => performance.now(), later = setTimeout, shown = drawn } = {}) {
  let waiting = [];
  let free = 0; // when the page may change again
  let planned = false;
  let stopped = false;
  function run() {
    planned = false;
    if (stopped) return;
    const all = waiting;
    waiting = [];
    const began = now();
    apply(all);
    const rest = () => (free = now() + Math.min(2 * (now() - began), LONGEST));
    rest(); // drawing may never come: a hidden page
    shown(rest);
  }
  const push = (one) => {
    waiting.push(one);
    if (planned) return;
    planned = true;
    later(run, Math.max(0, free - now()));
  };
  push.stop = () => (stopped = true);
  return push;
}

const LONGEST = 2000; // ms

const drawn = (then) => requestAnimationFrame(() => setTimeout(then));
