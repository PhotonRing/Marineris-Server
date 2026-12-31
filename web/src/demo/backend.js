// In-browser backend of the static demo. It answers the UI's API calls from
// sample data kept in memory (lost on reload), mimicking the real server:
// same response shapes, validation of the main inputs, configuration
// history and audit log. Nothing leaves the browser.
import { checkTarget } from './override-caddy-schema.js';
import { seed } from './data.js';
import { emailRoutes } from './email.js';
import { emailError, emailShared } from './emails.js';
import { crowdsec } from './crowdsec/index.js';
import { logsOf } from './livelogs.js';
import { knownPeriod, measurements } from './measurements.js';
import { oidcClients } from './oidc.js';
import { overrides } from './override.js';
import { parseYaml } from './yaml.js';
import { parseServices, editService, topVolumes } from './compose.js';
import { editShares, sharesOf } from './shares.js';
import { notMounted } from './shareerrors.js';
import { envFileReaders } from './smb.js';
import { listed, volumeOf, missingVolumes, recreateShares, renameVolumes, shareHeld, sharesToApply, volumeChanges } from './volumechanges.js';
import { stackVolumes } from './volumes.js';
import { checkStack, imagesOf, isReadable, lockedVolumes, volumesOf } from './policy.js';
import { keepAccepted, review, sameSettings, settingKey, unsafeSettings } from './acceptance.js';
import { askRegistry, checkState, imageToRun, isPinned, refusedSchedule, scheduleText } from './updatecheck.js';
import { MEMORY_TOTAL, DISKS, PROCESSORS } from './usage.js';
import { isUp } from '../lib/containerstate.js';
import { isUpdating } from '../lib/stackupdate.js';
import { alertsOf } from './alerts.js';
import { alertSettings } from './alertsettings.js';
import { heartbeatRoutes } from './heartbeat.js';
import { webhookRoutes } from './webhooks.js';
import { sharedText, titleError, visibleTextError } from '../lib/titles.js';

const BIND_ROOTS = ['/srv', '/mnt', '/media'];

const db = seed();
let nextId = 100;
let confirmedAt = 0; // the last time the visitor confirmed their identity

const ok = (data) => ({ ok: true, status: 200, data });
const fail = (status, code, error, details) => ({ ok: false, status, data: { code, error, ...(details ? { details } : {}) } });
const notFound = () => fail(404, 'not_found', 'not found');
const unauthenticated = () => fail(401, 'unauthenticated', 'not signed in');
const notInDemo = (what) => fail(400, 'demo', `${what} needs a real server: not available in the demo.`);
// What a step-up route answers until the visitor has confirmed their identity.
const unconfirmed = () => (Date.now() - confirmedAt > 10 * 60000 ? fail(403, 'reauth_required', 'confirm your identity to continue') : null);
const iso = () => new Date().toISOString();

function audit(action, target, details = '', success = true, actor = 'admin') {
  db.audit.unshift({ id: nextId++, at: iso(), actor, ip: actor === 'admin' ? '203.0.113.24' : '', action, target, success, details });
}

// Every change goes through "validate, snapshot, apply" on the real server:
// record it in the configuration history.
function applied(reason, components = ['caddy'], hasInputs = true) {
  for (const component of components) {
    for (const v of db.history) if (v.component === component && v.status === 'applied') v.status = 'superseded';
    const v = { id: nextId++, component, created_at: iso(), actor: 'admin', reason, status: 'applied', error: '' };
    db.history.unshift(v);
    override.check(component, reason);
    if (hasInputs) v.inputs = { override: override.recorded(component), authelia: { ...db.authelia } };
  }
}

const override = overrides({ db, ok, fail, notFound, audit, applied });
const oidc = oidcClients({ db, ok, fail, notFound, audit, applied, unconfirmed, newID: () => nextId++, resolveAccess, admits, accessText });
const history = measurements(db);
const shield = crowdsec({ db, ok, fail, audit, applied, unconfirmed });

const HOST = /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$/;
const inDomain = (host) => db.domains.some((d) => host === d.name || host.endsWith('.' + d.name));

// Like applyAccess in internal/api/resources.go: a route's access level and
// Allow-list, or a field error.
function routeAccess(b) {
  if (b.auth === 'admins') return { err: fail(400, 'invalid', 'auth: "admins" is gone: use "restricted" with the admins Group on the Allow-list', { field: 'auth' }) };
  if (!['none', 'authelia', 'restricted'].includes(b.auth)) return { err: fail(400, 'invalid', 'auth: must be none (Public), authelia (Signed-in) or restricted', { field: 'auth' }) };
  return resolveAccess('route', b);
}

// Like resolveAccess in internal/api/access.go: the Allow-list of a route or
// client (Group names and User ids in the request), or a field error.
function resolveAccess(what, b) {
  const refuse = (why) => ({ err: fail(400, 'invalid', `allow_list: ${why}`, { field: 'allow_list' }) });
  const groups = b.allow_list?.groups || [];
  const users = b.allow_list?.users || [];
  if (b.auth !== 'restricted') {
    if (groups.length || users.length) return refuse(`only a Restricted ${what} has an Allow-list`);
    return { allow: { groups: [], users: [] } };
  }
  if (!groups.length && !users.length) return refuse(`a Restricted ${what} admits at least one User or Group`);
  const known = [...BUILTIN_GROUPS, ...db.groupNames];
  const bad = groups.find((g) => !known.includes(g));
  if (bad) return refuse(`unknown Group "${bad}"`);
  const unknown = users.find((id) => !db.users.some((u) => u.id === id));
  if (unknown !== undefined) return refuse(`unknown User ${unknown}`);
  const allowed = db.users.filter((u) => users.includes(u.id)).sort((x, y) => x.username.localeCompare(y.username));
  return { allow: { groups: [...new Set(groups)].sort().map((name) => ({ id: groupId(name), name })), users: allowed.map((u) => ({ id: u.id, username: u.username, display_name: u.display_name })) } };
}

// Everything with an Allow-list, and who is on it: like store.AllowList.Holds.
const withAllowList = () => [...db.routes, ...db.oidcClients];
const holds = (item, u) => ({
  direct: item.allow_list.users.some((x) => x.id === u.id),
  groups: item.allow_list.groups.map((g) => g.name).filter((g) => u.groups.includes(g)),
});

// The OIDC clients a change concerns: like store.ClientRefs.
const clientRefs = (concerned) => db.oidcClients
  .filter(concerned)
  .map((c) => ({ id: c.id, name: c.name }))
  .sort((a, b) => a.name.localeCompare(b.name));

// The audit detail of a deleted User or Group.
function allowListsLeft(routes, clients) {
  const of = [
    ...(routes.length ? [routes.join(', ')] : []),
    ...(clients.length ? [`the OIDC client${clients.length > 1 ? 's' : ''} ${clients.join(', ')}`] : []),
  ];
  return of.length ? `removed from the Allow-list of ${of.join(' and of ')}` : '';
}

function groupId(name) {
  if (!db.groupIds[name]) db.groupIds[name] = Math.max(0, ...Object.values(db.groupIds)) + 1;
  return db.groupIds[name];
}

// Like store.AllowList.Names: Group names, then usernames.
const allowNames = (r) => [...r.allow_list.groups.map((g) => g.name), ...r.allow_list.users.map((u) => u.username)];
// Like accessText in internal/api/access.go: a Group and a User may have the same name.
function accessText(r) {
  if (r.auth !== 'restricted') return r.auth === 'none' ? 'Public' : 'Signed-in';
  const names = [...r.allow_list.groups.map((g) => `Group ${g.name}`), ...r.allow_list.users.map((u) => `User ${u.username}`)];
  return `Restricted to ${names.join(', ') || 'no one'}`;
}

// Like visibilityText in internal/api/access.go.
const visibilityText = (r) => ({ everyone: 'everyone', users: 'Users' })[r.hub.visibility] || 'no one';

// The Hub entry as the server stores it, or why it refuses it. prev is the
// route's: kept without one in the request, but not shown to everyone once the
// route is no longer Public.
function hubEntry(b, prev) {
  if (!b.hub) return { hub: prev?.visibility === 'everyone' && b.auth !== 'none' ? { visibility: 'users' } : {} };
  if (!['hidden', 'users', 'everyone'].includes(b.hub.visibility)) return { err: fail(400, 'invalid', 'visibility: must be hidden, users or everyone', { field: 'visibility' }) };
  if (b.hub.visibility === 'everyone' && b.auth !== 'none') return { err: fail(400, 'invalid', 'visibility: only a Public route can be shown to everyone on the Hub', { field: 'visibility' }) };
  const hub = { ...b.hub, title: sharedText(b.hub.title), subtitle: sharedText(b.hub.subtitle) };
  let why = '';
  if ([...hub.title].length > 64 || [...hub.subtitle].length > 120) why = 'title is limited to 64 characters and subtitle to 120';
  else if (visibleTextError(hub.title)) why = `title ${visibleTextError(hub.title)}`;
  else if (visibleTextError(hub.subtitle)) why = `subtitle ${visibleTextError(hub.subtitle)}`;
  return { hub, err: why ? fail(400, 'invalid', `hub: ${why}`, { field: 'hub' }) : null };
}

function validateRoute(b, self) {
  const errors = [];
  if (!b.name || !/^[a-z0-9][a-z0-9-]{0,62}$/.test(b.name)) return fail(400, 'invalid', 'name: lowercase letters, digits and "-"', { field: 'name' });
  if (!HOST.test(b.host || '')) return fail(400, 'invalid', 'host: is not a valid hostname', { field: 'host' });
  if (db.routes.some((r) => r.name === b.name && r.id !== self)) return fail(409, 'conflict', `a route named "${b.name}" already exists`);
  if (!inDomain(b.host)) errors.push(`route "${b.name}": host "${b.host}" is not inside a managed domain`);
  if (b.host === db.settings.ui_host) errors.push(`route "${b.name}": host "${b.host}" is the UI host`);
  if (b.kind === 'container') {
    const c = db.containers.find((x) => x.name === b.target?.container);
    if (!c) errors.push(`route "${b.name}": container "${b.target?.container}" does not exist`);
    if (!(b.target?.port > 0 && b.target.port < 65536)) errors.push(`route "${b.name}": port must be between 1 and 65535`);
  }
  if (b.kind === 'external' && !/^https?:\/\/[^/]+/.test(b.target?.url || '')) errors.push(`route "${b.name}": the upstream must be an http(s) URL`);
  if (b.kind === 'external' && /\/\/(127\.|localhost|\[::1\])/.test(b.target?.url || '')) errors.push(`route "${b.name}": the upstream must not target localhost`);
  if (b.kind === 'static' && (!b.target?.folder || b.target.folder.includes('..'))) errors.push(`route "${b.name}": the folder must be inside the static directory`);
  // Its own services, as in internal/caddy/own.go.
  const target = b.kind === 'container' ? b.target?.container : b.kind === 'external' && URL.canParse(b.target?.url) ? new URL(b.target.url).hostname : '';
  const own = checkTarget(target || '');
  if (own) return fail(400, 'invalid', `target: ${own}`, { field: 'target' });
  if (errors.length) return fail(400, 'invalid_config', 'the change would produce an invalid configuration', errors);
  return null;
}

// The hosts of the sign-in portal, one per domain.
const portalHosts = () => db.domains.map((d) => `${db.settings.auth_subdomain}.${d.name}`);

const DAY = 86400000;

// When a certificate was issued, in ms: first with its domain or its route, then
// every 60 days, a third of its 90 days before its end. One that was renewed late
// is known.
function issuedAt(name, first) {
  const from = Date.parse(db.renewedLate[name] ?? first.created_at);
  return from + Math.floor((Date.now() - from) / (60 * DAY)) * 60 * DAY;
}

function certificates() {
  const hosts = new Set();
  if (db.settings.ui_host) hosts.add(db.settings.ui_host);
  for (const host of portalHosts()) hosts.add(host);
  for (const r of db.routes) if (r.enabled) hosts.add(r.host);
  const staging = db.settings.acme_staging;
  return [...hosts].sort().map((host) => {
    const d = db.domains.find((x) => host === x.name || host.endsWith('.' + x.name));
    if (!d) return { host, ok: false, days_left: 0, late: false, staging: false, wildcard: false, trusted: false, error: 'no certificate served' };
    // The wildcard certificate of a domain has its bare name too.
    const wildcard = d.wildcard && d.dns_profile_id && (host === d.name || host.split('.').length === d.name.split('.').length + 1);
    const names = wildcard ? [`*.${d.name}`, d.name] : [host];
    const issued = issuedAt(names[0], (!wildcard && db.routes.find((r) => r.host === host)) || d);
    const ends = issued + 90 * DAY;
    return {
      host, ok: true,
      issuer: staging ? '(STAGING) Ersatz Edamame E1' : "Let's Encrypt E6",
      dns_names: names,
      not_before: new Date(issued).toISOString(), not_after: new Date(ends).toISOString(),
      days_left: Math.floor((ends - Date.now()) / DAY), late: false, staging, wildcard: !!wildcard, trusted: !staging,
    };
  });
}

const alerting = alertSettings({ db, ok, fail, audit, unconfirmed });
const alerts = alertsOf({ db, ok, fail, audit, newID: () => nextId++, hasPage: (...of) => hasPage(...of) });

