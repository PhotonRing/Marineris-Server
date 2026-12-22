// The Overrides in the static demo: same answers as internal/api/overrides.go
// (override-caddy.js has Caddy's rules). There is no YAML library here: the
// demo reads the Authelia Override as `key: value` lines, nested by
// indentation, and refuses the same main keys as internal/authelia/override.go.
import { generatedCaddy, mergeCaddy } from './override-caddy.js';

const ALLOWED = ['default_2fa_method', 'definitions', 'duo_api', 'identity_providers', 'log', 'ntp', 'privacy_policy', 'theme', 'totp', 'webauthn'];
const FORM = 'is set in the Sign-in settings form';
const REFUSED = {
  access_control: 'access rules come from the Routes page',
  authentication_backend: 'Users are managed by Marineris',
  identity_validation: 'is managed by Marineris',
  server: 'is managed by Marineris',
  storage: 'is managed by Marineris',
  regulation: `the Login ban ${FORM}`,
  password_policy: FORM,
  session: `${FORM} or managed by Marineris`,
  notifier: 'e-mail is set in the Server e-mail form',
  certificates_directory: 'would change which mail servers are trusted',
  telemetry: 'would open an unprotected port to other containers',
};
const between = (lo, hi) => (v) => (/^\d+$/.test(v) && +v >= lo && +v <= hi ? '' : `must be a number between ${lo} and ${hi}`);
const VALUES = {
  'totp.skew': between(0, 2),
  'totp.period': between(15, 60),
  'totp.disable_reuse_security_policy': (v) => (v === 'false' ? '' : 'would weaken the second factor: a code could be used twice'),
  'log.level': (v) => (['info', 'warn', 'error'].includes(v) ? '' : 'must be "info", "warn" or "error": the others write addresses that may hold tokens to the log'),
  'log.file_path': () => "Authelia logs to its container's log",
  'webauthn.selection_criteria.user_verification': (v) => (['preferred', 'required'].includes(v) ? '' : 'would weaken the second factor: must be "preferred" or "required"'),
};

