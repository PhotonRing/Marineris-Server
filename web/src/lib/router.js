// Minimal history-API router. The Go server answers every unknown path with
// index.html, so deep links work. The static demo (GitHub Pages, which has no
// such fallback) keeps the path in the URL fragment instead: #/routes.
import { writable } from 'svelte/store';

const DEMO = import.meta.env.VITE_DEMO === '1';
const current = () => (DEMO ? window.location.hash.slice(1) || '/' : window.location.pathname);

// The address of a page, for a link the browser follows by itself.
export const address = (to) => (DEMO ? '#' + to : to);

export const path = writable(current());

// stay: the same page, with something open over it or closed: it does not scroll.
export function navigate(to, { replace = false, stay = false } = {}) {
  if (to === current()) return;
  if (replace) history.replaceState({}, '', address(to));
  else history.pushState({}, '', address(to));
  path.set(to);
  if (!stay) window.scrollTo(0, 0);
}

window.addEventListener('popstate', () => path.set(current()));

// Svelte action: <a href="/x" use:link>
export function link(node) {
  const onClick = (e) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const href = node.getAttribute('href');
    if (!href || !href.startsWith('/')) return;
    e.preventDefault();
    navigate(href);
  };
  node.addEventListener('click', onClick);
  return { destroy: () => node.removeEventListener('click', onClick) };
}