// What could be better (internal/api/notices.go).
function suggestions() {
  const { settings: st, domains, profiles } = db;
  const suggestions = [];
  const suggest = (message, link, more) => suggestions.push({ level: 'info', message, link, ...more });
  const news = newVersion();
  if (news) suggest(`Marineris ${news.version} is available. This server runs ${news.installed}.`, news.upgrade_runbook, { code: 'new_version', new_version: news });
  if (st.acme_staging && !st.acme_directory) suggest("Certificates come from the Let's Encrypt staging CA (not trusted by browsers). Switch to production in Settings once everything works.", '/settings');
  if (!domains.length) suggest('Add your first domain to start serving routes.', '/domains');
  if (!st.ui_host) suggest('The Marineris web interface is only reachable through the SSH tunnel. Set a public UI host in Settings.', '/settings');
  else if (!domains.some((d) => st.ui_host === d.name || st.ui_host.endsWith(`.${d.name}`))) suggest(`The public UI host ${st.ui_host} is not served yet: add its domain.`, '/domains');
  if (!st.ui_protect_with_authelia) suggest('The public Marineris web interface is not protected by Authelia.', '/settings');
  for (const p of profiles) {
    if (!p.last_test_at) suggest(`DNS profile "${p.name}" has never been tested.`, '/dns');
  }
  return suggestions;
}

// The version to announce, or null.
const newVersion = () => (db.settings.update_check_enabled ? db.newVersion : null);

function overview() {
  return {
    alerts: alerts.open(), suggestions: suggestions(), acme_staging: db.settings.acme_staging,
    containers: { running: db.containers.filter((c) => c.state === 'running').length, total: db.containers.length },
    dns_profiles: db.profiles.length, docker_ok: true, domains: db.domains.length,
    routes: { enabled: db.routes.filter((r) => r.enabled).length, total: db.routes.length },
    stacks: db.stacks.length, version: db.version,
  };
}

// The Hub's widgets: the same server as on the graphs of the Status dashboard.
function stats() {
  const now = history.present();
  return {
    time: iso(), timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC', utc_offset: -new Date().getTimezoneOffset() * 60,
    hostname: 'homelab', cpu_percent: now.cpu, cpus: PROCESSORS, load1: +((now.cpu * PROCESSORS) / 100).toFixed(2),
    mem_total: MEMORY_TOTAL, mem_used: now.memory,
    disk_total: DISKS.data, disk_used: now.disk,
    net_rx_rate: now.in, net_tx_rate: now.out, net_host: true,
    uptime_seconds: (Date.now() - db.started) / 1000,
  };
}

// A route's icon: its own, else the stack or service it links to, else (a
// route to a stack's container) its service's (internal/api/hub.go).
function routeIcon(r) {
  if (db.icons.has(r.id)) return db.icons.get(r.id);
  let link = r.hub.icon_link || '';
  if (!link && r.kind === 'container') {
    const c = db.containers.find((x) => x.name === r.target.container && x.stack && x.service);
    if (c) link = `${c.stack}/${c.service}`;
  }
  if (!link) return '';
  if (!link.includes('/')) {
    const s = db.stacks.find((x) => x.name === link);
    if (!s) return '';
    link = `${link}/${stackServices(s).main}`;
  }
  return db.serviceIcons.get(link) || '';
}

// Like store.Access.Admits: Public and Signed-in for every User, Restricted only
// for the Users on the Allow-list, directly or through a Group (no implicit
// access for Administrators).
function admits(item, u) {
  if (item.auth !== 'restricted') return true;
  const { direct, groups } = holds(item, u);
  return direct || groups.length > 0;
}

// The stack a route belongs to: that of its target container, when it is a
// managed stack (internal/api/hub.go routeStack).
function routeStack(r) {
  if (r.kind !== 'container') return '';
  const c = db.containers.find((x) => x.name === r.target?.container && x.stack);
  return c && db.stacks.some((s) => s.name === c.stack) ? c.stack : '';
}

// The OIDC client linked to a route.
const clientOf = (r) => db.oidcClients.find((c) => c.route_id === r.id);
// Whether a route is a tile on u's Hub: like store.Route.OnUsersHub.
const onUsersHub = (r, u) => r.enabled && r.hub.visibility !== 'hidden' && admits(r, u);

// Whether a route is a tile on the Visitors' Hub: like store.Route.OnVisitorsHub.
const onVisitorsHub = (r) => r.enabled && r.hub.visibility === 'everyone' && r.auth === 'none';

const tileURL = (r) => `https://${r.host}${r.path_prefix || ''}/`;
const byTitle = (a, b) => a.title.localeCompare(b.title);

// Like internal/api/visitors.go: all that people who are not signed in are told.
function visitorsHub() {
  if (!db.settings.hub_open_to_visitors) return notFound();
  const { name, accent, images } = db.brand;
  return ok({
    title: db.settings.hub_title, background: db.settings.hub_background,
    brand: { name: name || 'Marineris', accent, ...images },
    tiles: db.routes.filter(onVisitorsHub)
      .map((r) => ({ id: r.id, title: r.hub.title || r.name, subtitle: r.hub.subtitle, url: tileURL(r), icon: routeIcon(r) }))
      .sort(byTitle),
  });
}

// Like internal/api/hub.go: the User's tiles, and the widgets only for
// Administrators.
function hub() {
  const admin = !!db.session?.rights?.administrator;
  const me = db.users.find((u) => u.id === db.session?.user?.id) || db.session?.user;
  return {
    title: db.settings.hub_title, widgets: admin ? db.settings.hub_widgets : [], background: db.settings.hub_background,
    tiles: db.routes
      .filter((r) => me && onUsersHub(r, me))
      .map((r) => ({ id: r.id, title: r.hub.title || r.name, subtitle: r.hub.subtitle, url: tileURL(r), auth: r.auth, ...(routeIcon(r) ? { icon: routeIcon(r) } : {}) }))
      .sort(byTitle),
  };
}

// The volumes of the locked stacks, besides the one named self.
const othersVolumes = (self) => db.stacks.filter((s) => s.acceptances.length && s.name !== self).flatMap(lockedVolumes);
// The volumes Docker has of the other stacks, which take theirs along when renamed.
const ownedByOthers = (self) => db.volumes.filter((v) => v.stack !== self && db.stacks.some((s) => s.name === v.stack));
const stackFindings = ({ name, compose, env }, self = name) => {
  const found = checkStack({ name: name || 'check', compose: compose || '', env, roots: BIND_ROOTS, networks: db.networks, containers: db.containers, volumes: db.volumes, ownPaths: ['/opt/marineris/src/deploy'], portalHosts: portalHosts(), locked: othersVolumes(self), owned: ownedByOthers(self) });
  return name === OWN_PROJECT ? [...found, { setting: 'name', value: name, message: ownProject, level: 'refused' }] : found;
};
// Removes the volumes of a deleted stack and returns those that stay.
function removeVolumesOf(name) {
  const { going, kept } = stackVolumes(db, name);
  db.volumes = db.volumes.filter((v) => !going.includes(v));
  return kept;
}

// The findings of a stack and its state, given what the Owner accepted.
const stackReview = (s, accepted = s.acceptances) => review(stackFindings(s), accepted);

// Why a stack is not deployed, or undefined.
function stackBlocked(findings) {
  const blocking = findings.filter((f) => !f.accepted);
  if (!blocking.length) return;
  if (blocking.every((f) => f.level === 'unsafe')) return fail(422, 'waits_for_owner', 'the stack waits for the Owner, who alone can accept its unsafe settings', blocking);
  return fail(422, 'policy', 'the stack violates the security policy', blocking);
}

const stackChanged = () => fail(409, 'stack_changed', 'the stack changed meanwhile, nothing was saved: reload it and try again');
const stackVersion = (s) => JSON.stringify([s.compose, s.env]);

function stackDetail(s) {
  const { acceptances: _, automatic: __, ...shown } = s;
  return { ...shown, reserved: s.name === OWN_PROJECT, version: stackVersion(s), locked: !!s.acceptances.length, images: imagesOf(s.compose, s.env), ...stackReview(s) };
}

// Saves a stack, without the acceptances that match no finding any more. A file
// that cannot be read keeps them all. Returns what the answer adds.
function saveStack(s, change) {
  Object.assign(s, change, { updated_at: iso() });
  const findings = stackFindings(s);
  if (isReadable(s.compose, s.env) && findings.every((f) => f.setting)) s.acceptances = keepAccepted(findings, s.acceptances);
  return settleAutomatic(s);
}

// Whether a stack has an unsafe setting, accepted or not.
const isUnsafe = (s) => s.acceptances.length > 0 || stackFindings(s).some((f) => f.level === 'unsafe');

// The services updated automatically: same rules as internal/store/automatic.go.
// s.automatic has, by service, whether the stack was unsafe when it was chosen.
const automaticOf = (s, unsafe = isUnsafe(s)) => Object.keys(s.automatic || {}).filter((name) => s.automatic[name] || !unsafe);

// Ends the choices that no longer hold, and returns { automatic_off } with those
// an unsafe setting ended.
function settleAutomatic(s) {
  if (!isReadable(s.compose, s.env)) return {};
  const has = parseServices(s.compose).map((d) => d.name);
  const unsafe = isUnsafe(s);
  const end = (names, why) => {
    for (const name of names) {
      delete s.automatic[name];
      audit('stack.service.automatic', `${s.name}/${name}`, `off: ${why}`, true, 'Marineris');
    }
  };
  const chosen = Object.keys(s.automatic || {});
  end(chosen.filter((name) => !has.includes(name)), 'the stack no longer has this service');
  if (!unsafe) {
    for (const name of Object.keys(s.automatic || {})) s.automatic[name] = false;
    return {};
  }
  const off = chosen.filter((name) => has.includes(name) && !s.automatic[name]);
  end(off, 'the stack has an unsafe setting');
  return off.length ? { automatic_off: off } : {};
}

// Refuses a change of a locked stack to anyone but the Owner.
function lockedOut(s) {
  if (s.acceptances.length && !db.session?.rights?.owner) return fail(403, 'stack_locked', 'the Owner accepted unsafe settings of this stack: only the Owner can edit, rename or delete it');
}

// The Authelia settings: same ranges and messages as internal/authelia/settings.go.
const AUTHELIA_LIMITS = {
  inactivity: { min: 300, max: 86400, duration: true, off: false },
  expiration: { min: 3600, max: 30 * 86400, duration: true, off: false },
  remember_me: { min: 86400, max: 30 * 86400, duration: true, off: true },
  ban_retries: { min: 3, max: 10, duration: false, off: false },
  ban_window: { min: 60, max: 3600, duration: true, off: false },
  ban_time: { min: 300, max: 7 * 86400, duration: true, off: false },
  password_min_length: { min: 12, max: 64, duration: false, off: false },
  password_min_score: { min: 1, max: 4, duration: false, off: true },
};
// Authelia's notation: 30m, 12h, 7d.
const short = (s) => { const [n, u] = [[86400, 'd'], [3600, 'h'], [60, 'm'], [1, 's']].find(([size]) => s % size === 0); return s / n + u; };
const autheliaValue = (k, v) => (AUTHELIA_LIMITS[k].off && !v ? 'off' : AUTHELIA_LIMITS[k].duration ? short(v) : String(v));

function refusedAuthelia(b) {
  const refuse = (field, why) => fail(400, 'invalid', `${field}: ${why}`, { field });
  for (const [k, l] of Object.entries(AUTHELIA_LIMITS)) {
    const show = l.duration ? short : String;
    if ((b[k] < l.min || b[k] > l.max) && !(l.off && b[k] === 0)) return refuse(k, `must be between ${show(l.min)} and ${show(l.max)}${l.off ? ', or 0 for off' : ''}`);
  }
  if (b.expiration < b.inactivity) return refuse('expiration', `must be at least the inactivity (${short(b.inactivity)})`);
  if (b.ban_time < b.ban_window) return refuse('ban_time', `must be at least the window failed sign-ins are counted in (${short(b.ban_window)})`);
  return null;
}

// What changes from the present settings to b, for the audit log.
const autheliaDiff = (b) => Object.keys(AUTHELIA_LIMITS).filter((k) => b[k] !== db.authelia[k]).map((k) => `${k}: ${autheliaValue(k, db.authelia[k])} → ${autheliaValue(k, b[k])}`).join('; ');

function setAuthelia(b) {
  db.authelia = { ...b };
  if (db.session) db.session.password_policy = { min_length: b.password_min_length, min_score: b.password_min_score };
  const set = (key, v) => { db.configs.authelia = db.configs.authelia.replace(new RegExp(`^(    ${key}: ).*$`, 'm'), `$1${v}`); };
  set('inactivity', short(b.inactivity));
  set('expiration', short(b.expiration));
  set('remember_me', b.remember_me ? short(b.remember_me) : -1);
  set('max_retries', b.ban_retries);
  set('find_time', short(b.ban_window));
  set('ban_time', short(b.ban_time));
  const policy = b.password_min_score
    ? `    zxcvbn:\n        enabled: true\n        min_score: ${b.password_min_score}\n`
    : `    standard:\n        enabled: true\n        max_length: 256\n        min_length: ${b.password_min_length}\n`;
  db.configs.authelia = db.configs.authelia.replace(/^password_policy:\n(?: .*\n)+/m, `password_policy:\n${policy}`);
}

const versionView = ({ inputs, ...v }) => ({ ...v, has_inputs: !!inputs });

// Like Restore in internal/configmgr/restore.go: the version's own inputs come
// back, everything else stays.
function rollback(id) {
  if (!override.mayEdit()) return fail(403, 'not_allowed', 'you are not allowed to do this');
  const v = db.history.find((x) => x.id === id);
  if (!v) return notFound();
  const done = (how, details, settingsChanged = false) => {
    applied(`rollback to version ${id}`, [v.component], !!v.inputs);
    audit('config.rollback', v.component, `version ${id}${details}`);
    return ok({ ok: true, override: how, settings_changed: settingsChanged });
  };
  if (!v.inputs) return done('unchanged', ', made before 0.2.3: settings and Override kept');
  const settings = v.component === 'authelia' ? v.inputs.authelia : db.authelia;
  const refused = refusedAuthelia(settings);
  if (refused) return refused;
  let how;
  try {
    how = override.restore(v.component, v.inputs.override, id);
  } catch (err) {
    db.audit.unshift({ id: nextId++, at: iso(), actor: 'admin', ip: '203.0.113.24', action: 'config.rollback', target: v.component, success: false, details: `version ${id}` });
    return fail(400, 'override_refused', override.refusal(err), { key: err.key });
  }
  const diff = autheliaDiff(settings);
  if (diff) setAuthelia(settings);
  return done(how, `${diff && `; ${diff}`}; Override ${how === 'suspended' ? 'restored, suspended as it was then' : how}`, !!diff);
}

