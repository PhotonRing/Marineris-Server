// The Overrides in the static demo: same answers as internal/api/overrides.go
// (override-caddy.js has Caddy's rules). There is no YAML library here: the
// demo reads the Authelia Override as `key: value` lines, nested by
// indentation, and refuses the same settings as internal/authelia/override.go
// (overrides.test.js compares both on the refusals the Go tests record).
import { generatedCaddy, mergeCaddy } from './override-caddy.js';

const ALLOWED = ['default_2fa_method', 'definitions', 'duo_api', 'identity_providers', 'log', 'ntp', 'privacy_policy', 'theme', 'totp', 'webauthn'];
const FORM = 'is set in the Authelia settings form';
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
const FACTORS = 'would weaken the second factor';
const DEMO_ONLY = 'the demo only reads "key: value" lines, nested by indentation';
// A value is { text, quoted }, or null when the line has none.
const isBool = (v) => (v && !v.quoted && /^(true|True|TRUE|false|False|FALSE)$/.test(v.text) ? '' : 'must be true or false');
const isOn = (v) => !!v && !isBool(v) && v.text.toLowerCase() === 'true';
const between = (lo, hi) => (v) => (v && !v.quoted && /^\d+$/.test(v.text) && +v.text >= lo && +v.text <= hi ? '' : `must be a number between ${lo} and ${hi}`);
const MAPPING = 'must be a mapping (key: value)';
const isFalse = (why) => (v) => (v && !isBool(v) && !isOn(v) ? '' : `must be false: ${why}`);
const VALUES = {
  identity_providers: (v) => (v instanceof Map ? '' : MAPPING),
  'identity_providers.oidc': (v) => (v === null || v instanceof Map ? '' : MAPPING),
  'identity_providers.oidc.enable_pkce_plain_challenge': isFalse('apps must prove themselves with S256'),
  'identity_providers.oidc.enable_client_debug_messages': isFalse("apps would receive Authelia's internal errors"),
  'totp.disable': isBool,
  'webauthn.disable': isBool,
  'totp.skew': between(0, 2),
  'totp.period': between(15, 60),
  'totp.allowed_periods': () => 'must be a list',
  'totp.disable_reuse_security_policy': (v) => (!isBool(v) && !isOn(v) ? '' : `${FACTORS}: a code could be used twice`),
  'log.level': (v) => (['info', 'warn', 'error'].includes(v?.text) ? '' : 'must be "info", "warn" or "error": the others write addresses that may hold tokens to the log'),
  'log.file_path': () => "Authelia logs to its container's log",
  'webauthn.selection_criteria.user_verification': (v) => (['preferred', 'required'].includes(v?.text) ? '' : `${FACTORS}: must be "preferred" or "required"`),
  'webauthn.user_verification': () => 'use webauthn.selection_criteria.user_verification',
};
const KEYS = 'the signing key and the HMAC secret are made by Marineris, for the clients of the OIDC clients page';
// Refused whatever their value.
const PATHS = {
  'identity_providers.oidc.clients': 'clients are managed on the OIDC clients page',
  'identity_providers.oidc.authorization_policies': 'who may sign in to a client is set on the OIDC clients page',
  'identity_providers.oidc.claims_policies.marineris': "this name is Marineris's own, for the clients of the OIDC clients page",
  'identity_providers.oidc.hmac_secret': KEYS,
  'identity_providers.oidc.jwks': KEYS,
  'identity_providers.oidc.issuer_private_key': KEYS,
  'identity_providers.oidc.issuer_certificate_chain': KEYS,
};

