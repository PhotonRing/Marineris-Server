// The Alert settings, as GET /api/alerts/settings gives them, and as the form of
// the Alerts page holds them.

export const formOf = (s) => ({
  on: Object.fromEntries(s.types.map((t) => [t.id, t.on])),
  disk_percent: s.disk_percent,
  memory_percent: s.memory_percent,
  left_out: [...s.left_out],
  critical_to: [...s.critical_to],
  warning_to: [...s.warning_to],
});

// The types with a threshold, each with its field.
export const thresholds = { disk_full: 'disk_percent', memory_full: 'memory_percent' };

// What saving the form sends. The threshold of a type that is off is not on the
// page: it stays as it is.
export function settingsBody(form) {
  const body = { types: { ...form.on }, left_out: [...form.left_out], critical_to: [...form.critical_to], warning_to: [...form.warning_to] };
  for (const [type, field] of Object.entries(thresholds)) {
    if (form.on[type]) body[field] = Math.round(Number(form[field]));
  }
  return body;
}

// The help of a threshold. A full disk is critical from 95 % on, whatever the
// threshold (diskFinding, internal/api/watch.go).
export function thresholdHelp(type, percent, { min, max }) {
  const range = `${min} to ${max} %`;
  if (type !== 'disk_full') return range;
  return percent > 95 ? `${range}. The Alert is critical from the start.` : `${range}. The Alert is critical from 95 %.`;
}

// The services as the options of the multi-select. Two stacks may each have an "app".
export const serviceOptions = (services) =>
  services.map(({ id, stack, name, gone }) => ({
    value: id,
    label: stack ? `${name} of ${stack}` : name,
    hint: gone ? 'no container now' : stack ? '' : 'in no stack',
  }));

export const destinationOptions = (destinations) => destinations.map(({ id, name }) => ({ value: id, label: name }));

// Whether the Alerts can go out by e-mail; if not, why, by the codes of
// internal/api/alert_sending.go, and the page where to act.
const proxy = { path: '/proxy', name: 'Proxy & SSO' };
const account = { path: '/account', name: 'Account' };
const EMAIL_PROBLEMS = {
  no_server_email: { text: 'No e-mail can go out: this server has no Server e-mail. It is set up in', page: proxy },
  unreadable: { text: 'No e-mail can go out: the saved password of the Server e-mail cannot be read. Enter it again in', page: proxy },
  no_address: { text: 'No e-mail can go out: neither the Administrators nor the certificates have an address.' },
  all_opted_out: { text: 'No e-mail goes out: every Administrator who could get the Alerts turned them off. Each one chooses in their', page: account },
};

export function emailState({ problem, recipients, to_certificates }) {
  if (problem) return { works: false, ...(EMAIL_PROBLEMS[problem] ?? { text: 'No e-mail can go out.' }) };
  if (to_certificates) return { works: true, text: 'E-mails go to the address of the certificates: no Administrator has one of their own.' };
  return { works: true, text: `E-mails go to ${recipients} ${recipients === 1 ? 'Administrator' : 'Administrators'}.` };
}