function saveAuthelia(b) {
  const refused = refusedAuthelia(b);
  if (refused) return refused;
  const diff = autheliaDiff(b);
  if (diff) {
    audit('authelia.settings', '', diff);
    setAuthelia(b);
    applied('Authelia settings changed', ['authelia']);
  }
  return ok({ settings: db.authelia, limits: AUTHELIA_LIMITS });
}

// visitorsPaths of internal/authelia/authelia.go (backend.test.js compares them).
const VISITORS_PATHS = [
  String.raw`^/(\?.*)?$`,
  String.raw`^/assets/[A-Za-z0-9_-]+\.(css|js)$`,
  // In two parts: the demo's build moves the paths of the branding folder.
  '^/branding' + String.raw`/(theme\.json|favicon-32\.png|icon-192\.png|background\.webp|wordmark\.svg)$`,
  String.raw`^/api/visitors/hub$`,
  String.raw`^/api/visitors/icons/[0-9]+/image(\?.*)?$`,
  String.raw`^/api/visitors/brand/(favicon|logo|background)(\?.*)?$`,
];

// Plain-terms view of the generated configurations (internal/api/config_summary.go).
function configSummary() {
  const st = db.settings;
  const rate = (rl) => (rl && rl.events ? `${rl.events} / ${rl.window}` : '');
  const cert = (host) => {
    const d = db.domains.filter((x) => host === x.name || host.endsWith('.' + x.name)).sort((a, b) => b.name.length - a.name.length)[0];
    if (!d) return 'none (not in a managed domain)';
    if (d.wildcard && d.dns_profile_id && host !== d.name && host.split('.').length === d.name.split('.').length + 1) return `wildcard *.${d.name} (DNS-01)`;
    return d.dns_profile_id ? 'own certificate (DNS-01)' : 'own certificate (HTTP-01)';
  };
  const target = (r) => (r.kind === 'container' ? `container ${r.target.container}:${r.target.port}` : r.kind === 'external' ? r.target.url : `${r.kind === 'spa' ? 'single-page app' : 'static folder'} · ${r.target.folder}`);
  const sites = [];
  if (st.ui_host) sites.push({ address: st.ui_host, role: 'ui', name: 'Marineris', target: 'Marineris web interface', access: st.ui_protect_with_authelia ? 'admins' : 'none', rate_limit: `${rate(st.login_rate_limit)} (login)`, tls: cert(st.ui_host), enabled: true, link: '/settings', hub_open: st.hub_open_to_visitors });
  for (const d of db.domains) sites.push({ address: `${st.auth_subdomain}.${d.name}`, role: 'portal', name: 'Authelia portal', target: 'Authelia login portal', access: 'none', rate_limit: '', tls: cert(`${st.auth_subdomain}.${d.name}`), enabled: true, link: '/domains' });
  for (const r of [...db.routes].sort((a, b) => (a.host + a.path_prefix).localeCompare(b.host + b.path_prefix))) {
    sites.push({ address: r.host + (r.path_prefix || ''), role: 'route', name: r.name, target: target(r), access: r.auth, allow_list: allowNames(r), rate_limit: rate(r.rate_limit || st.default_rate_limit), tls: cert(r.host), enabled: r.enabled, link: '/routes' });
  }
  // Same list as internal/caddy/anchors.go.
  const anchor = (id, kind, name, address = '', isProtected = false) => ({ id, kind, name, address, protected: isProtected });
  const anchors = [
    ...(st.ui_host && inDomain(st.ui_host) ? [anchor('marineris-ui', 'site', 'Marineris web interface', st.ui_host, true)] : []),
    ...(db.domains.length ? [anchor('authelia-portal', 'site', 'Authelia portal', portalHosts().sort().join(', '), true)] : []),
    ...db.routes.filter((r) => r.enabled)
      .sort((a, b) => a.host.localeCompare(b.host) || (b.path_prefix || '').length - (a.path_prefix || '').length)
      .map((r) => anchor(`site:${r.host}${r.path_prefix || ''}`, 'site', r.name, r.host + (r.path_prefix || ''))),
    anchor('server:edge', 'server', 'HTTPS server of every site'),
    anchor('server:probe', 'server', 'Health check server'),
    anchor('app:http', 'app', 'HTTP servers and sites'),
    anchor('app:tls', 'app', 'Certificates'),
    ...(st.crowdsec_enabled ? [anchor('app:crowdsec', 'app', 'CrowdSec')] : []),
  ];
  const protectedRes = [
    ...db.routes.filter((r) => r.enabled && r.auth !== 'none').map((r) => ({ host: r.host, path: r.path_prefix || '', restricted: r.auth === 'restricted', subjects: [...r.allow_list.groups.map((g) => `group:${g.name}`), ...r.allow_list.users.map((x) => `user:${x.username}`)] })),
    ...(st.ui_host && st.ui_protect_with_authelia ? [{ host: st.ui_host, path: '', restricted: false, subjects: [], openHub: st.hub_open_to_visitors }] : []),
  ].sort((a, b) => a.host.localeCompare(b.host) || b.path.length - a.path.length);
  const rules = [];
  for (const res of protectedRes) {
    if (res.openHub) rules.push({ domains: [res.host], resources: VISITORS_PATHS, methods: ['GET', 'HEAD'], subjects: [], policy: 'bypass' });
    const resources = res.path ? [`^${res.path.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}([/?#].*)?$`] : [];
    if (res.restricted) {
      if (res.subjects.length) rules.push({ domains: [res.host], resources, methods: [], subjects: res.subjects, policy: 'two_factor' });
      rules.push({ domains: [res.host], resources, methods: [], subjects: [], policy: 'deny' });
    } else rules.push({ domains: [res.host], resources, methods: [], subjects: [], policy: 'two_factor' });
  }
  return {
    overrides: override.states(),
    caddy: { ca: st.acme_staging ? "Let's Encrypt staging (untrusted certificates)" : "Let's Encrypt", acme_email: st.acme_email, crowdsec: st.crowdsec_enabled, default_rate_limit: rate(st.default_rate_limit), sites, anchors },
    authelia: {
      default_policy: 'deny', rules,
      portals: db.domains.map((d) => ({ domain: d.name, url: `https://${st.auth_subdomain}.${d.name}` })),
      users: [{ username: 'admin', groups: ['admins'], disabled: false }],
      second_factors: ['TOTP', 'Passkeys (WebAuthn)'],
      session: { expiration: short(db.authelia.expiration), inactivity: short(db.authelia.inactivity) },
      regulation: { max_retries: db.authelia.ban_retries, find_time: short(db.authelia.ban_window), ban_time: short(db.authelia.ban_time) },
    },
  };
}

// Same rules as internal/api/stack_services.go.
function containersState(cs) {
  if (!cs.length) return 'not_deployed';
  const running = cs.filter((c) => c.state === 'running').length;
  // One that waits for Docker to start it again is not stopped.
  if (!cs.some(isUp)) return 'stopped';
  if (cs.some((c) => c.health === 'unhealthy')) return 'unhealthy';
  if (cs.some((c) => c.health === 'starting' || c.state === 'restarting')) return 'starting';
  return running < cs.length ? 'partial' : 'running';
}

// Same rule as PendingChanges in internal/store/routes.go: the containers of a stack
// that was never deployed do not come from its file.
const pendingChanges = (s) => (s.deployed_at ? s.updated_at > s.deployed_at : db.containers.some((c) => c.stack === s.name));

// The state of the image of a service, and the one it can return to. s.remembered
// has, by service, { image, previous: { runs, replaced_at }, left: { runs, why } }.
function updatesOf(s, { name, image }, containers) {
  const check = checkState(db.images, image, containers);
  const { previous, left } = s.remembered?.[name]?.image === image ? s.remembered[name] : {};
  if (check?.state === 'update_available' && left?.runs === db.images.answers[image].digest) check.left = left.why;
  const back = previous && containers.some((c) => c.runs !== previous.runs);
  return { update_check: check, previous_image: back ? { replaced_at: previous.replaced_at, gone: false } : null };
}

// The services that share a namespace of one of these, directly or not: same rule
// as internal/stacks/followers.go.
function followersOf(s, names) {
  let services;
  try {
    services = Object.entries(parseYaml(s.compose).services);
  } catch {
    return [];
  }
  const all = [...names];
  const follows = (d) => [d?.network_mode, d?.ipc, d?.pid].some((v) => all.some((name) => v === `service:${name}`));
  for (let more; (more = services.find(([name, d]) => !all.includes(name) && follows(d))); ) all.push(more[0]);
  return all.slice(names.length).filter((name) => db.containers.some((c) => c.stack === s.name && c.service === name));
}

// Why the Automatic updates skip a stack: same rules as
// internal/api/stack_automatic.go.
function automaticSkipped(s, services) {
  if (!services.some((v) => v.automatic && v.containers.length)) return undefined;
  if (!db.settings.update_check_enabled) return 'check_off';
  const { policy } = stackReview(s);
  if (policy === 'refused') return 'refused';
  if (policy === 'waiting') return 'waits_for_owner';
  return pendingChanges(s) ? 'changes_not_applied' : undefined;
}

// Whether a service has a page: same rule as servicesWithPage in
// internal/api/measurements.go.
const hasPage = (stack, service) => db.stacks.some((s) => s.name === stack && parseServices(s.compose).some((d) => d.name === service));
const servicePage = (c) => !c.system && hasPage(c.stack, c.service);

// Whose network a service uses instead of its own: same answer as
// internal/measurements/network.go, for what a file can say.
function networkElsewhere(s, service) {
  let services;
  try {
    services = parseYaml(s.compose).services;
  } catch {
    return null;
  }
  const others = Object.keys(services).length;
  for (let name = service, n = 0; n <= others; n++) {
    const mode = String(services[name]?.network_mode ?? '');
    if (mode === 'host') return { uses: 'server' };
    if (mode === 'none') return { uses: 'none' };
    if (mode.startsWith('service:')) {
      name = mode.slice('service:'.length);
      continue;
    }
    if (mode.startsWith('container:')) {
      const c = db.containers.find((x) => x.name === mode.slice('container:'.length));
      if (!c) return { uses: 'container' };
      return { uses: 'container', container: c.name, ...(servicePage(c) && { stack: c.stack, service: c.service }) };
    }
    if (name === service) return null;
    const c = db.containers.find((x) => x.stack === s.name && x.service === name);
    return c ? { uses: 'container', container: c.name, stack: s.name, service: name } : { uses: 'container' };
  }
  return null;
}

// Whose network a container uses instead of its own.
function elsewhereOf(c) {
  const s = db.stacks.find((x) => x.name === c.stack);
  if (s && c.service) return networkElsewhere(s, c.service);
  return c.network_mode === 'host' ? { uses: 'server' } : null;
}

const unknownPeriod = () => fail(400, 'invalid', 'period: must be 1h, 24h, 7d or 90d', { field: 'period' });

function stackServices(s) {
  const defs = parseServices(s.compose);
  let routed = '';
  const unsafe = isUnsafe(s);
  const automatic = automaticOf(s, unsafe);
  const services = defs.map((d) => {
    const containers = db.containers.filter((c) => c.stack === s.name && c.service === d.name).map(({ unmounted, ...c }) => c);
    // Services own their icons; routes follow them (never the opposite).
    const icon = db.serviceIcons.get(`${s.name}/${d.name}`) || '';
    const route = db.routes.find((r) => r.kind === 'container' && containers.some((c) => c.name === r.target.container));
    if (route && !routed) routed = d.name;
    return { ...d, icon, icon_source: icon ? 'custom' : '', state: containersState(containers), containers, followers: followersOf(s, [d.name]), ...updatesOf(s, d, containers), pinned: isPinned(d.image), automatic: automatic.includes(d.name) && !isPinned(d.image) };
  });
  const main = defs.find((d) => d.labels.some((l) => l.key === 'io.marineris.main' && l.value === 'true'))?.name || routed || defs[0]?.name || '';
  for (const v of services) v.main = v.name === main;
  let state = containersState(services.flatMap((v) => v.containers));
  if ((state === 'running' || state === 'starting') && services.some((v) => !v.containers.length)) state = 'partial';
  const available = services.some((v) => v.update_check?.state === 'update_available');
  return { main, icon: services.find((v) => v.main)?.icon || '', state, services, volumes: topVolumes(s.compose), shares: sharesOf(s.compose, defs, s.env), env_file_readers: envFileReaders(s.compose), volume_changes: volumeChanges(db.volumes, s.name, volumesOf(s)), bind_roots: BIND_ROOTS, pending_changes: pendingChanges(s), update: s.update || null, automatic_failure: s.automatic_failure || null, ...alerts.mark(s.name), automatic_skipped: automaticSkipped(s, services), update_available: available, last_check: { ...db.lastCheck }, may_choose_automatic: !unsafe || !!db.session?.rights?.owner };
}

// The name of Marineris's own Compose project: same rule and message as
// internal/stacks/names.go.
const OWN_PROJECT = 'marineris';
const ownProject = "this is the name of Marineris's own Compose project: no stack can use it, and one already stored under it can only be opened and deleted";
const reservedName = () => fail(400, 'invalid', `name: ${ownProject}`, { field: 'name' });

