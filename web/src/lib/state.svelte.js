// Global application state.
import { get, post, api, setCsrf, SIGNED_OUT } from './api.js';
import { createPasskey, getPasskey } from './webauthn.js';

export const app = $state({
  meta: null, // { name, listener, setup_complete, signed_in, hub_open_to_visitors, ui_host, … }
  session: null, // { user, csrf_token, method, ... }
  visitorsHub: null, // the Hub of someone who is not signed in, while it is open to them
  loading: true,
  toasts: [],
  stepUp: null, // pending step-up promise resolver
  shareChanges: null, // pending question about changed Network shares (ShareChanges.svelte)
  slow: 0, // changes that have been going on for a while
  home: '', // "hub" or "dashboard" (Settings → Home page)
});

let toastId = 0;
export function toast(message, kind = 'ok') {
  const id = ++toastId;
  app.toasts.push({ id, message, kind });
  setTimeout(() => {
    app.toasts = app.toasts.filter((t) => t.id !== id);
  }, { warn: 15000, error: 9000 }[kind] || 4500);
}

export async function loadMeta() {
  app.meta = await get('/api/meta');
  applyBrand(app.meta.brand);
}

// loadHomeMeta is loadMeta for the home page, which people who are not signed in
// may open too: it returns false for them, when Authelia is in front. It asks
// for what every start needs, not for /api/auth/session, whose rate limit is
// the one of sign-ins: reloading the page often would use it up.
export async function loadHomeMeta() {
  try {
    app.meta = await api('GET', '/api/meta', undefined, { signIn: false });
  } catch (err) {
    if (err.code === SIGNED_OUT) return false;
    throw err;
  }
  // The Visitors' Hub brings its own brand, whose images have other addresses.
  if (app.meta.signed_in || !app.meta.hub_open_to_visitors) applyBrand(app.meta.brand);
  return true;
}

// loadVisitorsHub fills app.visitorsHub, the Hub of someone who is not signed
// in; it returns false while the Hub is closed to them.
export async function loadVisitorsHub() {
  try {
    const hub = await get('/api/visitors/hub');
    applyBrand({ ...hub.brand, custom_name: hub.brand.name !== 'Marineris' });
    app.visitorsHub = hub;
    return true;
  } catch {
    return false;
  }
}

// Branding chosen in Settings: page title, favicon, accent colour and hub
// background. The logo and name are read from app.meta.brand by the views.
export function applyBrand(brand) {
  if (!brand) return;
  app.meta = { ...app.meta, brand };
  document.title = brand.name;
  for (const [sel, def] of [['link[rel="icon"]', '/branding/favicon-32.png'], ['link[rel="apple-touch-icon"]', '/branding/icon-192.png']]) {
    const el = document.querySelector(sel);
    if (el) {
      el.href = (sel.includes('apple') ? brand.logo : brand.favicon) || def;
      el.removeAttribute('type');
    }
  }
  const root = document.documentElement.style;
  if (brand.background) root.setProperty('--hub-bg-image', `url("${brand.background}")`);
  else root.removeProperty('--hub-bg-image');
  applyTheme(document.documentElement.dataset.theme || 'dark', { remember: false });
}

export async function loadSession() {
  try {
    const s = await get('/api/auth/session');
    setCsrf(s.csrf_token);
    app.session = s;
    app.visitorsHub = null;
  } catch {
    app.session = null;
  }
}

// refreshSession reads again what the session says of rights, Suspended
// Overrides, open Alerts and the new version of Marineris, which any change, by
// anyone, may alter. Only for those who are told of them. A failure keeps what is known.
export async function refreshSession() {
  const known = app.session;
  if (!known?.rights?.administrator && !known?.rights?.proxy_admin) return;
  try {
    const s = await get('/api/auth/session');
    if (app.session === known) Object.assign(app.session, { rights: s.rights, suspended_overrides: s.suspended_overrides, new_version: s.new_version, open_alerts: s.open_alerts });
  } catch {
    // Signed out: api.js has told the app.
  }
}

// The reason a component's Override is suspended, or undefined.
export const suspendedReason = (component) => app.session?.suspended_overrides?.find((o) => o.component === component)?.reason;

// setSession takes the answer of a sign-in and loads the full session, which
// carries the User's rights; the sign-in answer does not.
export async function setSession(s) {
  setCsrf(s.csrf_token);
  await loadSession();
}

// logout returns true when it leaves the page, for the portal.
export async function logout() {
  try {
    await api('POST', '/api/auth/logout', {}, { signIn: false });
  } catch (err) {
    // The session had ended already: what follows is the same.
    if (err.code !== 'unauthenticated' && err.code !== SIGNED_OUT) throw err;
  } finally {
    app.session = null;
    app.home = '';
    setCsrf('');
  }
  // Behind Authelia, its sign-in opens the UI: sign out there too, or the
  // next page would sign in again.
  const portal = app.meta?.portal_url;
  if (!portal) return false;
  const back = `https://${app.meta.ui_host}/`;
  window.location.assign(`${portal}/logout?rd=${encodeURIComponent(back)}`);
  return true;
}

// Passwordless login (or step-up when already logged in).
export async function passkeyLogin() {
  const begin = await post('/api/auth/passkey/begin');
  const cred = await getPasskey(begin.options);
  const res = await api('POST', '/api/auth/passkey/finish?ceremony=' + encodeURIComponent(begin.ceremony), JSON.stringify(cred), { raw: true });
  await setSession(res);
  return res;
}

export async function registerPasskey(name) {
  const begin = await post('/api/account/passkeys/begin');
  const cred = await createPasskey(begin.options);
  await api(
    'POST',
    `/api/account/passkeys/finish?ceremony=${encodeURIComponent(begin.ceremony)}&name=${encodeURIComponent(name)}`,
    JSON.stringify(cred),
    { raw: true },
  );
}

// Theme: colours come from /branding/theme.json so they can be swapped
// without rebuilding. Applied through the CSSOM (allowed by the CSP).
export async function loadTheme() {
  let mode = 'dark';
  try {
    mode = localStorage.getItem('marineris-theme') || '';
  } catch {
    mode = '';
  }
  try {
    const res = await fetch('/branding/theme.json');
    const theme = await res.json();
    app.theme = theme;
    applyTheme(mode || theme.default_mode || 'dark');
  } catch {
    applyTheme(mode || 'dark');
  }
}

export function applyTheme(mode, { remember = true } = {}) {
  const root = document.documentElement;
  root.dataset.theme = mode;
  const vars = { ...app.theme?.[mode] };
  // A custom accent replaces the theme's; the secondary accent (links) is a
  // lighter or darker shade of it so it stays readable on the background.
  const accent = app.meta?.brand?.accent;
  if (accent) {
    vars.accent = accent;
    vars['accent-2'] = `color-mix(in srgb, ${accent} ${mode === 'light' ? '80%, black' : '70%, white'})`;
  }
  for (const k of ['accent', 'accent-2']) if (!vars[k]) root.style.removeProperty('--' + k);
  for (const [k, v] of Object.entries(vars)) root.style.setProperty('--' + k, v);
  if (!remember) return;
  try {
    localStorage.setItem('marineris-theme', mode);
  } catch {
    /* private mode */
  }
}
