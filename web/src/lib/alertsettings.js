// The Alert settings, as GET /api/alerts/settings gives them, and as the form of
// the Alerts page holds them.

export const formOf = (s) => ({
  on: Object.fromEntries(s.types.map((t) => [t.id, t.on])),
  disk_percent: s.disk_percent,
  memory_percent: s.memory_percent,
  left_out: [...s.left_out],
});

// The types with a threshold, each with its field.
export const thresholds = { disk_full: 'disk_percent', memory_full: 'memory_percent' };

// What saving the form sends. The threshold of a type that is off is not on the
// page: it stays as it is.
export function settingsBody(form) {
  const body = { types: { ...form.on }, left_out: [...form.left_out] };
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