function stackView(s) {
  const own = db.containers.filter((c) => c.stack === s.name);
  const sum = stackServices(s);
  return {
    name: s.name, containers: own.length, running: own.filter((c) => c.state === 'running').length, created_at: s.created_at, updated_at: s.updated_at, deployed_at: s.deployed_at,
    state: sum.state, main: sum.main, icon: sum.icon, services: sum.services.length, pending_changes: sum.pending_changes, update_available: sum.update_available,
    ...alerts.mark(s.name), update_running: isUpdating(s), reserved: s.name === OWN_PROJECT, policy: stackReview(s).policy, locked: !!s.acceptances.length,
  };
}

// While a stack is updated, everything that would change it is refused: same
// answers as internal/api/stack_refusals_test.go lists.
function crossesUpdate(method, pattern, p) {
  if (method === 'GET' || pattern.includes('/icons/') || pattern.includes('/automatic-failure/')) return;
  let name;
  if (pattern.startsWith('/api/stacks/{name}')) name = p.name;
  else if (pattern.startsWith('/api/containers/{id}')) name = db.containers.find((c) => c.name === p.id)?.stack;
  if (isUpdating(db.stacks.find((s) => s.name === name))) return fail(409, 'update_running', 'an update of this stack is running: it cannot be changed until the update is over');
}

// How long a step of an Update takes: enough to be read.
const STEP = 2000;

const later = (ms) => new Promise((done) => setTimeout(done, ms));

// The Updates of the server, one at a time.
let updatesBefore = Promise.resolve();
let updatesWaiting = 0;

// Starts the Update of services, or the return of one, or refuses it: same rules
// and answers as internal/updates. It goes on once the answer is given.
function startUpdate(s, names, target, back = false) {
  const services = names.filter((n) => db.containers.some((c) => c.stack === s.name && c.service === n));
  const deployed = db.containers.some((c) => c.stack === s.name);
  if (deployed && pendingChanges(s)) return fail(409, 'changes_not_applied', 'compose.yaml was saved but not applied: apply the changes first, an update never does it');
  if (!services.length) return fail(409, 'not_deployed', 'there is no container: deploy the stack first');
  if (back && !stackServices(s).services.find((v) => v.name === names[0]).previous_image) return fail(409, 'no_previous_image', 'this service has no previous image to return to: it has one after an update');
  s.update = { return: back, step: updatesWaiting ? 'waiting' : back ? 'returning' : 'downloading', services, updated: [], actor: 'admin', automatic: false, started_at: iso() };
  updatesWaiting++;
  updatesBefore = updatesBefore.then(() => (back ? playReturn(s, names[0]) : playUpdate(s))).finally(() => updatesWaiting--);
  audit(back ? 'stack.return' : 'stack.update.start', target, services.join(', '));
  return { ok: true, status: 202, data: { update: s.update } };
}

const runsOf = (s, service) => db.containers.find((c) => c.stack === s.name && c.service === service)?.runs;

async function playReturn(s, name) {
  s.update = { ...s.update, step: 'returning' };
  await later(3 * STEP);
  const { image, previous } = s.remembered[name];
  s.remembered[name] = { image, left: { runs: runsOf(s, name), why: 'returned' } };
  db.images.local[image] = previous.runs;
  converge(s, [name, ...followersOf(s, [name])], { applied: false });
  s.update = { ...s.update, step: undefined, outcome: 'returned', ended_at: iso() };
  audit('stack.return.end', s.name, name);
}

async function playUpdate(s) {
  const now = (update) => { s.update = { ...s.update, ...update }; };
  const over = (outcome, details, success = true) => {
    now({ step: undefined, outcome, ended_at: iso() });
    audit('stack.update.end', s.name, details, success);
  };
  const imageOf = (name) => parseServices(s.compose).find((d) => d.name === name).image;
  now({ step: 'downloading' });
  await later(STEP);
  const states = Object.fromEntries(s.update.services.map((name) => {
    askRegistry(db.images, imageOf(name));
    return [name, checkState(db.images, imageOf(name), db.containers.filter((c) => c.stack === s.name && c.service === name)).state];
  }));
  // Docker tries what the registry says nothing of, and has no password either.
  const refused = s.update.services.find((name) => states[name] === 'uncheckable');
  if (refused) {
    now({ failure: { service: refused, reason: `Error response from daemon: pull access denied for ${imageOf(refused).split(':')[0]}, repository does not exist or may require 'docker login'` } });
    return over('download_failed', `nothing was replaced; ${refused}: ${s.update.failure.reason}`, false);
  }
  const updated = s.update.services.filter((name) => states[name] === 'update_available');
  if (!updated.length) return over('up_to_date', 'already up to date');
  now({ step: 'starting', updated });
  const broken = updated.find((name) => db.images.registry[imageOf(name)]?.fails);
  const recreated = db.containers.filter((c) => c.stack === s.name && [...updated, ...followersOf(s, updated)].includes(c.service));
  for (const c of recreated) logs.happens(c, 'replace', { broken: c.service === broken });
  await later(STEP);
  now({ step: 'watching' });
  await later(STEP);
  if (broken) {
    now({ step: 'returning', failure: { service: broken, reason: db.images.registry[imageOf(broken)].fails } });
    await later(STEP);
    for (const name of updated) {
      const image = imageOf(name);
      const { previous } = s.remembered?.[name]?.image === image ? s.remembered[name] : {};
      s.remembered = { ...s.remembered, [name]: { image, previous, left: { runs: db.images.answers[image].digest, why: 'update_failed' } } };
    }
    converge(s, [...updated, ...followersOf(s, updated)], { applied: false });
    over('returned', `${updated.join(', ')}; ${broken}: ${s.update.failure.reason}`, false);
    return audit('stack.update.return', s.name, updated.join(', '));
  }
  for (const name of updated) {
    const image = imageOf(name);
    s.remembered = { ...s.remembered, [name]: { image, previous: { runs: runsOf(s, name), replaced_at: iso() } } };
  }
  converge(s, updated, { applied: false, pull: true, replaced: true });
  converge(s, followersOf(s, updated), { applied: false, replaced: true });
  if (!Object.values(s.remembered).some((r) => r.left?.why === 'update_failed')) delete s.automatic_failure;
  over('updated', updated.join(', '));
}

// What the file of a stack says of one of its services, besides parseServices.
function serviceOf(s, name) {
  try {
    return parseYaml(s.compose).services[name] ?? {};
  } catch {
    return {};
  }
}
const replicasOf = (s, name) => Math.min(20, Number(serviceOf(s, name).deploy?.replicas ?? 1) || 0);

// The logs of the containers. Docker keeps none for a service whose file says so.
const unreadable = (c) => {
  const s = c.service && db.stacks.find((x) => x.name === c.stack);
  return !!s && serviceOf(s, c.service).logging?.driver === 'none';
};
const logs = logsOf(db, unreadable);

// A Network share that Docker cannot mount: told after a while, as on the server.
class NotMounted extends Error {}

// Applies the changed Network shares of a stack before its deployment, or the
// recreation of a service: { refused } without a confirmation or when something else
// uses one, { services } those to recreate too (internal/api/stack_share_changes.go).
function applyShares(s, service, confirmed) {
  const defs = parseServices(s.compose);
  const uses = Object.fromEntries(defs.map((d) => [d.name, d.mounts.filter((m) => m.type === 'volume').map((m) => m.source)]));
  const declared = volumesOf(s);
  const asked = sharesToApply(volumeChanges(db.volumes, s.name, declared), uses, service);
  if (!asked.shares.length) return { services: [] };
  const others = db.stacks.filter((o) => o !== s).map((o) => ({ name: o.name, declared: volumesOf(o), unread: !isReadable(o.compose, o.env) }));
  const held = shareHeld(db.volumes, s.name, declared, asked.shares, others);
  if (held) return { refused: fail(409, 'share_in_use', held) };
  if (s.acceptances.length && !db.session?.rights?.owner) return { refused: fail(403, 'stack_locked', 'a Network share of this stack changed, and the Owner accepted unsafe settings of the stack: only the Owner can apply the change') };
  const deployed = [...asked.services, ...followersOf(s, asked.services)].filter((name) => db.containers.some((c) => c.stack === s.name && c.service === name));
  const question = { shares: asked.shares, services: [...new Set(deployed)].sort() };
  if (JSON.stringify([confirmed?.shares, confirmed?.services]) !== JSON.stringify([question.shares, question.services])) {
    return { refused: fail(409, 'share_changed', 'a Network share of this stack changed: applying it stops the services that use it for a moment, and has to be confirmed. Nothing was stopped', question) };
  }
  for (const volume of recreateShares(db.volumes, s.name, declared, asked.shares, iso())) audit('volume.recreate', volume);
  return { services: question.services };
}

// Creates or refreshes the containers of a stack's services (deploy), from newly
// downloaded images with pull. applied: no change of the file is left to apply
// afterwards. replaced: their logs already say so.
function converge(s, only, { applied = true, pull = false, replaced = false } = {}) {
  const defs = parseServices(s.compose);
  db.volumes.push(...missingVolumes(db.volumes, s.name, volumesOf(s), iso()));
  const down = replaced ? [] : notMounted(db.volumes, s, only);
  db.containers = db.containers.filter((c) => c.stack !== s.name || defs.some((d) => d.name === c.service));
  for (const d of defs) {
    if (only && !only.includes(d.name)) continue;
    if (s.remembered?.[d.name] && s.remembered[d.name].image !== d.image) delete s.remembered[d.name];
    const runs = imageToRun(db.images, d.image, pull);
    const own = db.containers.filter((x) => x.stack === s.name && x.service === d.name);
    const wanted = replicasOf(s, d.name);
    for (const c of own.splice(wanted)) {
      logs.happens(c, 'stop');
      db.containers = db.containers.filter((x) => x !== c);
    }
    for (let i = 0; i < wanted; i++) {
      const c = own[i] ?? { id: (nextId++).toString(16).padStart(64, '0'), name: `${s.name}-${d.name}-${i + 1}`, image: d.image, created: 0, ports: [], stack: s.name, service: d.name, networks: [], system: false, routable: false, health: 'none' };
      const share = down.find((x) => x.service === d.name);
      if (!replaced) logs.happens(c, share ? 'create' : 'replace');
      if (!own[i]) db.containers.push(c);
      Object.assign(c, {
        image: d.image, runs, ...(share ? { state: 'created', status: 'Created' } : { state: 'running', status: 'Up less than a second' }), created: Math.floor(Date.now() / 1000),
        unmounted: share && { volume: share.volume, at: iso() },
        networks: d.networks.length ? d.networks.map((n) => (n === 'default' ? `${s.name}_default` : n === 'apps' ? 'marineris-apps' : n)) : [`${s.name}_default`],
      });
      c.routable = c.networks.includes('marineris-apps');
    }
  }
  if (down.length) throw new NotMounted(down[0].error);
  if (applied || !s.deployed_at) s.deployed_at = iso();
}

// The order of the lists of the server.
const byName = (a, b) => (a.name < b.name ? -1 : 1);

function stopNow(c) {
  turned(c, 'stop');
  c.status = 'Exited (0) less than a second ago';
}

// Starts or restarts containers. One whose Network share cannot be mounted stays, or
// is left, stopped.
function startAgain(containers, action) {
  let refused;
  for (const c of containers) {
    const s = c.service && db.stacks.find((x) => x.name === c.stack);
    const [share] = s ? notMounted(db.volumes, s, [c.service]) : [];
    if (share) {
      if (isUp(c)) stopNow(c);
      c.unmounted = { volume: share.volume, at: iso() };
      refused ??= share.error;
      continue;
    }
    turned(c, action);
    Object.assign(c, { state: 'running', status: 'Up less than a second', unmounted: undefined });
  }
  if (refused) throw new NotMounted(refused);
}

// What a deployment or a start writes in the audit log, also when it fails.
function audited(action, target, act) {
  try {
    act();
  } catch (err) {
    if (err instanceof NotMounted) audit(action, target, err.message, false);
    throw err;
  }
  audit(action, target);
}

// Asks the registries about every deployed stack; one check at a time.
function checkForUpdates() {
  if (db.lastCheck.running) return;
  db.lastCheck.running = true;
  setTimeout(() => {
    for (const s of db.stacks) {
      for (const d of parseServices(s.compose)) if (db.containers.some((c) => c.stack === s.name && c.service === d.name)) askRegistry(db.images, d.image);
    }
    db.lastCheck = { running: false, finished_at: iso() };
  }, 1500);
}

// The mounts of a container, as internal/docker lists them. Those of the "tmpfs" key
// are not among them.
function mountsOf(c) {
  const s = db.stacks.find((x) => x.name === c.stack);
  const service = s && parseServices(s.compose).find((d) => d.name === c.service);
  if (!service) return [];
  const names = Object.fromEntries(volumesOf(s).map((v) => [v.key, volumeOf(db.volumes, s.name, v)?.name ?? v.name]));
  const from = { volume: (m) => names[m.source] ?? m.source, bind: (m) => m.source.replace(/^\.(?=\/|$)/, `/opt/marineris/data/stacks/${s.name}`) };
  return service.mounts.filter((m) => m.id.startsWith('volumes/')).map((m) => `${[from[m.type]?.(m) ?? m.source, m.target].filter(Boolean).join(':')} (${m.type})`);
}

