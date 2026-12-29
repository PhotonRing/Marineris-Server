// The Alert settings in the static demo: same answers as
// internal/api/alert_settings.go.
const TYPES = [
  ['service_stopped', 'Service stopped', 'A service ended by itself with an error, and is still down two minutes later.'],
  ['service_looping', 'Service restarting in a loop', 'A service ended by itself three times within ten minutes.'],
  ['service_unhealthy', 'Service unhealthy', 'The health check of a service has failed for two minutes.'],
  ['disk_full', 'Disk nearly full', 'A disk reaches the threshold.'],
  ['memory_full', 'Memory nearly full', 'The memory is above the threshold, on average over ten minutes.'],
  ['certificate_late', 'Certificate renewal late', 'A certificate should have been renewed: less than a sixth of its lifetime is left.'],
  ['component_down', 'Component down', 'Docker, Caddy, Authelia, Valkey or CrowdSec has not answered for two minutes.'],
  ['configuration', 'Configuration not applied', 'A change of Caddy or Authelia failed, an Override is suspended, or Caddy is not on the apps network.'],
  ['dns_profile', 'DNS profile test failed', 'The last test of a DNS profile failed.'],
  ['automatic_update_failed', 'Automatic update failed', 'The last Automatic update of a stack failed.'],
  ['sending_fails', 'Sending fails', 'Nothing has got through to a destination of the Alerts for an hour. The others are told.'],
].map(([id, name, opens]) => ({ id, name, opens }));
const LIMITS = { min: 50, max: 99 };

// closeUnwanted closes the open Alerts of the types that are off.
export function alertSettings({ db, ok, fail, audit, unconfirmed, closeUnwanted }) {
  db.alertSettings ??= { off: [], disk_percent: 90, memory_percent: 95, left_out: [], critical_to: ['email'], warning_to: ['email'] };
  const refuse = (field, why) => fail(400, 'invalid', `${field}: ${why}`, { field });
  const idOf = (c) => (c.stack && c.service ? `${c.stack}/${c.service}` : c.name);

  const destinations = () => [
    { id: 'email', name: 'E-mail' },
    ...(db.webhooks ?? []).map(({ id, name }) => ({ id: `webhook:${id}`, name })).sort((a, b) => a.name.localeCompare(b.name)),
  ];

  // Nothing is ever sent: there is no last success.
  function email() {
    const admins = db.users.filter((u) => !u.disabled && u.groups.includes('admins') && u.email);
    const recipients = admins.filter((u) => u.id !== db.user.id || db.session?.alert_emails !== false).length;
    const problem = !db.email ? 'no_server_email' : recipients ? undefined : 'all_opted_out';
    return { problem, recipients: problem ? 0 : recipients, to_certificates: false, last_success_at: null };
  }

  function view() {
    const { off, ...st } = db.alertSettings;
    const there = new Set(db.containers.filter((c) => !c.system).map(idOf));
    const services = [...new Set([...there, ...st.left_out])].sort().map((id) => {
      const [stack, name] = id.includes('/') ? id.split('/') : ['', id];
      return { id, stack, name, gone: !there.has(id) };
    });
    return { ...st, types: TYPES.map((t) => ({ ...t, on: !off.includes(t.id) })), percent_limits: LIMITS, services, services_known: true, destinations: destinations(), email: email() };
  }

  const names = (ids) => ids.map((id) => destinations().find((d) => d.id === id).name).join(', ') || 'web interface only';
  const texts = (st) => [
    ...TYPES.map((t) => [t.name, st.off.includes(t.id) ? 'off' : 'on']),
    ['disk threshold', `${st.disk_percent} %`],
    ['memory threshold', `${st.memory_percent} %`],
    ['services left out', st.left_out.join(', ') || 'none'],
    ['critical Alerts sent to', names(st.critical_to)],
    ['warnings sent to', names(st.warning_to)],
  ];

  return {
    isOff: (type) => db.alertSettings.off.includes(type),
    // The services left out follow their stack, and go with it (without to).
    move(stack, to) {
      const st = db.alertSettings;
      st.left_out = st.left_out.flatMap((id) => (!id.startsWith(`${stack}/`) ? [id] : to ? [to + id.slice(stack.length)] : [])).sort();
    },
    uses: (id) => [db.alertSettings.critical_to, db.alertSettings.warning_to].some((to) => to.includes(id)),
    // A deleted webhook leaves both levels.
    forget(id) {
      for (const field of ['critical_to', 'warning_to']) db.alertSettings[field] = db.alertSettings[field].filter((d) => d !== id);
    },
    routes: [
      ['GET', '/api/alerts/settings', () => ok(view())],
      ['PUT', '/api/alerts/settings', (p, b) => {
        const stepUp = unconfirmed();
        if (stepUp) return stepUp;
        const before = db.alertSettings;
        const next = { ...before, off: TYPES.map((t) => t.id).filter((id) => !(b.types?.[id] ?? !before.off.includes(id))) };
        for (const field of ['disk_percent', 'memory_percent']) {
          if (b[field] === undefined) continue;
          if (!(b[field] >= LIMITS.min && b[field] <= LIMITS.max)) return refuse(field, `must be between ${LIMITS.min} and ${LIMITS.max} %`);
          next[field] = b[field];
        }
        for (const field of ['critical_to', 'warning_to']) {
          if (!b[field]) continue;
          if (b[field].some((id) => !destinations().some((d) => d.id === id))) return refuse(field, 'must be among those offered: open this page again');
          next[field] = [...new Set(b[field])].sort();
        }
        if (b.left_out) {
          const known = view().services.map((s) => s.id);
          const gone = b.left_out.find((id) => !known.includes(id));
          if (gone) return refuse('left_out', `there is no service "${gone}" any more: open this page again`);
          next.left_out = [...new Set(b.left_out)].sort();
        }
        const [was, now] = [texts(before), texts(next)];
        const diff = was.flatMap(([name, text], i) => (text === now[i][1] ? [] : [`${name}: ${text} → ${now[i][1]}`])).join('; ');
        closeUnwanted(next.off);
        db.alertSettings = next;
        if (diff) audit('alert.settings', '', diff);
        return ok(view());
      }],
    ],
  };
}
