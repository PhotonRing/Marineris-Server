// Plays the check for Updates: the registries, the images of the server, and
// the comparison (same rules as internal/updatecheck). A digest is any text.

// images is { registry, local, answers }, each by image name. The registry has
// { digest }, or { reason } or { failure } when it gives none; the server has the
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

export function askRegistry(im, name) {
  if (name.includes('@')) return;
  const { digest, reason, failure } = inRegistry(im, name);
  if (failure) im.answers[name] = { ...im.answers[name], failure };
  else im.answers[name] = { digest, reason, at: new Date().toISOString() };
}

const tagOf = (name) => name.split('/').pop().split(':')[1] || 'latest';

// The state of a service; null without a container.
export function checkState(im, name, containers) {
  if (!containers.length) return null;
  if (name.includes('@')) return { state: 'pinned' };
  const tag = tagOf(name);
  if (containers.some((c) => c.image !== name)) return { state: 'not_checked', tag, reason: 'not_applied' };
  const a = im.answers[name] || {};
  const out = { state: 'not_checked', tag, failure: a.failure, checked_at: a.at };
  if (a.reason) return { ...out, state: 'uncheckable', reason: a.reason };
  if (a.digest) out.state = containers.every((c) => c.runs === a.digest) ? 'up_to_date' : 'update_available';
  return out;
}