function containerDetail(c) {
  const { unmounted, ...shown } = c;
  return {
    ...shown, command: c.name === 'marineris' ? ['/usr/local/bin/marineris', 'serve'] : [],
    env: ['TZ=••••', 'PATH=••••'],
    labels: { 'com.docker.compose.project': c.stack || '', 'com.docker.compose.service': c.name, ...(c.system ? { 'io.marineris.system': 'true' } : {}) },
    mounts: mountsOf(c),
    restart_policy: 'unless-stopped', exposed_ports: c.ports,
    started_at: new Date(c.created * 1000).toISOString(), exit_code: { restarting: 1, created: 128 }[c.state] ?? 0,
  };
}

// As logMayQuoteOverride in internal/api/docker_handlers.go.
const logsHidden = (c) => ['marineris-caddy', 'marineris-authelia'].includes(c.name) && !override.mayEdit();

// turned stops, starts or restarts a container, and its live log says so.
function turned(c, action) {
  logs.happens(c, action);
  c.state = action === 'stop' ? 'exited' : 'running';
}

const containerNamed = (name) => db.containers.find((c) => c.name === name);

// logView is the live log at a path: { containers(), container, service }, or
// { refused }. A view that goes on from another one waits for a container that is gone.
function logView(path, goesOn) {
  const [, container, stack, service] = (/^\/api\/(?:containers\/([^/]+)|stacks\/([^/]+)(?:\/services\/([^/]+))?)\/logs\/live$/.exec(path) ?? []).map((v) => v && decodeURIComponent(v));
  if (container) {
    const c = containerNamed(container);
    return c || goesOn ? { refused: c && logRefused(c), containers: () => [containerNamed(container)].filter(Boolean), container } : { refused: fail(404, 'not_found', 'there is no container with this name') };
  }
  if (!stack) return { refused: notFound() };
  const s = db.stacks.find((x) => x.name === stack);
  if (!s) return { refused: fail(404, 'not_found', 'there is no stack with this name: it was deleted or renamed') };
  if (stack === OWN_PROJECT) return { refused: fail(403, 'protected', ownProject) };
  if (service && !parseServices(s.compose).some((d) => d.name === service)) return { refused: fail(404, 'not_found', 'no such service in this stack') };
  const containers = () => db.containers.filter((c) => c.stack === stack && (!service || c.service === service));
  return { refused: containers().map(logRefused).find(Boolean), containers, service };
}

function logRefused(c) {
  return logsHidden(c) ? fail(403, 'not_allowed', 'the logs of Caddy and Authelia may quote an Override: only the Owner and Proxy & SSO Administrators read them') : null;
}

function brand() {
  const { name, accent, images } = db.brand;
  return { name: name || 'Marineris', custom_name: !!name, accent, ...images };
}

// Sniffs an uploaded image (base64) like the server does.
function imageType(b64) {
  let head = '';
  try {
    head = atob(b64.slice(0, 64));
  } catch {
    return '';
  }
  if (head.startsWith('\x89PNG')) return 'image/png';
  if (head.startsWith('\xff\xd8\xff')) return 'image/jpeg';
  if (head.startsWith('GIF8')) return 'image/gif';
  if (head.startsWith('RIFF') && head.slice(8, 12) === 'WEBP') return 'image/webp';
  if (head.startsWith('\0\0\x01\0')) return 'image/x-icon';
  if (/^\s*(<\?xml|<svg|<!--)/i.test(head)) return 'image/svg+xml';
  return '';
}

const QR = 'data:image/svg+xml,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="160" height="160"><rect width="160" height="160" fill="#fff"/><text x="80" y="84" font-family="sans-serif" font-size="13" text-anchor="middle">QR code (demo)</text></svg>');
const code = () => Array.from({ length: 2 }, () => Math.random().toString(36).slice(2, 6)).join('-');