// The text as nested Maps, whose other values are { text, quoted } or null;
// throws { key, why }.
function parse(text) {
  if (new TextEncoder().encode(text).length > 64 << 10) throw { key: '', why: 'the Override is longer than 64 KiB' };
  const root = new Map();
  const open = [{ indent: 0, map: root, lines: new Map() }]; // the sections the line is in
  let parent = null; // { map, key, indent } of a line that ends with ":"
  text.split('\n').forEach((line, n) => {
    if (!line.trim() || line.trim().startsWith('#')) return;
    const m = line.match(/^( *)([^\s:]+):(?:\s+(.*?))?\s*$/);
    if (!m) throw { key: '', why: DEMO_ONLY };
    const indent = m[1].length;
    if (parent && indent > parent.indent) {
      const map = new Map();
      parent.map.set(parent.key, map);
      open.push({ indent, map, lines: new Map() });
    }
    while (open.length > 1 && open.at(-1).indent > indent) open.pop();
    const { map, lines, indent: expected } = open.at(-1);
    const [, , key, raw = ''] = m;
    const value = raw.replace(/(^|\s+)#.*$/, '');
    // Lists, inline maps, anchors, escapes...: the server reads them.
    const quoted = value.match(/^'([^']*)'$|^"([^"\\]*)"$/);
    if (indent !== expected || /^["'?-]/.test(key) || key === '<<' || (!quoted && /^[{[&*!|>"'%@`-]|: /.test(value) && !/^-\d+$/.test(value))) throw { key: '', why: DEMO_ONLY };
    if (lines.has(key)) throw { key: '', why: `yaml: unmarshal errors:\n  line ${n + 1}: mapping key "${key}" already defined at line ${lines.get(key)}` };
    lines.set(key, n + 1);
    map.set(key, value && !/^(~|null|Null|NULL)$/.test(value) ? { text: quoted ? (quoted[1] ?? quoted[2]) : value, quoted: !!quoted } : null);
    parent = value ? null : { map, key, indent };
  });
  if (!root.size) throw { key: '', why: 'the Override is empty: delete it instead' };
  return root;
}

const sortedKeys = (map) => [...map.keys()].sort();

// Like checkOverride in internal/authelia/override.go.
function check(map, path = []) {
  for (const k of sortedKeys(map)) {
    const v = map.get(k);
    const at = [...path, k];
    const key = at.join('.');
    const refuse = (why, name = key) => {
      throw { key: name, why };
    };
    if (!/^[a-z0-9_-]+$/.test(k)) refuse('is not a valid key: only lowercase letters, digits, "_" and "-"');
    if (!path.length && !ALLOWED.includes(k)) {
      if (!Object.hasOwn(REFUSED, k)) refuse('is not a key an Override may set');
      refuse(REFUSED[k], v instanceof Map ? `${k}.${sortedKeys(v)[0]}` : k);
    }
    if (Object.hasOwn(PATHS, key)) refuse(PATHS[key]);
    if (/(secret|key|password|_file)$/.test(k)) refuse('secrets cannot be set in an Override');
    const why = Object.hasOwn(VALUES, key) && VALUES[key](v);
    if (why) refuse(why);
    if (v instanceof Map) check(v, at);
  }
}

// Like fitOIDC in internal/authelia/override.go: Authelia refuses an oidc
// section without clients. Tells whether settings were left out.
function fitOIDC(patch, hasClients) {
  const providers = patch.get('identity_providers');
  if (!providers) return false;
  const some = !!providers.get('oidc')?.size;
  if (!some || !hasClients) providers.delete('oidc');
  if (!providers.size) patch.delete('identity_providers');
  return some && !hasClients;
}
// The generated file has the section only while a client is enabled.
const withClients = (generated) => generated.split('\n').includes('identity_providers:');

export const noteAuthelia = (generated, text) =>
  fitOIDC(parse(text), withClients(generated)) ? 'identity_providers.oidc is left out while no OIDC client is enabled, because Authelia refuses it then. Authelia checks and applies it once a client is enabled' : '';

// The settings of a text, as [path, value] pairs. isSection tells whether the
// generated file has a mapping at a path.
function settings(text, isSection, hasClients) {
  const patch = parse(text);
  check(patch);
  fitOIDC(patch, hasClients);
  const out = [];
  const walk = (map, path) => {
    for (const k of sortedKeys(map)) {
      const v = map.get(k);
      const at = [...path, k];
      if (v instanceof Map) walk(v, at);
      else if (isSection(at)) throw { key: at.join('.'), why: MAPPING };
      else out.push([at, v === null ? 'null' : v.quoted ? `'${v.text}'` : v.text]);
    }
  };
  walk(patch, []);
  if (isOn(patch.get('totp')?.get?.('disable')) && isOn(patch.get('webauthn')?.get?.('disable'))) throw { key: 'webauthn.disable', why: 'TOTP and WebAuthn cannot both be off: no second factor would be left' };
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

export function mergeAuthelia(generated, text) {
  const lines = generated.split('\n');
  // A mapping has no value on its own line, and deeper lines below it.
  const isSection = (path) => {
    let at = -1;
    for (const [depth, key] of path.entries()) {
      const pad = '    '.repeat(depth);
      at = lines.findIndex((l, i) => i > at && l.startsWith(`${pad}${key}:`));
      if (at < 0 || lines.slice(0, at).lastIndexOf('---') >= 0) return false;
    }
    return /:$/.test(lines[at]) && /^ +[a-z0-9_-]+:/.test(lines[at + 1]);
  };
  for (const [path, value] of settings(text, isSection, withClients(generated))) set(lines, path, value);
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
  const merged = (component, text) => (component === 'caddy' ? mergeCaddy(db, text) : mergeAuthelia(db.configs.authelia, text));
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
  const recheck = (component, reason) => {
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
        const diff = unified(generated(component), merged(component, b.override));
        const note = component === 'authelia' ? noteAuthelia(db.configs.authelia, b.override) : '';
        return ok({ valid: true, errors: [], diff, ...(note && { note }) });
      } catch (err) {
        return ok({ valid: false, errors: [refusal(err)], diff: '' });
      }
    })],
  ];
  return { routes, content, check: recheck, suspended, mayEdit, refusal, recorded, restore, states: () => ({ caddy: state('caddy'), authelia: state('authelia') }) };
}
