// The Alerts in the static demo: they open and close with the state of the sample
// server, as internal/api/watch.go and internal/services judge the real one, and say
// the same as internal/api/alerts.go and alert_history.go.
import { containerLogsAddress } from '../lib/containeraddress.js';
import { isUp } from '../lib/containerstate.js';
import { logsAddress } from '../lib/stackaddress.js';
import { DISKS, disksAt, momentAt } from './usage.js';

const STEADY = 5 * 60000; // how long a service has to run before its Alert closes
const REFUSED = 2 * 60000; // and to stay down before one opens
const DISK_MARGIN = 2; // points under the threshold
const PER_PAGE = 50;

const COMPONENTS = { caddy: 'Caddy', authelia: 'Authelia' };
const SERVICE_TITLES = { service_stopped: 'Service stopped', service_looping: 'Service restarting in a loop', service_unhealthy: 'Service unhealthy' };

// What an Alert is called, by kind: title, name of its subject, and page.
const KINDS = {
  disk: (a) => ['Disk nearly full', a.subject, '/dashboard'],
  service: (a) => {
    const [stack, name] = a.subject.split('/');
    return [SERVICE_TITLES[a.type], `${name} of ${stack}`, `/stacks/${stack}`];
  },
  certificate: (a) => ['Certificate renewal late', a.subject, '/domains'],
  component: (a) => ['Component down', a.subject, '/crowdsec'], // the history has CrowdSec only
  override: (a) => ['Override suspended', COMPONENTS[a.subject], '/proxy'],
  dns_profile: (a) => ['DNS profile test failed', a.subject, '/dns'],
  automatic_update: (a) => ['Automatic update failed', a.subject, `/stacks/${a.subject}`],
};

// What an open one says.
const MESSAGES = {
  disk: (a) => `The disk "${a.subject}" is ${a.percent} % full.`,
  service: (a) => {
    const [stack, name] = a.subject.split('/');
    if (a.share) return `The service "${name}" of "${stack}" could not start: the Network share "${a.share}" could not be mounted.`;
    return `The service "${name}" of "${stack}" restarts in a loop. It last ended with exit code ${a.exit_code}.`;
  },
  override: (a) => `The ${COMPONENTS[a.subject]} Override is suspended: ${COMPONENTS[a.subject]} runs without it.`,
  dns_profile: (a) => `DNS profile "${a.subject}" failed its last test.`,
  automatic_update: (a) => `The last Automatic update of the stack ${a.subject} failed.`,
};

