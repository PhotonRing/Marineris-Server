// Thin client for the Marineris API. It carries the CSRF token, turns error
// responses into ApiError and transparently asks for a step-up confirmation
// when an action needs a recent login.
import { saveFrom, saveText } from './savefile.js';

// The static demo (VITE_DEMO=1) answers from an in-browser backend instead of
// the network; that code is not part of the normal build.
const demo = import.meta.env.VITE_DEMO === '1' ? import('../demo/backend.js') : null;

let csrf = '';
let stepUpHandler = null;
let unauthenticatedHandler = null;
let signedOutHandler = null;
let changedHandler = null;
let slowHandler = null;
let shareChangesHandler = null;

export function setCsrf(token) {
  csrf = token || '';
}

export function onStepUp(fn) {
  stepUpHandler = fn;
}

export function onUnauthenticated(fn) {
  unauthenticatedHandler = fn;
}

// onSignedOut: called when Authelia, in front, asks for a sign-in: only a page
// load can lead to its portal.
export function onSignedOut(fn) {
  signedOutHandler = fn;
}

// onShareChanges: asked before a deployment makes changed Network shares again: gets
// { shares, services }, and whether it asked already about others; true confirms.
export function onShareChanges(fn) {
  shareChangesHandler = fn;
}

// onChanged: called after every successful change.
export function onChanged(fn) {
  changedHandler = fn;
}

// onSlow: told how many changes have been going on for more than SLOW.
export function onSlow(fn) {
  slowHandler = fn;
}
const SLOW = 8000; // ms
let slow = 0;

// Applying a change usually takes seconds, but minutes when an Override has
// to be suspended: say that it is still going on.
async function watched(request) {
  let late = false;
  const timer = setTimeout(() => {
    late = true;
    slowHandler?.(++slow);
  }, SLOW);
  try {
    return await request;
  } finally {
    clearTimeout(timer);
    if (late) slowHandler?.(--slow);
  }
}

export class ApiError extends Error {
  constructor(status, body) {
    super(body?.error || `HTTP ${status}`);
    this.status = status;
    this.code = body?.code || '';
    this.details = body?.details;
  }
}

// Behind Authelia, a request of someone who is not signed in is answered with a
// redirect to its portal. With redirect: 'manual', the browser reports it
// without following it: this code, and nothing refused in the console or in what
// CrowdSec counts.
export const SIGNED_OUT = 'signed_out_at_portal';

async function send(method, path, body, raw) {
  if (demo) return (await demo).handle(method, path, raw && body ? JSON.parse(body) : body);
  const opts = { method, headers: {}, credentials: 'same-origin', redirect: 'manual' };
  if (body !== undefined && body !== null) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = raw ? body : JSON.stringify(body);
  }
  if (method !== 'GET') opts.headers['X-CSRF-Token'] = csrf;
  let res;
  try {
    res = await fetch(path, opts);
  } catch (err) {
    if (method === 'GET') throw err;
    // The server finishes what it started, whether or not anyone waits.
    throw new Error('The connection was lost before the answer. The change may still be going on: wait a few minutes and reload the page before trying again.', { cause: err });
  }
  return answerOf(res);
}

async function answerOf(res) {
  if (res.type === 'opaqueredirect') return { ok: false, status: 0, data: { code: SIGNED_OUT, error: 'please sign in' } };
  const text = await res.text();
  let data = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = { error: text };
  }
  return { ok: res.ok, status: res.status, data };
}

// signIn: false leaves it to the caller to act on SIGNED_OUT.
export async function api(method, path, body, { raw = false, retry = true, signIn = true } = {}) {
  const { ok, status, data } = await (method === 'GET' ? send(method, path, body, raw) : watched(send(method, path, body, raw)));
  if (!ok) {
    const err = new ApiError(status, data);
    if (err.code === 'reauth_required' && retry && stepUpHandler) {
      if (await stepUpHandler()) return api(method, path, body, { raw, retry: false, signIn });
    }
    if (err.code === 'share_changed' && shareChangesHandler && (await shareChangesHandler(err.details, !!body?.confirmed_shares))) {
      return api(method, path, { ...body, confirmed_shares: err.details }, { raw, retry, signIn });
    }
    if (signIn || err.code !== SIGNED_OUT) signedOut(err);
    throw err;
  }
  if (data && typeof data === 'object' && data.csrf_token) csrf = data.csrf_token;
  if (method !== 'GET' && !path.startsWith('/api/auth/')) changedHandler?.();
  return data;
}

function signedOut(err) {
  if (err.code === 'unauthenticated') unauthenticatedHandler?.();
  if (err.code === SIGNED_OUT) signedOutHandler?.();
}

// stream reads an answer that goes on, and gives its text piece by piece as it
// comes. A refusal is an ApiError, as in api(). EventSource would hide it, and
// follow Authelia's redirect to its portal.
export async function* stream(path, { headers = {}, signal } = {}) {
  const res = await (demo ? (await demo).stream(path, headers, signal) : fetch(path, { headers, signal, credentials: 'same-origin', redirect: 'manual' }));
  if (!res.ok) {
    const { status, data } = demo ? res : await answerOf(res);
    const err = new ApiError(status, data);
    signedOut(err);
    throw err;
  }
  if (demo) return yield* res.body;
  const text = new TextDecoder();
  const reader = res.body.getReader();
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) return;
      yield text.decode(value, { stream: true });
    }
  } finally {
    reader.cancel().catch(() => {}); // whoever reads has left
  }
}

// download has the browser save the file at a path. The page asks first whether it may
// (?check=1): a refusal is an ApiError, which the browser would not show.
export async function download(path) {
  if (!demo) {
    await get(`${path}?check=1`);
    return saveFrom(path);
  }
  const { ok, status, data } = await (await demo).download(path);
  if (!ok) throw new ApiError(status, data);
  saveText(data.name, data.text);
}

export const get = (p) => api('GET', p);
export const post = (p, b) => api('POST', p, b ?? {});
export const put = (p, b) => api('PUT', p, b);
export const del = (p) => api('DELETE', p);

// Human-readable message for an error, including validation details.
export function describe(err) {
  if (!(err instanceof ApiError)) return err?.message || String(err);
  if (Array.isArray(err.details)) {
    const lines = err.details.map((d) => (typeof d === 'string' ? d : [d.service, d.setting, d.message].filter(Boolean).join(': ')));
    return `${err.message}:\n• ${lines.join('\n• ')}`;
  }
  return err.message;
}
