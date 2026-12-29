// whileVisible calls load now, then every so many seconds, but never while the
// page is hidden: it catches up when the page is shown again. Returns what stops it.
export function whileVisible(load, seconds, page = document) {
  let last = -Infinity;
  const run = () => {
    if (page.hidden) return;
    last = Date.now();
    load();
  };
  const shown = () => Date.now() - last >= seconds * 1000 && run();
  run();
  const timer = setInterval(run, seconds * 1000);
  page.addEventListener('visibilitychange', shown);
  return () => {
    clearInterval(timer);
    page.removeEventListener('visibilitychange', shown);
  };
}