export function alertsOf({ db, ok, fail, audit, newID, hasPage }) {
  const iso = () => new Date().toISOString();
  const same = (a, b) => a.kind === b.kind && a.subject === b.subject;

  // What is wrong now. holds: only keeps open the Alert there is.
  function findings() {
    const now = Date.now() / 1000;
    const warning = (kind, type, subject, more) => ({ kind, type, subject, level: 'warning', ...more });
    const found = [];
    // The data's disk is less than half full, under the lowest threshold there is.
    const percent = (100 * disksAt(momentAt(now, 10), now).backup) / DISKS.backup;
    const threshold = db.alertSettings.disk_percent;
    if (percent > threshold - DISK_MARGIN) found.push(warning('disk', 'disk_full', 'Backup', { percent: Math.floor(percent), holds: percent < threshold }));
    for (const c of db.containers) {
      if (c.system || !c.service) continue;
      const subject = `${c.stack}/${c.service}`;
      if (c.state === 'restarting') found.push({ kind: 'service', type: 'service_looping', subject, level: 'critical', stack: c.stack, exit_code: 1, share: undefined });
      else if (notStarted(c)) found.push({ kind: 'service', type: 'service_stopped', subject, level: 'critical', stack: c.stack, share: c.unmounted.volume, holds: Date.now() - Date.parse(c.unmounted.at) < REFUSED });
      else if (c.state === 'running' && settling(subject)) found.push({ kind: 'service', subject, holds: true });
    }
    for (const [component, o] of Object.entries(db.overrides)) if (o.suspended) found.push(warning('override', 'configuration', component));
    for (const p of db.profiles) if (p.last_test_at && !p.last_test_ok) found.push(warning('dns_profile', 'dns_profile', p.name));
    for (const s of db.stacks) if (s.automatic_failure) found.push(warning('automatic_update', 'automatic_update_failed', s.name, { stack: s.name }));
    return found;
  }

  // Whether a container is down for a Network share that Docker still has.
  const notStarted = (c) => c.unmounted && !isUp(c) && db.volumes.some((v) => v.name === c.unmounted.volume);

  // Whether a service with an Alert runs again, but not for long enough to close it.
  function settling(subject) {
    const a = db.openAlerts.find((x) => same(x, { kind: 'service', subject }));
    if (!a) return false;
    a.runs_since ??= Date.now();
    return Date.now() - a.runs_since < STEADY;
  }

  // Why the settings want no such Alert, or ''.
  const unwanted = ({ kind, type, subject }) => {
    if (db.alertSettings.off.includes(type)) return 'type_off';
    return kind === 'service' && db.alertSettings.left_out.includes(subject) ? 'left_out' : '';
  };

  function close(a, why, by) {
    db.openAlerts = db.openAlerts.filter((x) => x !== a);
    db.closedAlerts.unshift({ ...a, closed_at: iso(), why, closed_by: by });
  }

  // observe opens and closes the Alerts, as a round of the server does.
  function observe() {
    const found = findings();
    for (const a of db.openAlerts) {
      const now = found.find((f) => same(f, a));
      const why = unwanted(a) || (now ? '' : 'ended');
      if (why) close(a, why);
      else {
        const { holds, ...facts } = now;
        Object.assign(a, facts);
        if (!holds) delete a.runs_since;
      }
    }
    for (const { holds, ...f } of found) {
      if (!holds && !unwanted(f) && !db.openAlerts.some((a) => same(a, f))) db.openAlerts.push({ id: `alert-${newID()}`, opened_at: iso(), ...f });
    }
  }

  // Where the log of a service is, unless its container is gone: as logsPage in
  // internal/api/alerts.go.
  function logsPage({ kind, subject }) {
    const c = kind === 'service' && db.containers.find((x) => `${x.stack}/${x.service}` === subject);
    if (!c) return {};
    return { logs: hasPage(c.stack, c.service) ? logsAddress(c.stack, c.service) : containerLogsAddress(c.name) };
  }

  // The open Alerts, the critical first, then the latest.
  function open() {
    observe();
    return db.openAlerts
      .map((a) => {
        const { id, level, opened_at, muted_by, muted_at, stack } = a;
        const update = a.kind === 'automatic_update' && { code: 'automatic_update_failed', update: db.stacks.find((s) => s.name === stack).automatic_failure };
        const [, , page] = KINDS[a.kind](a);
        // A project made outside Marineris has no page.
        const link = a.kind === 'service' && !db.stacks.some((s) => s.name === stack) ? '/containers' : page;
        return { id, level, opened_at, muted_by, muted_at, stack, message: MESSAGES[a.kind](a), link, ...logsPage(a), ...update };
      })
      .sort((a, b) => (b.level === 'critical') - (a.level === 'critical') || b.opened_at.localeCompare(a.opened_at));
  }

  const notOpen = () => fail(404, 'not_open', 'this Alert is no longer open');

  const mute = (muting) => ({ id }) => {
    observe();
    const a = db.openAlerts.find((x) => x.id === id);
    if (!a) return notOpen();
    if (muting !== !!a.muted_by) {
      Object.assign(a, muting ? { muted_by: 'admin', muted_at: iso() } : { muted_by: undefined, muted_at: undefined });
      const [title, subject] = KINDS[a.kind](a);
      audit(`alert.${muting ? '' : 'un'}mute`, `${title}: ${subject}`);
    }
    return ok({ ok: true });
  };

  // Closes the failed Automatic update of a stack that the page showed, with its
  // Alert, which there is not when its type is off.
  function closeFailure(s, startedAt) {
    if (s.automatic_failure?.started_at !== startedAt) return;
    observe();
    const a = db.openAlerts.find((x) => same(x, { kind: 'automatic_update', subject: s.name }));
    if (a) close(a, 'by_hand', 'admin');
    delete s.automatic_failure;
    audit('stack.automatic_failure.close', s.name);
  }

  function past(p, b, q) {
    observe();
    const total = db.closedAlerts.length;
    const pages = Math.max(1, Math.ceil(total / PER_PAGE));
    const page = Math.min(+(q.get('page') || 1), pages);
    const alerts = db.closedAlerts.slice((page - 1) * PER_PAGE, page * PER_PAGE).map((a) => {
      const { id, type, level, opened_at, closed_at, why, closed_by, muted_by } = a;
      const [title, subject, link] = KINDS[a.kind](a);
      const gone = link.startsWith('/stacks/') && !db.stacks.some((s) => s.name === a.stack);
      return { id, type, title, subject, level, opened_at, closed_at, why, closed_by, muted_by, link: gone ? '' : link };
    });
    return ok({ alerts, total, page, pages });
  }

  return {
    observe,
    open,
    closeFailure,
    // What the bell shows.
    bell() {
      const alerts = open().filter((a) => !a.muted_by);
      return { count: alerts.length, critical: alerts.filter((a) => a.level === 'critical').length };
    },
    // The mark of a stack: how many Alerts are about it, and the most serious level.
    mark(stack) {
      const about = open().filter((a) => a.stack === stack);
      return about.length ? { alerts: { level: about[0].level, count: about.length } } : {};
    },
    // The Alerts follow their stack. Those of a deleted one (without to) keep its
    // name, and a later stack of that name does not get them.
    move(stack, to) {
      for (const a of [...db.openAlerts, ...db.closedAlerts]) {
        if (a.stack !== stack) continue;
        a.stack = to;
        if (to) a.subject = to + a.subject.slice(stack.length);
      }
    },
    routes: [
      ['GET', '/api/alerts', () => ok({ alerts: open() })],
      ['GET', '/api/alerts/history', past],
      ['POST', '/api/alerts/{id}/mute', mute(true)],
      ['POST', '/api/alerts/{id}/unmute', mute(false)],
      ['POST', '/api/alerts/{id}/close', (p, b) => {
        observe();
        const a = db.openAlerts.find((x) => x.id === p.id);
        if (!a) return notOpen();
        if (a.kind !== 'automatic_update') return fail(409, 'closes_by_itself', 'this Alert closes by itself once the problem ends: mute it instead');
        closeFailure(db.stacks.find((s) => s.name === a.stack), b.started_at);
        return ok({ ok: true });
      }],
    ],
  };
}
