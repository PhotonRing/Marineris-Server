// What the Owner accepts of an Unsafe stack: same rules as
// internal/stacks/acceptance.go. An acceptance is worth one finding.
export const settingKey = ({ service = '', setting, value }) => JSON.stringify([service, setting, value]);

// Takes one entry equal to f out of a list of keys, or says there is none.
function take(keys, f) {
  const i = keys.indexOf(settingKey(f));
  if (i >= 0) keys.splice(i, 1);
  return i >= 0;
}

export const unsafeSettings = (findings) =>
  findings.filter((f) => f.level === 'unsafe').map(({ service = '', setting, value }) => ({ service, setting, value }));

// The findings, each accepted or not, and the state they put the stack in.
export function review(findings, accepted = []) {
  const left = accepted.map(settingKey);
  const out = findings.map((f) => (f.level === 'unsafe' && take(left, f) ? { ...f, accepted: true } : f));
  let policy = 'clear';
  if (out.some((f) => f.level !== 'unsafe')) policy = 'refused';
  else if (out.some((f) => !f.accepted)) policy = 'waiting';
  else if (out.length) policy = 'accepted';
  return { findings: out, policy };
}

// The acceptances that still match a finding.
export function keepAccepted(findings, accepted) {
  const found = unsafeSettings(findings).map(settingKey);
  return accepted.filter((a) => take(found, a));
}

export const sameSettings = (a, b) => JSON.stringify(a.map(settingKey).sort()) === JSON.stringify(b.map(settingKey).sort());