// The settings of a text, as [path, value] pairs; throws { key, why }.
function parse(text) {
  const out = [];
  const open = []; // the sections the line is in: { indent, key }
  for (const line of text.split('\n')) {
    if (!line.trim() || line.trim().startsWith('#')) continue;
    const m = line.match(/^( *)([^\s:]+):(?:\s+(.*?))?\s*$/);
    if (!m) throw { key: '', why: 'the demo only reads "key: value" lines, nested by indentation' };
    const indent = m[1].length;
    while (open.length && open.at(-1).indent >= indent) open.pop();
    const path = [...open.map((s) => s.key), m[2]];
    const key = path.join('.');
    const value = (m[3] ?? '').replace(/\s+#.*$/, '');
    // Inline maps, lists, anchors and text blocks: the server reads them.
    if (/^[{[&*!|>]/.test(value)) throw { key: '', why: 'the demo only reads "key: value" lines, nested by indentation' };
    if (!/^[a-z0-9_-]+$/.test(m[2])) throw { key, why: 'is not a valid key: only lowercase letters, digits, "_" and "-"' };
    if (path.length === 1 && !ALLOWED.includes(m[2]) && !REFUSED[m[2]]) throw { key, why: 'is not a key an Override may set' };
    if (!value) {
      open.push({ indent, key: m[2] });
      continue;
    }
    const why = REFUSED[path[0]] || (/(secret|key|password|_file)$/.test(m[2]) ? 'secrets cannot be set in an Override' : VALUES[key]?.(value));
    if (why) throw { key, why };
    out.push([path, value]);
  }
  const on = (k) => out.some(([p, v]) => p.join('.') === k && v === 'true');
  if (on('totp.disable') && on('webauthn.disable')) throw { key: 'webauthn.disable', why: 'TOTP and WebAuthn cannot both be off: no second factor would be left' };
  if (!out.length) throw { key: '', why: 'the Override is empty: delete it instead' };
  return out;
}

// Sets one value in the generated file, whose keys are sorted.
function set(lines, path, value) {
  let start = 0;
  let end = lines.indexOf('---') < 0 ? lines.length : lines.indexOf('---') - 1;
  path.forEach((key, depth) => {
    const pad = '    '.repeat(depth);
    const last = depth === path.length - 1;
    const keyOf = (i) => (lines[i].startsWith(pad) ? lines[i].slice(pad.length).match(/^([a-z0-9_-]+):/)?.[1] : undefined);
    let at = start;
    while (at < end && !(keyOf(at) >= key)) at++;
    let next = at + 1;
    if (at < end && keyOf(at) === key) {
      while (next < end && (lines[next].startsWith(`${pad} `) || lines[next] === '')) next++;
    } else {
      lines.splice(at, 0, `${pad}${key}:`);
      end++;
    }
    if (last) lines.splice(at, next - at, `${pad}${key}: ${value}`);
    start = at + 1;
    end = next;
  });
}

function merge(generated, text) {
  const lines = generated.split('\n');
  for (const [path, value] of parse(text)) set(lines, path, value);
  return lines.join('\n');
}

// A unified diff with three lines around each change.
function unified(before, after) {
  const a = before.split('\n');
  const b = after.split('\n');
  const common = Array.from({ length: a.length + 1 }, () => new Array(b.length + 1).fill(0));
  for (let i = a.length - 1; i >= 0; i--) for (let j = b.length - 1; j >= 0; j--) common[i][j] = a[i] === b[j] ? common[i + 1][j + 1] + 1 : Math.max(common[i + 1][j], common[i][j + 1]);
  const ops = [];
  for (let i = 0, j = 0; i < a.length || j < b.length; ) {
    if (i < a.length && j < b.length && a[i] === b[j]) ops.push([' ', a[i], i++, j++]);
    else if (i < a.length && (j === b.length || common[i + 1][j] >= common[i][j + 1])) ops.push(['-', a[i], i++, j]);
    else ops.push(['+', b[j], i, j++]);
  }
  const near = (n) => ops.slice(Math.max(0, n - 3), n + 4).some(([sign]) => sign !== ' ');
  const out = [];
  for (let n = 0; n < ops.length; n++) {
    if (!near(n)) continue;
    let stop = n;
    while (stop < ops.length && near(stop)) stop++;
    const hunk = ops.slice(n, stop);
    const count = (sign) => hunk.filter(([s]) => s !== sign).length;
    out.push(`@@ -${hunk[0][2] + 1},${count('+')} +${hunk[0][3] + 1},${count('-')} @@`, ...hunk.map(([sign, line]) => sign + line));
    n = stop;
  }
  return out.length ? `--- before\n+++ after\n${out.join('\n')}\n` : '';
}

export function overrides({ db, ok, fail, notFound, audit, applied }) {
  const mayEdit = () => !!(db.session?.rights?.owner || db.session?.rights?.proxy_admin);
  const refusal = ({ key, why }) => (key ? `${key}: ${why}` : why);
  const state = (component) => {
    const o = db.overrides[component];
    return o ? { set: true, updated_by: o.updated_by, updated_at: o.updated_at, suspended: !!o.suspended } : { set: false };
  };
  const view = (component) => ok({ ...state(component), text: db.overrides[component]?.text ?? '' });
  // The configuration of a component, with its Override for those who may
  // see it.
  const generated = (component) => (component === 'caddy' ? generatedCaddy(db) : db.configs[component]);
  const merged = (component, text) => (component === 'caddy' ? mergeCaddy(db, text) : merge(db.configs.authelia, text));
  const content = (component) => {
    const o = db.overrides[component];
    if (!o || o.suspended || !mayEdit()) return generated(component);
    try {
      return merged(component, o.text);
    } catch {
      return generated(component); // it no longer fits
    }
  };

  // Like configmgr/suspend.go: after a change, an Override that no longer
  // fits is suspended, and stays so until it is saved again or deleted.
  const check = (component, reason) => {
    const o = db.overrides[component];
    if (!o || o.suspended) return;
    try {
      merged(component, o.text);
    } catch (err) {
      o.suspended = refusal(err);
      audit('override.suspend', component, `after: ${reason}`);
    }
  };
  // What the session says of it, to those who may edit.
  const suspended = () => (mayEdit() ? { suspended_overrides: Object.entries(db.overrides).filter(([, o]) => o.suspended).map(([component, o]) => ({ component, reason: o.suspended })).sort((a, b) => a.component.localeCompare(b.component)) } : {});
  const cleared = (component, how) => db.overrides[component]?.suspended && audit('override.unsuspend', component, how);

  // The Override a version was made with, as recorded in the history.
  const recorded = (component) => {
    const o = db.overrides[component];
    return o ? { text: o.text, suspended: !!o.suspended } : null;
  };
  // Like overrideOf in configmgr/restore.go; throws what refuses it.
  const restore = (component, was, id) => {
    const cur = recorded(component);
    if (was && !was.suspended) merged(component, was.text);
    if (was?.text === cur?.text && was?.suspended === cur?.suspended) return was?.suspended ? 'suspended' : 'unchanged';
    if (!!was?.suspended !== !!cur?.suspended) audit(was?.suspended ? 'override.suspend' : 'override.unsuspend', component, `version ${id} restored`);
    if (!was) {
      delete db.overrides[component];
      return 'removed';
    }
    db.overrides[component] = { text: was.text, updated_by: db.session.user.username, updated_at: new Date().toISOString(), ...(was.suspended ? { suspended: `it was already suspended in version ${id}, which was restored` } : {}) };
    return was.suspended ? 'suspended' : 'restored';
  };

  const guarded = (handler) => (p, b) => {
    if (!mayEdit()) return fail(403, 'not_allowed', 'you are not allowed to do this');
    return db.configs[p.component] ? handler(p.component, b) : notFound();
  };
  const routes = [
    ['GET', '/api/config/overrides/{component}', guarded(view)],
    ['PUT', '/api/config/overrides/{component}', guarded((component, b) => {
      try {
        merged(component, b.text);
      } catch (err) {
        return fail(400, 'override_refused', refusal(err), { key: err.key });
      }
      cleared(component, 'saved again');
      db.overrides[component] = { text: b.text, updated_by: db.session.user.username, updated_at: new Date().toISOString() };
      audit('override.save', component);
      applied('Override saved', [component]);
      return view(component);
    })],
    ['DELETE', '/api/config/overrides/{component}', guarded((component) => {
      if (!db.overrides[component]) return notFound();
      cleared(component, 'deleted');
      delete db.overrides[component];
      audit('override.delete', component);
      applied('Override deleted', [component]);
      return ok({ ok: true });
    })],
    ['POST', '/api/config/components/{component}/preview', guarded((component, b) => {
      try {
        return ok({ valid: true, errors: [], diff: unified(generated(component), merged(component, b.override)) });
      } catch (err) {
        return ok({ valid: false, errors: [refusal(err)], diff: '' });
      }
    })],
  ];
  return { routes, content, check, suspended, mayEdit, refusal, recorded, restore, states: () => ({ caddy: state('caddy'), authelia: state('authelia') }) };
}
