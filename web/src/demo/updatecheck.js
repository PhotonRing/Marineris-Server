// Plays the check for Updates: the registries, the images of the server, and
// the comparison (same rules as internal/updatecheck). A digest is any text.

// images is { registry, local, answers }, each by image name. The registry has
// { digest }, with { fails } when that image does not start properly, or
// { reason } or { failure } when it gives none; the server has the
// images its containers run.
export function images(containers, registry, answers) {
  return { registry, local: Object.fromEntries(containers.map((c) => [c.image, c.runs])), answers };
}

const inRegistry = (im, name) => im.registry[name] || { digest: `${name} today` };

// The image of a new container, downloaded when the server does not have it, or
// when pull asks for the newest.
export function imageToRun(im, name, pull) {
  if (pull || !im.local[name]) {
    const { digest = `${name} today` } = inRegistry(im, name);
    im.local[name] = digest;
    if (!inRegistry(im, name).reason) im.answers[name] = { digest, at: new Date().toISOString() };
  }
  return im.local[name];
}

// Pinned: it never has an Update. Here by its digest only: no stack of the demo
// has “pull_policy: never”, which pins an image too.
export const isPinned = (name) => name.includes('@');

export function askRegistry(im, name) {
  if (isPinned(name)) return;
  const { digest, reason, failure } = inRegistry(im, name);
  if (failure) im.answers[name] = { ...im.answers[name], failure };
  else im.answers[name] = { digest, reason, at: new Date().toISOString() };
}

const tagOf = (name) => name.split('/').pop().split(':')[1] || 'latest';

// The state of a service; null without a container.
export function checkState(im, name, containers) {
  if (!containers.length) return null;
  if (isPinned(name)) return { state: 'pinned' };
  const tag = tagOf(name);
  if (containers.some((c) => c.image !== name)) return { state: 'not_checked', tag, reason: 'not_applied' };
  const a = im.answers[name] || {};
  const out = { state: 'not_checked', tag, failure: a.failure, checked_at: a.at };
  if (a.reason) return { ...out, state: 'uncheckable', reason: a.reason };
  if (a.digest) out.state = containers.every((c) => c.runs === a.digest) ? 'up_to_date' : 'update_available';
  return out;
}

const isZone = (name) => {
  try {
    return !!new Intl.DateTimeFormat('en', { timeZone: name });
  } catch {
    return false;
  }
};

// What the general settings refuse of the daily check: { field, why }, or null.
export function refusedSchedule({ update_check_time: time, update_check_zone: zone }) {
  if (time !== undefined && !/^([01]\d|2[0-3]):[0-5]\d$/.test(time)) return { field: 'update_check_time', why: 'must be a time of day between 00:00 and 23:59' };
  if (zone && !isZone(zone)) return { field: 'update_check_zone', why: 'must be a time zone, like Europe/Paris' };
  return null;
}

// When the daily check runs, for the audit log.
export const scheduleText = (st) => (st.update_check_enabled ? `checked every day at ${st.update_check_time} (${st.update_check_zone || 'UTC'})` : 'no daily check');