// [method, pattern, handler(params, body, query)]
const routes = [
  ['GET', '/api/health', () => ok({ status: 'ok' })],
  ['GET', '/api/meta', () => ok({ ...db.meta, setup_complete: true, signed_in: !!db.session, hub_open_to_visitors: db.settings.hub_open_to_visitors, brand: brand() })],
  ['PUT', '/api/branding', (p, b) => {
    const name = sharedText(b.name);
    const why = [...name].length > 40 ? 'is limited to 40 characters' : titleError(name);
    if (why) return fail(400, 'invalid', `name: ${why}`, { field: 'name' });
    const accent = (b.accent || '').trim().toLowerCase();
    if (accent && !/^#[0-9a-f]{6}$/.test(accent)) return fail(400, 'invalid', 'accent: must be a colour like #e8743b', { field: 'accent' });
    Object.assign(db.brand, { name: name === 'Marineris' ? '' : name, accent });
    audit('branding.update', '', `name=${db.brand.name} accent=${accent}`);
    return ok(brand());
  }],
  ['PUT', '/api/branding/{asset}', (p, b) => {
    if (!(p.asset in db.brand.images)) return notFound();
    const type = imageType(b.data || '');
    if (!type) return fail(400, 'invalid', 'data: icons: not a PNG, JPEG, WebP, GIF, ICO or SVG image (max 512 KB)', { field: 'data' });
    db.brand.images[p.asset] = `data:${type};base64,${b.data}`;
    audit(`branding.${p.asset}`, '', type);
    return ok(brand());
  }],
  ['DELETE', '/api/branding/{asset}', (p) => {
    if (!(p.asset in db.brand.images)) return notFound();
    db.brand.images[p.asset] = '';
    audit(`branding.${p.asset}`, '', 'reset to default');
    return ok(brand());
  }],
  ['POST', '/api/auth/login', (p, b) => (b.username && b.password ? ok({ mfa_required: true, mfa_token: 'demo' }) : fail(401, 'invalid_credentials', 'wrong username or password'))],
  ['POST', '/api/auth/login/mfa', (p, b) => {
    if (!(b.code || b.recovery_code)) return fail(401, 'invalid_code', 'wrong code');
    db.session = { ...db.sessionTemplate, auth_at: iso() };
    audit('login', 'admin', b.recovery_code ? 'recovery code' : 'totp');
    return ok({ user: db.user, csrf_token: 'demo', method: 'totp' });
  }],
  ['POST', '/api/auth/passkey/begin', () => notInDemo('Signing in with a passkey')],
  ['GET', '/api/auth/session', () => (db.session ? ok({ ...db.session, ...override.suspended(), new_version: newVersion(), open_alerts: alerts.bell() }) : unauthenticated())],
  ['POST', '/api/auth/logout', () => { db.session = null; return ok({ ok: true }); }],
  ['POST', '/api/auth/reauth', () => { confirmedAt = Date.now(); return ok({ ok: true }); }],

  ['GET', '/api/account/passkeys', () => ok(db.passkeys)],
  ['POST', '/api/account/passkeys/begin', () => notInDemo('Registering a passkey')],
  ['DELETE', '/api/account/passkeys/{id}', (p) => { db.passkeys = db.passkeys.filter((k) => k.id !== p.id); audit('passkey.delete', 'admin'); return ok({ ok: true }); }],
  ['POST', '/api/account/password', (p, b) => ((b.new_password || b.password || '').length < db.authelia.password_min_length ? fail(400, 'invalid', `new_password: password rejected: must be at least ${db.authelia.password_min_length} characters`, { field: 'new_password' }) : (audit('password.change', 'admin'), ok({ ok: true })))],
  ['POST', '/api/account/recovery-codes', () => { audit('recovery_codes.regenerate', 'admin'); return ok({ recovery_codes: Array.from({ length: 10 }, code) }); }],
  ['POST', '/api/account/totp/begin', () => ok({ totp_secret: 'JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP', otpauth_uri: 'otpauth://totp/Marineris:admin?secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP&issuer=Marineris', qr: QR })],
  ['POST', '/api/account/totp/finish', () => { audit('totp.change', 'admin'); return ok({ ok: true }); }],
  ['PUT', '/api/account/alert-emails', (p, b) => {
    if (typeof b.on !== 'boolean') return fail(400, 'invalid', 'on: is required', { field: 'on' });
    if (db.session.alert_emails !== b.on) audit('account.alert_emails', 'admin', b.on ? 'on' : 'off');
    db.session.alert_emails = b.on;
    return ok({ alert_emails: b.on });
  }],
  ['POST', '/api/account/sessions/revoke-others', () => ok({ ok: true })],

  ['GET', '/api/hub', () => ok(hub())],
  ['GET', '/api/visitors/hub', visitorsHub],
  ['GET', '/api/system/stats', () => ok(stats())],
  ['PUT', '/api/routes/{id}/icon', (p, b) => {
    const r = db.routes.find((x) => x.id === +p.id);
    if (!r) return notFound();
    let url = '';
    if (b.stack) {
      // A link: the route follows that icon, and drops its own.
      // Only the route's own stack and its services.
      const own = routeStack(r);
      if (!own) return fail(400, 'invalid', "stack: this route does not point to a stack's container", { field: 'stack' });
      if (b.stack !== own) return fail(400, 'invalid', `stack: a route's icon can only follow its own stack (${own})`, { field: 'stack' });
      const s = db.stacks.find((x) => x.name === b.stack);
      if (!s) return fail(400, 'invalid', 'stack: no such stack', { field: 'stack' });
      if (b.service && !parseServices(s.compose).some((d) => d.name === b.service)) return fail(400, 'invalid', 'service: no such service in this stack', { field: 'service' });
      db.icons.delete(r.id);
      Object.assign(r.hub, { has_icon: false, icon_link: b.service ? `${s.name}/${b.service}` : s.name });
      return ok({ ok: true, link: r.hub.icon_link });
    } else if (b.name) {
      if (!/^[a-z0-9][a-z0-9-]{0,63}$/.test(b.name)) return fail(400, 'bad_request', "icons: an icon name uses lowercase letters, digits and '-'");
      url = `https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/png/${b.name}.png`;
    } else if (b.url) {
      if (!/^https:\/\//.test(b.url)) return fail(400, 'bad_request', 'icons: the icon URL must be an https:// URL');
      url = b.url;
    } else if (b.data) {
      url = `data:${b.data.startsWith('PHN2') || b.data.startsWith('PD94') ? 'image/svg+xml' : 'image/png'};base64,${b.data}`;
    } else return fail(400, 'bad_request', 'give an icon name, url or data');
    db.icons.set(r.id, url);
    Object.assign(r.hub, { has_icon: true, icon_link: '' });
    return ok({ ok: true, content_type: 'image/png' });
  }],
  ['DELETE', '/api/routes/{id}/icon', (p) => { db.icons.delete(+p.id); const r = db.routes.find((x) => x.id === +p.id); if (r) Object.assign(r.hub, { has_icon: false, icon_link: '' }); return ok({ ok: true }); }],

  ['GET', '/api/overview', () => ok(overview())],
  ['GET', '/api/measurements/server', (p, b, q) => (knownPeriod(q.get('period')) ? ok(history.server(q.get('period'))) : unknownPeriod())],
  ['GET', '/api/measurements/services', (p, b, q) => {
    if (!knownPeriod(q.get('period'))) return unknownPeriod();
    return ok({ services: history.services(q.get('period'), elsewhereOf).map((v) => ({ ...v, service_page: !v.system && hasPage(v.stack, v.name) })) });
  }],
  ['GET', '/api/settings', () => ok(db.settings)],
  ['PUT', '/api/settings', (p, b) => {
    const elsewhere = shield.refusedInSettings(b.crowdsec_enabled);
    if (elsewhere) return elsewhere;
    if (b.ui_host && !inDomain(b.ui_host)) return fail(400, 'invalid', 'ui_host: must belong to one of your domains (add the domain first)', { field: 'ui_host' });
    if (db.routes.some((r) => r.host === b.ui_host)) return fail(400, 'invalid', 'ui_host: already used by a route', { field: 'ui_host' });
    const title = sharedText(b.hub_title);
    const why = [...title].length > 64 ? 'is limited to 64 characters' : titleError(title);
    if (why) return fail(400, 'invalid', `hub_title: ${why}`, { field: 'hub_title' });
    const wrong = refusedSchedule(b);
    if (wrong) return fail(400, 'invalid', `${wrong.field}: ${wrong.why}`, { field: wrong.field });
    const was = db.settings.hub_open_to_visitors;
    const checked = scheduleText(db.settings);
    db.settings = { ...db.settings, ...b, hub_title: title, setup_complete: true };
    db.meta.ui_host = db.settings.ui_host;
    applied('settings updated', ['caddy', 'authelia']);
    const changes = [];
    if (db.settings.hub_open_to_visitors !== was) changes.push(`Hub: ${b.hub_open_to_visitors ? 'open' : 'closed'} to Visitors`);
    if (scheduleText(db.settings) !== checked) changes.push(`Updates: ${scheduleText(db.settings)}`);
    audit('settings.update', 'settings', changes.join('; '));
    return ok(db.settings);
  }],
  ['GET', '/api/audit', () => ok(db.audit.slice(0, 200))],

  ['GET', '/api/dns/providers', () => ok(db.providers)],
  ['GET', '/api/dns/profiles', () => ok(db.profiles)],
  ['POST', '/api/dns/profiles', (p, b) => {
    if (!b.name) return fail(400, 'invalid', 'name: is required', { field: 'name' });
    const prov = db.providers.find((x) => x.id === b.provider);
    if (!prov) return fail(400, 'invalid', 'provider: unknown provider', { field: 'provider' });
    const config = {};
    for (const f of prov.fields) {
      const v = b.config?.[f.key];
      if (f.required && !v) return fail(400, 'invalid', `${f.label}: is required`, { field: f.key });
      if (v) config[f.key] = f.secret ? { set: true } : v;
    }
    const prof = { id: nextId++, name: b.name, provider: b.provider, created_at: iso(), updated_at: iso(), last_test_at: null, last_test_ok: false, last_test_msg: '', config, domains: [] };
    db.profiles.push(prof);
    audit('dns_profile.create', prof.name, prof.provider);
    return ok(prof);
  }],
  ['PUT', '/api/dns/profiles/{id}', (p, b) => {
    const prof = db.profiles.find((x) => x.id === +p.id);
    if (!prof) return notFound();
    prof.name = b.name || prof.name;
    for (const [k, v] of Object.entries(b.config || {})) if (v) prof.config[k] = typeof prof.config[k] === 'object' ? { set: true } : v;
    prof.updated_at = iso();
    return ok(prof);
  }],
  ['DELETE', '/api/dns/profiles/{id}', (p) => {
    if (db.domains.some((d) => d.dns_profile_id === +p.id)) return fail(409, 'conflict', 'the profile is used by a domain');
    db.profiles = db.profiles.filter((x) => x.id !== +p.id);
    return ok({ ok: true });
  }],
  ['POST', '/api/dns/profiles/{id}/test', (p, b) => {
    const prof = db.profiles.find((x) => x.id === +p.id);
    if (!prof) return notFound();
    const zone = b.zone || prof.domains[0] || 'example.org';
    const steps = [`✓ create TXT _marineris-check.${zone}`, '✓ read back through DNS', '✓ delete TXT'];
    Object.assign(prof, { last_test_at: iso(), last_test_ok: true, last_test_msg: steps.join('\n') });
    audit('dns_profile.test', `${prof.name} / ${zone}`);
    return ok({ ok: true, steps });
  }],

  ['GET', '/api/domains', () => ok(db.domains.map((d) => ({ ...d, clients: clientRefs((c) => c.domain_id === d.id) })))],
  ['POST', '/api/domains', (p, b) => {
    if (!HOST.test(b.name || '')) return fail(400, 'invalid', 'name: is not a valid domain name', { field: 'name' });
    if (db.domains.some((d) => d.name === b.name)) return fail(409, 'conflict', `the domain ${b.name} already exists`);
    const d = { id: nextId++, name: b.name, dns_profile_id: b.dns_profile_id ?? null, wildcard: !!(b.wildcard && b.dns_profile_id), created_at: iso(), updated_at: iso() };
    db.domains.push(d);
    for (const prof of db.profiles) if (prof.id === d.dns_profile_id) prof.domains.push(d.name);
    applied(`domain ${d.name} added`, ['caddy', 'authelia']);
    audit('domain.create', d.name);
    return ok(d);
  }],
  ['PUT', '/api/domains/{id}', (p, b) => {
    const d = db.domains.find((x) => x.id === +p.id);
    if (!d) return notFound();
    Object.assign(d, { dns_profile_id: b.dns_profile_id ?? null, wildcard: !!(b.wildcard && b.dns_profile_id), updated_at: iso() });
    applied(`domain ${d.name} updated`);
    return ok(d);
  }],
  ['DELETE', '/api/domains/{id}', (p) => {
    const d = db.domains.find((x) => x.id === +p.id);
    if (!d) return notFound();
    if (db.routes.some((r) => r.host === d.name || r.host.endsWith('.' + d.name))) return fail(409, 'conflict', 'routes still use this domain: delete them first');
    if (db.settings.ui_host === d.name || db.settings.ui_host.endsWith('.' + d.name)) return fail(409, 'conflict', 'the UI host is inside this domain');
    db.domains = db.domains.filter((x) => x !== d);
    for (const c of db.oidcClients) if (c.domain_id === d.id) c.domain_id = null;
    applied(`domain ${d.name} removed`, ['caddy', 'authelia']);
    audit('domain.delete', d.name);
    return ok({ ok: true });
  }],
  ['GET', '/api/certificates', () => ok(certificates())],

  ['GET', '/api/routes', () => ok(db.routes.map((r) => ({ ...r, icon: routeIcon(r), client: clientOf(r) ? { id: clientOf(r).id, name: clientOf(r).name } : null })))],
  ['POST', '/api/routes', (p, b) => {
    const { err: accessErr, allow } = routeAccess(b);
    if (accessErr) return accessErr;
    const { err: hubErr, hub } = hubEntry(b);
    if (hubErr) return hubErr;
    const err = validateRoute(b, 0);
    if (err) return err;
    const r = { id: nextId++, name: b.name, host: b.host, path_prefix: b.path_prefix || '', kind: b.kind, target: b.target, auth: b.auth, allow_list: allow, rate_limit: b.rate_limit ?? null, enabled: b.enabled !== false, created_at: iso(), updated_at: iso(), hub: { visibility: 'users', title: '', subtitle: '', ...hub, has_icon: false, icon_link: '' } };
    db.routes.push(r);
    applied(`route ${r.name} added`, r.auth !== 'none' ? ['caddy', 'authelia'] : ['caddy']);
    audit('route.create', r.name, r.host);
    audit('route.access', r.name, accessText(r));
    audit('route.hub_visibility', r.name, visibilityText(r));
    return ok(r);
  }],
  ['PUT', '/api/routes/{id}', (p, b) => {
    const r = db.routes.find((x) => x.id === +p.id);
    if (!r) return notFound();
    const { err: accessErr, allow } = routeAccess(b);
    if (accessErr) return accessErr;
    const { err: hubErr, hub } = hubEntry(b, r.hub);
    if (hubErr) return hubErr;
    const err = validateRoute(b, r.id);
    if (err) return err;
    const before = accessText(r);
    const shownTo = visibilityText(r);
    const prev = { kind: r.kind, container: r.target?.container };
    Object.assign(r, { name: b.name, host: b.host, path_prefix: b.path_prefix || '', kind: b.kind, target: b.target, auth: b.auth, allow_list: allow, rate_limit: b.rate_limit ?? null, enabled: b.enabled !== false, updated_at: iso() });
    r.hub = { ...r.hub, ...hub, has_icon: r.hub.has_icon, icon_link: r.hub.icon_link };
    // A new target in another stack (or none) drops a link to the old one.
    const moved = prev.kind !== r.kind || prev.container !== r.target?.container;
    if (moved && r.hub.icon_link && r.hub.icon_link.split('/')[0] !== routeStack(r)) r.hub.icon_link = '';
    applied(`route ${r.name} updated`, ['caddy', 'authelia']);
    audit('route.update', r.name, r.host);
    if (accessText(r) !== before) audit('route.access', r.name, `from ${before} to ${accessText(r)}`);
    if (visibilityText(r) !== shownTo) audit('route.hub_visibility', r.name, `from ${shownTo} to ${visibilityText(r)}`);
    return ok(r);
  }],
  ['DELETE', '/api/routes/{id}', (p) => {
    const r = db.routes.find((x) => x.id === +p.id);
    if (!r) return notFound();
    db.routes = db.routes.filter((x) => x !== r);
    db.icons.delete(r.id);
    const client = clientOf(r);
    if (client) client.route_id = null;
    applied(`route ${r.name} removed`, ['caddy', 'authelia']);
    audit('route.delete', r.name, r.host + (client ? `; its OIDC client ${client.name} is kept, without a route` : ''));
    return ok({ ok: true, ...(client ? { unlinked_client: client.name } : {}) });
  }],

  ['GET', '/api/containers', () => ok(db.containers.map(({ unmounted, ...c }) => ({ ...c, ...(logsHidden(c) && { logs_hidden: true }), ...(isUpdating(db.stacks.find((s) => s.name === c.stack)) && { update_running: true }), ...(servicePage(c) && { service_page: true }) })))],
  ['GET', '/api/containers/{id}', (p) => { const c = db.containers.find((x) => x.name === p.id); return c ? ok(containerDetail(c)) : notFound(); }],
  ['GET', '/api/containers/{id}/measurements', (p, b, q) => {
    const c = db.containers.find((x) => x.name === p.id);
    if (!c) return fail(404, 'not_found', 'there is no container with this name');
    return knownPeriod(q.get('period')) ? ok(history.service(c, elsewhereOf(c), q.get('period'))) : unknownPeriod();
  }],
  ['POST', '/api/containers/{id}/{action}', (p) => {
    const c = db.containers.find((x) => x.name === p.id);
    if (!c) return notFound();
    if (!['start', 'stop', 'restart'].includes(p.action)) return notFound();
    if (c.system && p.action === 'stop') return fail(403, 'forbidden', `${c.name} is part of Marineris and cannot be stopped from the UI`);
    audited(`container.${p.action}`, c.name, () => {
      if (p.action !== 'stop') return startAgain([c], p.action);
      stopNow(c);
    });
    return ok({ ok: true });
  }],
  ['DELETE', '/api/containers/{id}', (p) => {
    const c = db.containers.find((x) => x.name === p.id);
    if (!c) return notFound();
    if (c.system) return fail(403, 'forbidden', `${c.name} is part of Marineris and cannot be removed`);
    turned(c, 'stop');
    db.containers = db.containers.filter((x) => x !== c);
    audit('container.remove', c.name);
    return ok({ ok: true });
  }],

  ['GET', '/api/stacks', () => ok(db.stacks.map(stackView).sort(byName))],
  ['POST', '/api/stacks/check', (p, b) => {
    return ok(stackReview(b, db.stacks.find((s) => s.name === b.name)?.acceptances));
  }],
  ['POST', '/api/stacks', (p, b) => {
    if (!/^[a-z0-9][a-z0-9_-]{0,62}$/.test(b.name || '')) return fail(400, 'invalid', 'name: lowercase letters, digits, "-" and "_"', { field: 'name' });
    if (b.name === OWN_PROJECT) return reservedName();
    if (db.stacks.some((s) => s.name === b.name)) return fail(409, 'conflict', `a stack named "${b.name}" already exists`);
    if (!/^services:/m.test(b.compose || '')) return fail(400, 'bad_request', 'compose: the file must define services');
    const s = { name: b.name, compose: b.compose, env: b.env || '', acceptances: [], created_at: iso(), updated_at: iso(), deployed_at: null };
    db.stacks.push(s);
    audit('stack.create', s.name);
    return ok(stackDetail(s));
  }],
  ['GET', '/api/stacks/{name}', (p) => { const s = db.stacks.find((x) => x.name === p.name); return s ? ok(stackDetail(s)) : notFound(); }],
  ['PUT', '/api/stacks/{name}', (p, b) => {
    const s = db.stacks.find((x) => x.name === p.name);
    if (!s) return notFound();
    const locked = lockedOut(s);
    if (locked) return locked;
    if (b.version && b.version !== stackVersion(s)) return stackChanged();
    const off = saveStack(s, { compose: b.compose, env: b.env || '' });
    audit('stack.update', s.name);
    return ok({ ...stackDetail(s), ...off });
  }],
  ['POST', '/api/stacks/{name}/accept', (p, b) => {
    if (!db.session?.rights?.owner) return fail(403, 'not_allowed', 'you are not allowed to do this');
    const stepUp = unconfirmed();
    if (stepUp) return stepUp;
    const s = db.stacks.find((x) => x.name === p.name);
    if (!s) return notFound();
    const { findings } = stackReview(s);
    const current = unsafeSettings(findings);
    if (b.version !== stackVersion(s) || !sameSettings(b.settings || [], current)) return stackChanged();
    if (findings.some((f) => f.level !== 'unsafe')) return stackBlocked(findings);
    if (!current.length) return fail(400, 'bad_request', 'the stack has no unsafe setting to accept');
    s.acceptances = current;
    // Only values the file holds by itself are logged, as on the server.
    const literal = unsafeSettings(stackFindings({ ...s, env: '' })).map(settingKey);
    audit('stack.accept', s.name, current.map((f) => `${f.service ? `${f.service}: ` : ''}${f.setting} = ${literal.includes(settingKey(f)) ? f.value : '(value not in the file)'}`).join('; '));
    const off = settleAutomatic(s);
    return ok({ ...stackDetail(s), ...off });
  }],
  ['POST', '/api/stacks/{name}/rename', (p, b) => {
    const s = db.stacks.find((x) => x.name === p.name);
    if (!s) return notFound();
    const locked = lockedOut(s);
    if (locked) return locked;
    const to = (b.name || '').trim();
    if (!/^[a-z0-9][a-z0-9_-]{0,62}$/.test(to)) return fail(400, 'invalid', 'name: lowercase letters, digits, "-" and "_"', { field: 'name' });
    if (to === s.name) return ok({ name: to });
    if (to === OWN_PROJECT) return reservedName();
    if (db.stacks.some((x) => x.name === to)) return fail(409, 'conflict', `a stack named ${to} already exists`);
    const blocked = stackBlocked(review(stackFindings({ ...s, name: to }, s.name), s.acceptances).findings);
    if (blocked) return blocked;
    const from = s.name;
    for (const c of db.containers.filter((x) => x.stack === from)) {
      c.stack = to;
      if (c.name.startsWith(`${from}-`)) {
        const renamed = to + c.name.slice(from.length);
        for (const r of db.routes) if (r.kind === 'container' && r.target.container === c.name) r.target.container = renamed;
        logs.renamed(c.name, renamed);
        c.name = renamed;
      }
    }
    for (const [k, v] of [...db.serviceIcons]) if (k.startsWith(`${from}/`)) { db.serviceIcons.delete(k); db.serviceIcons.set(to + k.slice(from.length), v); }
    renameVolumes(db.volumes, from, to);
    history.rename(from, to);
    alerting.move(from, to);
    alerts.move(from, to);
    s.name = to;
    for (const r of db.routes) if (r.hub.icon_link === from || r.hub.icon_link?.startsWith(`${from}/`)) r.hub.icon_link = to + r.hub.icon_link.slice(from.length);
    audit('stack.rename', from, `renamed to ${to}`);
    return ok({ name: to });
  }],
  ['POST', '/api/stacks/{name}/{action}', (p, b) => {
    const s = db.stacks.find((x) => x.name === p.name);
    if (!s || !['deploy', 'down', 'restart', 'update', 'start'].includes(p.action)) return notFound();
    if (p.action === 'deploy' || p.action === 'update') {
      const blocked = stackBlocked(stackReview(s).findings);
      if (blocked) return blocked;
    }
    if (p.action === 'deploy') {
      const { refused } = applyShares(s, '', b?.confirmed_shares);
      if (refused) return refused;
    }
    if (p.action === 'update') return startUpdate(s, parseServices(s.compose).map((d) => d.name), s.name);
    const own = db.containers.filter((c) => c.stack === s.name);
    audited(`stack.${p.action}`, s.name, () => {
      if (p.action === 'deploy') converge(s, null);
      else if (p.action !== 'down') startAgain(own, p.action);
      else {
        for (const c of own) turned(c, 'stop');
        db.containers = db.containers.filter((c) => c.stack !== s.name);
      }
    });
    return ok({ ok: true });
  }],
  ['GET', '/api/stack-icons', () => {
    const out = [];
    for (const s of db.stacks) {
      for (const v of stackServices(s).services) {
        if (!v.icon) continue; // its own icon or its route's
        if (v.main) out.push({ stack: s.name, icon: v.icon });
        out.push({ stack: s.name, service: v.name, icon: v.icon });
      }
    }
    return ok(out);
  }],
  ['GET', '/api/stacks/{name}/services', (p) => { const s = db.stacks.find((x) => x.name === p.name); return s ? ok(stackServices(s)) : notFound(); }],
  ['GET', '/api/stacks/{name}/volumes', (p) => (db.stacks.some((x) => x.name === p.name) ? ok(listed(stackVolumes(db, p.name).going)) : notFound())],
  ['GET', '/api/stacks/{name}/services/{service}/measurements', (p, b, q) => {
    const s = db.stacks.find((x) => x.name === p.name);
    if (!s) return notFound();
    if (!parseServices(s.compose).some((d) => d.name === p.service)) return fail(404, 'not_found', 'no such service in this stack');
    if (!knownPeriod(q.get('period'))) return unknownPeriod();
    const deployed = db.containers.some((c) => c.stack === s.name && c.service === p.service);
    return ok(history.service({ stack: s.name, service: p.service }, deployed ? networkElsewhere(s, p.service) : null, q.get('period')));
  }],
  ['PUT', '/api/stacks/{name}/services/{service}', (p, b) => {
    const s = db.stacks.find((x) => x.name === p.name);
    if (!s || !parseServices(s.compose).some((d) => d.name === p.service)) return notFound();
    const locked = lockedOut(s);
    if (locked) return locked;
    const { deploy, version, shares = [], ...edit } = b;
    if (version && version !== stackVersion(s)) return stackChanged();
    let compose, env;
    try {
      ({ compose, env } = editShares(s.compose, shares, s.env)); // first: the mounts declare the volumes that are missing
      compose = editService(compose, p.service, edit);
    } catch (err) {
      if (err.field) return fail(400, 'invalid', err.message, { field: err.field });
      return fail(400, 'bad_request', err.message);
    }
    const refused = stackFindings({ ...s, compose, env }).filter((f) => f.level !== 'unsafe');
    if (refused.length) return stackBlocked(refused);
    const pending = pendingChanges(s); // besides this one
    const off = saveStack(s, { compose, env });
    audit('stack.service.update', `${s.name}/${p.service}`);
    const asks = !!deploy && !stackBlocked(stackReview(s).findings) && !!applyShares(s, p.service).refused;
    const deployed = !!deploy && !asks && !stackBlocked(stackReview(s).findings);
    if (deployed) audited('stack.recreate', `${s.name}/${p.service}`, () => converge(s, [p.service], { applied: !pending || parseServices(s.compose).length === 1 }));
    return ok({ ...stackDetail(s), ...off, deployed, ...(asks ? { shares_changed: true } : {}) });
  }],
  ['POST', '/api/stacks/{name}/automatic-failure/close', (p, b) => {
    const s = db.stacks.find((x) => x.name === p.name);
    if (!s) return notFound();
    alerts.closeFailure(s, b.started_at);
    return ok({ ok: true });
  }],
  ['PUT', '/api/stacks/{name}/services/{service}/automatic', (p, b) => {
    const s = db.stacks.find((x) => x.name === p.name);
    const service = s && parseServices(s.compose).find((d) => d.name === p.service);
    if (!service) return notFound();
    const unsafe = isUnsafe(s);
    if (unsafe && !db.session?.rights?.owner) return fail(403, 'stack_unsafe', 'this stack has an unsafe setting: only the Owner chooses which of its services are updated automatically');
    if (b.automatic && isPinned(service.image)) return fail(409, 'pinned', 'the file names this image by its digest, or says never to download it (pull_policy: never): it never has an update');
    settleAutomatic(s);
    if (b.automatic !== automaticOf(s, unsafe).includes(p.service)) {
      if (b.automatic) s.automatic = { ...s.automatic, [p.service]: unsafe };
      else delete s.automatic[p.service];
      audit('stack.service.automatic', `${s.name}/${p.service}`, b.automatic ? 'on' : 'off');
    }
    return ok({ automatic: b.automatic });
  }],
  ['POST', '/api/stacks/{name}/services/{service}/{action}', (p, b) => {
    const s = db.stacks.find((x) => x.name === p.name);
    if (!s || !parseServices(s.compose).some((d) => d.name === p.service)) return notFound();
    const own = db.containers.filter((c) => c.stack === s.name && c.service === p.service);
    const blocked = ['recreate', 'update', 'return'].includes(p.action) ? stackBlocked(stackReview(s).findings) : undefined;
    if (blocked) return blocked;
    if (p.action === 'update' || p.action === 'return') return startUpdate(s, [p.service], `${s.name}/${p.service}`, p.action === 'return');
    const { refused, services: too = [] } = p.action === 'recreate' ? applyShares(s, p.service, b?.confirmed_shares) : {};
    if (refused) return refused;
    if (!['recreate', 'start', 'stop', 'restart'].includes(p.action)) return notFound();
    if (p.action !== 'recreate' && !own.length) return fail(409, 'not_deployed', 'the service has no container: deploy the stack first');
    audited(p.action === 'recreate' ? 'stack.recreate' : `container.${p.action}`, `${s.name}/${p.service}`, () => {
      if (p.action === 'recreate') return converge(s, [p.service, ...too, ...followersOf(s, [p.service])], { applied: !pendingChanges(s) || parseServices(s.compose).length === 1 });
      if (p.action !== 'stop') return startAgain(own, p.action);
      own.forEach(stopNow);
    });
    return ok({ ok: true });
  }],
  ['PUT', '/api/stacks/{name}/icons/{service}', (p, b) => {
    let url = '';
    if (b.name) {
      if (!/^[a-z0-9][a-z0-9-]{0,63}$/.test(b.name)) return fail(400, 'invalid', "name: icons: an icon name uses lowercase letters, digits and '-'", { field: 'name' });
      url = `https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/png/${b.name}.png`;
    } else if (b.url) {
      if (!/^https:\/\//.test(b.url)) return fail(502, 'icon_fetch', 'icons: the icon URL must be an https:// URL');
      url = b.url;
    } else if (b.data) {
      const type = imageType(b.data);
      if (!type) return fail(400, 'invalid', 'data: icons: not a PNG, JPEG, WebP, GIF, ICO or SVG image (max 512 KB)', { field: 'data' });
      url = `data:${type};base64,${b.data}`;
    } else return fail(400, 'bad_request', 'give data, url or name');
    db.serviceIcons.set(`${p.name}/${p.service}`, url);
    return ok({ ok: true, content_type: 'image/png' });
  }],
  ['DELETE', '/api/stacks/{name}/icons/{service}', (p) => { db.serviceIcons.delete(`${p.name}/${p.service}`); return ok({ ok: true }); }],
  ['DELETE', '/api/stacks/{name}', (p, b, q) => {
    const s = db.stacks.find((x) => x.name === p.name);
    if (!s) return notFound();
    const locked = lockedOut(s);
    if (locked) return locked;
    db.stacks = db.stacks.filter((x) => x.name !== p.name);
    history.forget(p.name);
    alerting.move(p.name);
    alerts.move(p.name);
    db.containers = db.containers.filter((c) => c.stack !== p.name);
    const kept = q.get('volumes') === 'true' ? removeVolumesOf(p.name) : [];
    audit('stack.delete', p.name);
    return ok({ ok: true, kept_volumes: kept });
  }],

  ['GET', '/api/updates/check', () => ok({ ...db.lastCheck })],
  ['POST', '/api/updates/check', () => { checkForUpdates(); return { ok: true, status: 202, data: { ...db.lastCheck } }; }],

  ['POST', '/api/new-version/hide', (p, b) => {
    if (b.version === db.newVersion?.version) {
      db.newVersion = null;
      audit('new_version.hide', b.version);
    }
    return ok({ ok: true });
  }],

  ['GET', '/api/volumes', () => ok(listed(db.volumes).sort(byName))],
  ['DELETE', '/api/volumes/{name}', (p) => {
    const v = db.volumes.find((x) => x.name === p.name);
    if (!v) return notFound();
    if (v.system) return fail(403, 'forbidden', 'system volumes cannot be removed');
    const locked = db.stacks.filter((s) => s.acceptances.length).flatMap(lockedVolumes).find((x) => x.name === v.name);
    if (locked && !db.session?.rights?.owner) return fail(403, 'stack_locked', `the volume ${v.name} belongs to the stack ${locked.stack}, whose unsafe settings the Owner accepted: only the Owner can delete it`);
    if (v.stack && db.containers.some((c) => c.stack === v.stack)) return fail(409, 'conflict', 'the volume is in use');
    db.volumes = db.volumes.filter((x) => x !== v);
    audit('volume.remove', v.name);
    return ok({ ok: true });
  }],
  ['GET', '/api/networks', () => ok(db.networks.toSorted(byName))],

  ['GET', '/api/config/summary', () => ok(configSummary())],
  ['GET', '/api/config/authelia/settings', () => ok({ settings: db.authelia, limits: AUTHELIA_LIMITS })],
  ['PUT', '/api/config/authelia/settings', (p, b) => saveAuthelia(b)],
  ...alerts.routes,
  ...alerting.routes,
  ...heartbeatRoutes({ db, ok, fail, notFound, audit, unconfirmed }),
  ...webhookRoutes({ db, ok, fail, notFound, audit, unconfirmed, newID: () => nextId++, alerting }),
  ...emailRoutes({ db, ok, fail, notFound, audit, applied }),
  ...shield.routes,
  ...oidc.routes,
  ...override.routes,
  ['GET', '/api/config/components/{component}/current', (p) => (db.configs[p.component] ? ok({ component: p.component, content: override.content(p.component) }) : notFound())],
  ['GET', '/api/config/components/{component}/history', (p) => ok(db.history.filter((v) => v.component === p.component).map(versionView))],
  ['GET', '/api/config/versions/{id}', (p) => { const v = db.history.find((x) => x.id === +p.id); return v ? ok({ version: versionView(v), content: override.content(v.component) }) : notFound(); }],
  ['POST', '/api/config/versions/{id}/rollback', (p) => rollback(+p.id)],
  ['POST', '/api/config/apply', () => { applied('manual apply', ['caddy', 'authelia']); return ok({ ok: true, at: iso() }); }],

  // Users (the demo visitor is the Owner, user 1).
  ['GET', '/api/users', () => ok(db.users.map(userView))],
  ['GET', '/api/users/{id}', (p) => withUser(p, (u) => ok(userDetail(u)))],
  ['PUT', '/api/users/{id}', (p, b) => withUser(p, (u) => {
    if ('username' in b) return fail(400, 'bad_request', 'invalid request body: unknown field "username"');
    const name = (b.display_name || '').trim();
    if (!/^[\p{L}\p{N}]([\p{L}\p{N} ._()'’-]{0,62}[\p{L}\p{N}._()'’-])?$/u.test(name)) return fail(400, 'invalid', "display_name: must be 1-64 characters: letters, digits, spaces, apostrophes, '.', '_', '(', ')' or '-', starting with a letter or digit", { field: 'display_name' });
    const email = (b.email || '').trim();
    const why = emailError(email, { users: db.users, invites: db.links || [], current: u.email });
    if (why) return fail(400, 'invalid', `email: ${why}`, { field: 'email' });
    // Apps may know them by their address: changing it needs a step-up.
    const moved = email !== u.email;
    const stepUp = moved && unconfirmed();
    if (stepUp) return stepUp;
    const details = moved ? `e-mail: ${u.email || 'none'} → ${email || 'none'}` : '';
    Object.assign(u, { display_name: name, email, updated_at: iso() });
    audit('user.update', u.username, details);
    applied(`user ${u.username} updated`, ['authelia']);
    return ok(userDetail(u));
  })],
  ['PUT', '/api/users/{id}/groups', (p, b) => withUser(p, (u) => {
    const want = b.groups || [];
    if (want.some((g) => g === 'admins' || g === 'proxy-admins')) return fail(403, 'builtin_group', 'admins and proxy-admins are managed by the Owner');
    if (want.some((g) => !db.groupNames.includes(g))) return fail(400, 'invalid', 'groups: no such Group', { field: 'groups' });
    u.groups = [...u.groups.filter((g) => g === 'admins' || g === 'proxy-admins'), ...want].sort();
    audit('user.groups', u.username, want.join(','));
    applied(`groups of ${u.username} changed`, ['authelia']);
    return ok(userDetail(u));
  })],
  ['POST', '/api/users/{id}/disable', (p) => setUserDisabled(p, true)],
  ['POST', '/api/users/{id}/enable', (p) => setUserDisabled(p, false)],
  ['DELETE', '/api/users/{id}', (p) => withUser(p, (u) => {
    if (u.id === 1) return fail(409, 'self', 'you cannot do this to your own User');
    const left = (items) => items.filter((x) => holds(x, u).direct).map((x) => x.name).sort();
    const detail = allowListsLeft(left(db.routes), left(db.oidcClients));
    db.users = db.users.filter((x) => x !== u);
    for (const x of withAllowList()) x.allow_list.users = x.allow_list.users.filter((y) => y.id !== u.id);
    oidc.allowListsChanged();
    audit('user.delete', u.username, detail);
    applied(`user ${u.username} deleted`, ['authelia']);
    return ok({ ok: true });
  })],

  // Invites (pending ones in db.links; nobody can accept them in the demo).
  ['POST', '/api/invites', (p, b) => {
    const username = (b.username || '').trim();
    if (!/^[a-z0-9][a-z0-9._-]{1,31}$/.test(username)) return fail(400, 'invalid', "username: must be 2-32 characters: lowercase letters, digits, '.', '_' or '-', starting with a letter or digit", { field: 'username' });
    const links = (db.links ||= []);
    if (db.users.some((u) => u.username.toLowerCase() === username)) return fail(400, 'invalid', 'username: is already taken', { field: 'username' });
    if (links.some((l) => l.username === username)) return fail(400, 'invalid', 'username: is reserved by a pending Invite', { field: 'username' });
    const email = (b.email || '').trim();
    const why = emailError(email, { users: db.users, invites: links });
    if (why) return fail(400, 'invalid', `email: ${why}`, { field: 'email' });
    const groups = (b.groups || []).map((g) => g.trim().toLowerCase());
    if (groups.some((g) => BUILTIN_GROUPS.includes(g))) return fail(403, 'builtin_group', 'admins and proxy-admins are managed by the Owner');
    if (groups.some((g) => !db.groupNames.includes(g))) return fail(400, 'invalid', 'groups: no such Group', { field: 'groups' });
    const link = {
      id: (links.reduce((m, l) => Math.max(m, l.id), 0) || 0) + 1, kind: 'invite', username,
      display_name: (b.display_name || '').trim() || username, email, groups: groups.sort(),
      created_by: 'admin', created_at: iso(), expires_at: new Date(Date.now() + 72 * 3600 * 1000).toISOString(),
    };
    links.push(link);
    audit('invite.create', username, groups.join(','));
    return ok({ ...link, url: `https://auth.example.com/marineris-link/#demo-${link.id}-not-a-real-link` });
  }],
  ['GET', '/api/links', () => ok(db.links || [])],
  ['DELETE', '/api/links/{id}', (p) => {
    const l = (db.links || []).find((x) => x.id === +p.id);
    if (!l) return notFound();
    db.links = db.links.filter((x) => x !== l);
    audit(`${l.kind}.revoke`, l.username);
    return ok({ ok: true });
  }],

  // Groups (custom ones in db.groupNames; memberships live on the users).
  ['GET', '/api/groups', () => ok(groupList())],
  ['POST', '/api/groups', (p, b) => {
    const bad = groupNameError(b.name);
    if (bad) return bad;
    db.groupNames = [...db.groupNames, b.name].sort();
    audit('group.create', b.name);
    return { ...ok(groupList().find((g) => g.name === b.name)), status: 201 };
  }],
  ['PUT', '/api/groups/{name}', (p, b) => withGroup(p, () => {
    const bad = groupNameError(b.name);
    if (bad) return bad;
    db.groupNames = db.groupNames.map((g) => (g === p.name ? b.name : g)).sort();
    for (const u of db.users) u.groups = u.groups.map((g) => (g === p.name ? b.name : g)).sort();
    // Allow-lists hold Groups by id: a rename follows.
    db.groupIds[b.name] = groupId(p.name);
    delete db.groupIds[p.name];
    for (const x of withAllowList()) for (const g of x.allow_list.groups) if (g.name === p.name) g.name = b.name;
    oidc.allowListsChanged();
    audit('group.rename', b.name, `from ${p.name}`);
    applied(`group ${p.name} renamed to ${b.name}`, ['authelia']);
    return ok(groupList().find((g) => g.name === b.name));
  })],
  ['DELETE', '/api/groups/{name}', (p) => withGroup(p, () => {
    const { routes, clients } = groupList().find((g) => g.name === p.name);
    db.groupNames = db.groupNames.filter((g) => g !== p.name);
    for (const u of db.users) u.groups = u.groups.filter((g) => g !== p.name);
    for (const x of withAllowList()) x.allow_list.groups = x.allow_list.groups.filter((g) => g.name !== p.name);
    oidc.allowListsChanged();
    audit('group.delete', p.name, allowListsLeft(routes.map((r) => r.name), clients.map((c) => c.name)));
    applied(`group ${p.name} deleted`, ['authelia']);
    return ok({ ok: true });
  })],
  // Owner powers (listed before the custom Group routes: first match wins).
  ['PUT', '/api/groups/admins/members/{id}', (p) => builtinMember('admins', p, true)],
  ['DELETE', '/api/groups/admins/members/{id}', (p) => builtinMember('admins', p, false)],
  ['PUT', '/api/groups/proxy-admins/members/{id}', (p) => builtinMember('proxy-admins', p, true)],
  ['DELETE', '/api/groups/proxy-admins/members/{id}', (p) => builtinMember('proxy-admins', p, false)],
  ['POST', '/api/owner', (p, b) => {
    if (!db.session?.rights?.owner) return fail(403, 'not_allowed', 'you are not allowed to do this');
    const u = db.users.find((x) => x.id === +b.user_id);
    if (!u) return notFound();
    if (u.id === ownerID()) return fail(409, 'self', 'you cannot do this to your own User');
    if (!u.groups.includes('admins')) return fail(409, 'not_administrator', 'only Administrators can be Proxy & SSO Administrators or the Owner');
    if (u.disabled) return fail(409, 'target_disabled', 'a Disabled User cannot become the Owner');
    db.ownerID = u.id;
    db.session.rights.owner = false;
    audit('owner.transfer', u.username, 'from admin');
    return ok({ ok: true });
  }],
  ['PUT', '/api/groups/{name}/members/{id}', (p) => groupMember(p, true)],
  ['DELETE', '/api/groups/{name}/members/{id}', (p) => groupMember(p, false)],
];

const BUILTIN_GROUPS = ['admins', 'proxy-admins'];

function groupList() {
  const member = (name) => db.users
    .filter((u) => u.groups.includes(name))
    .map((u) => ({ id: u.id, username: u.username, display_name: u.display_name }))
    .sort((a, b) => a.username.localeCompare(b.username));
  // The Restricted routes or clients allowing the Group; last: it is their only entry.
  const allowing = (items, name) => items
    .filter((r) => r.auth === 'restricted' && r.allow_list.groups.some((g) => g.name === name))
    .map((r) => ({ id: r.id, name: r.name, last: r.allow_list.groups.length + r.allow_list.users.length === 1 }))
    .sort((a, b) => a.name.localeCompare(b.name) || a.id - b.id);
  const group = (name, builtin) => ({
    id: groupId(name), name, builtin, members: member(name), routes: allowing(db.routes, name), clients: allowing(db.oidcClients, name),
    member_clients: clientRefs((c) => db.users.some((u) => u.groups.includes(name) && admits(c, u))),
  });
  return [...BUILTIN_GROUPS.map((name) => group(name, true)), ...db.groupNames.map((name) => group(name, false))];
}

function groupNameError(name) {
  if (!/^[a-z0-9][a-z0-9_-]{1,31}$/.test(name || '')) return fail(400, 'invalid', "name: must be 2-32 characters: lowercase letters, digits, '_' or '-', starting with a letter or digit", { field: 'name' });
  if (BUILTIN_GROUPS.includes(name)) return fail(400, 'invalid', 'name: is reserved for a built-in Group', { field: 'name' });
  if (db.groupNames.includes(name)) return fail(409, 'conflict', 'an item with the same name already exists');
  return null;
}

function withGroup(p, fn) {
  if (BUILTIN_GROUPS.includes(p.name)) return fail(403, 'builtin_group', 'admins and proxy-admins are managed by the Owner');
  return db.groupNames.includes(p.name) ? fn() : notFound();
}

function groupMember(p, add) {
  const action = add ? 'group.member_add' : 'group.member_remove';
  return withGroup(p, () => withUser(p, (u) => {
    u.groups = add ? [...new Set([...u.groups, p.name])].sort() : u.groups.filter((g) => g !== p.name);
    audit(action, p.name, u.username);
    applied(`${action} ${p.name} ${u.username}`, ['authelia']);
    return ok(groupList().find((g) => g.name === p.name));
  }));
}

// Same rules as internal/store (AddBuiltinMember, RemoveBuiltinMember).
function builtinMember(group, p, add) {
  if (!db.session?.rights?.owner) return fail(403, 'not_allowed', 'you are not allowed to do this');
  const action = add ? 'group.member_add' : 'group.member_remove';
  return withUser(p, (u) => {
    if (add && group === 'proxy-admins' && !u.groups.includes('admins')) return fail(409, 'not_administrator', 'only Administrators can be Proxy & SSO Administrators or the Owner');
    if (!add && group === 'admins' && u.groups.includes('admins')) {
      if (db.users.filter((x) => x.groups.includes('admins')).length === 1) return fail(409, 'last_administrator', 'admins cannot lose its last member');
      if (u.id === ownerID()) return fail(409, 'owner_administrator', 'the Owner stays an Administrator; hand ownership over first');
    }
    const drop = group === 'admins' ? ['admins', 'proxy-admins'] : [group];
    u.groups = add ? [...new Set([...u.groups, group])].sort() : u.groups.filter((g) => !drop.includes(g));
    audit(action, group, u.username);
    applied(`${action} ${group} ${u.username}`, ['authelia']);
    return ok(groupList().find((g) => g.name === group));
  });
}

function ownerID() {
  return db.ownerID ?? 1;
}

function userView(u) {
  return { ...u, state: u.disabled ? 'disabled' : 'active', owner: u.id === ownerID(), email_shared: emailShared(db.users, u) };
}

// A User's own page: userView plus the Restricted routes and the OIDC clients
// admitting them (directly, and through which Groups), like GET /api/users/{id}.
function userDetail(u) {
  const admitting = (items) => items
    .filter((x) => admits(x, u))
    .map((x) => ({ id: x.id, name: x.name, enabled: x.enabled, ...holds(x, u), any_user: x.auth !== 'restricted' }))
    .sort((a, b) => a.name.localeCompare(b.name));
  const routes = admitting(db.routes).filter((r) => !r.any_user).map(({ any_user, ...r }) => r);
  return { ...userView(u), routes, clients: admitting(db.oidcClients) };
}

function withUser(p, fn) {
  const u = db.users.find((x) => x.id === +p.id);
  return u ? fn(u) : notFound();
}

function setUserDisabled(p, disabled) {
  return withUser(p, (u) => {
    if (u.id === 1) return fail(409, 'self', 'you cannot do this to your own User');
    u.disabled = disabled;
    audit(disabled ? 'user.disable' : 'user.enable', u.username);
    applied(`${disabled ? 'user.disable' : 'user.enable'} ${u.username}`, ['authelia']);
    return ok(userDetail(u));
  });
}

const compiled = routes.map(([method, pattern, fn]) => {
  const names = [];
  const re = new RegExp('^' + pattern.replace(/\{(\w+)\}/g, (_, n) => (names.push(n), '([^/]+)')) + '$');
  return { method, pattern, re, names, fn };
});

db.sessionTemplate = db.session;

// Answers one API call like the real server would.
export async function handle(method, url, body) {
  await new Promise((r) => setTimeout(r, 60 + Math.random() * 120)); // a little latency
  const [path, qs = ''] = url.split('?');
  for (const r of compiled) {
    if (r.method !== method) continue;
    const m = path.match(r.re);
    if (!m) continue;
    const params = Object.fromEntries(r.names.map((n, i) => [n, decodeURIComponent(m[i + 1])]));
    const open = path === '/api/meta' || path === '/api/visitors/hub' || path.startsWith('/api/branding/') && method === 'GET' || path === '/api/health' || path.startsWith('/api/auth/login') || path === '/api/auth/passkey/begin';
    if (!open && !db.session) return unauthenticated();
    for (const c of db.containers) if (c.state === 'restarting') c.status = logs.statusOf(c);
    let answer;
    try {
      answer = crossesUpdate(method, r.pattern, params) || r.fn(params, body || {}, new URLSearchParams(qs));
    } catch (err) {
      if (!(err instanceof NotMounted)) throw err;
      await later(4000);
      answer = fail(502, 'docker', err.message, { reason: 'mount' });
    }
    history.observe();
    alerts.observe();
    return answer;
  }
  return notFound();
}

// download answers with a file: the log of a container.
export async function download(path) {
  if (!db.session) return unauthenticated();
  const c = containerNamed(decodeURIComponent(/^\/api\/containers\/([^/]+)\/logs\/download$/.exec(path)?.[1] ?? ''));
  if (!c) return fail(404, 'not_found', 'there is no container with this name');
  if (unreadable(c)) return fail(409, 'unreadable', 'this log cannot be read: the logging driver of the container (“none”, for example) keeps nothing that Docker can give back');
  return logRefused(c) || ok({ name: `${c.name}_${new Date().toISOString().slice(0, 10)}.log`, text: logs.wholeLog(c) });
}

// stream answers what goes on: the live logs. body gives its text, piece by piece.
export async function stream(url, headers, signal) {
  const [path, query] = url.split('?');
  const position = headers['Last-Event-ID'] || '';
  const { refused, containers, container, service } = db.session ? logView(path, position) : { refused: unauthenticated() };
  const first = Number(new URLSearchParams(query).get('lines')) || undefined;
  return refused || { ok: true, status: 200, body: logs.liveLog(containers, position, signal, { first, container, service }) };
}
