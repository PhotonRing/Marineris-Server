// The Update of a stack, or the return of a service to its Previous image, as
// the API describes it with the services (internal/api/stack_updates.go): where
// it is or how it ended, in words, and why one cannot start.
import { isOldCompose } from './oldcompose.js';
import { why as registryReason } from './updatecheck.js';

// Whether it waits or runs: an outcome says that it is over.
export const isUpdating = (summary) => !!summary?.update && !summary.update.outcome;

export const updatingTitle = 'An update of this stack is running: it cannot be changed until the update is over';

// Whether an error may only be Marineris, or the proxy in front, not answering
// for a moment. A sign-in that ended has a code and no status.
export const isPassing = (err) => (err?.status ? err.status >= 500 : !err?.code);

const words = new Intl.ListFormat('en');
const list = (names) => words.format(names);
const many = (names, one, several) => (names.length === 1 ? one : several);
const sentence = (text) => `${text.replace(/^./, (c) => c.toUpperCase())}.`;

// The reason of a failure, without what only says which program gave it.
const PREFIX = /^(updates|stacks|store|docker|registry|updatecheck|Error response from daemon): */i;
// What Docker says of a download that the check for Updates has words for.
const DOWNLOADS = [
  [/pull access denied|unauthorized/i, 'sign_in_required'],
  [/manifest unknown/i, 'not_found'],
  [/toomanyrequests/i, 'too_many_requests'],
];
export function sayReason(reason) {
  let said = String(reason ?? '').trim();
  while (PREFIX.test(said)) said = said.replace(PREFIX, '');
  if (/context deadline exceeded/.test(said)) return 'this took too long';
  const known = DOWNLOADS.find(([docker]) => docker.test(said));
  return known ? registryReason(known[1]) : said.replace(/\.$/, '');
}

// { service, reason } in a sentence. What the watch of a service finds begins
// with "it" (internal/updates/watch.go).
function sayFailure({ service, reason }) {
  const why = sayReason(reason);
  if (!service) return sentence(why);
  return /^(it|its) /.test(why) ? `${service} did not start properly: ${why}.` : `${service}: ${sentence(why)}`;
}

export const stepNames = { waiting: 'Waiting', downloading: 'Downloading', starting: 'Starting', watching: 'Watching', returning: 'Returning' };

function progress(u) {
  const about = u.updated.length ? u.updated : u.services;
  const tone = '';
  if (u.return) {
    const lines = { waiting: 'It starts once the update of another stack is over.' };
    return {
      tone, title: `Returning ${list(u.services)} to its previous image`,
      lines: [lines[u.step] || 'The service is recreated with the image it ran before, then watched until it has started properly.'],
      steps: u.step === 'waiting' ? ['waiting', 'returning'] : ['returning'],
    };
  }
  const lines = {
    waiting: ['It starts once the update of another stack is over.'],
    downloading: ['Looking for newer images and downloading them. Your services run as before meanwhile.'],
    starting: [`Starting ${list(about)} with ${many(about, 'its newer image', 'their newer images')}.`],
    watching: [`Watching whether ${list(about)} ${many(about, 'starts', 'start')} properly. This can take a few minutes.`],
    returning: [...(u.failure ? [sayFailure(u.failure)] : []), `The ${many(about, 'previous image is', 'previous images are')} coming back.`],
  };
  const steps = ['downloading', 'starting', 'watching'];
  if (u.step === 'waiting') steps.unshift('waiting');
  if (u.step === 'returning') steps.push('returning');
  return { tone, title: 'Update running', lines: lines[u.step] || [], steps };
}

const NOTHING_ELSE = 'Marineris tries nothing else: this needs you. The logs may say more, and so may the release notes of the app.';

function returnResult(u) {
  const name = list(u.services);
  if (u.outcome === 'returned') {
    return { tone: 'ok', title: `${name} is back to its previous image`, lines: ['Only the image came back, not the data. To go forward again, update the service.'] };
  }
  return { tone: 'error', title: `The return of ${name} to its previous image failed`, lines: [sayFailure(u.return_failure || {}), NOTHING_ELSE], failures: [u.return_failure] };
}

function updateResult(u) {
  const back = many(u.updated, 'previous image is', 'previous images are');
  switch (u.outcome) {
    case 'updated':
      return { tone: 'ok', title: 'Updated', lines: [`${list(u.updated)} now ${many(u.updated, 'has its newer image', 'have their newer images')}.`] };
    case 'up_to_date':
      return { tone: 'ok', title: 'Already up to date', lines: ['There is no newer image: nothing was recreated.'] };
    case 'download_failed':
      return {
        tone: 'warning', title: 'The update stopped before it changed anything',
        lines: [
          `The download did not finish. ${sayFailure(u.failure || {})}`, 'Your services run as before.',
          ...(u.return_failure ? [`The server may keep a newer image under the same name, which “Recreate” would then start. ${sayFailure(u.return_failure)}`] : []),
        ],
      };
    case 'returned':
      return {
        tone: 'warning', title: `The update failed: the ${back} back`, failures: [u.failure],
        lines: [
          sayFailure(u.failure || {}),
          `${list(u.updated)} ${many(u.updated, 'runs the image it had', 'run the images they had')} before. Only the image came back, not the data.`,
          ...(u.failure?.service ? ['The container that failed was replaced: the logs are those of the previous image.'] : []),
        ],
      };
    default: // return_failed
      return {
        tone: 'error', title: 'The update failed, and so did the return to the previous image', failures: [u.failure, u.return_failure],
        lines: [`With the newer image: ${sayFailure(u.failure || {})}`, `With the previous one: ${sayFailure(u.return_failure || {})}`, NOTHING_ELSE],
      };
  }
}

// A good result is news for a day; a failure stays until the next update.
const NEWS = 24 * 3600 * 1000;

// An Automatic update that failed has a notice of its own, until someone closes it.
const isNoticed = (u) => u.automatic && !!(u.failure || u.return_failure);

// describeUpdate says where an Update is ({ steps }) or how it ended ({ logs:
// the services whose logs may say why }), with { tone, title, lines }. It is null
// when there is nothing to show.
export function describeUpdate(u, now = Date.now()) {
  if (!u) return null;
  if (!u.outcome) return progress(u);
  if (isNoticed(u)) return null;
  return result(u, now);
}

// What describeUpdate says, for the notice of an Automatic update that failed.
export function describeFailure(u) {
  const said = result(u);
  const next = u.outcome !== 'download_failed' && u.failure?.service ? 'This image is not tried again automatically, only a newer one.' : '';
  return { ...said, title: said.title.replace(/^The update/, 'The automatic update'), lines: [...said.lines, ...(next ? [next] : [])] };
}

function result(u, now = Date.now()) {
  const { failures = [], ...out } = u.return ? returnResult(u) : updateResult(u);
  const still = u.still_failing || [];
  for (const f of still) out.lines.push(`${f.service} did not work before either, and still does not: ${sayReason(f.reason)}.`);
  if (still.length && out.tone === 'ok') out.tone = 'warning';
  if (out.tone === 'ok' && now - Date.parse(u.ended_at) > NEWS) return null;
  return { ...out, logs: [...new Set([...failures, ...still].map((f) => f?.service).filter(Boolean))] };
}

// Before Docker 29, a list of containers only tells the health in the status.
const lacksHealthcheck = (c) => c.state === 'running' && (c.health ? c.health === 'none' : !/\((healthy|unhealthy|health: \w+)\)/.test(c.status));
const pinned = (service) => service.update_check?.state === 'pinned';

// The services an Update asked for, or the return of the one named, is about.
// crashOnly: nothing but a crash at start would be noticed.
export const concerned = (services, name = '') =>
  services.filter((s) => (name ? s.name === name : s.containers.length && !pinned(s))).map((s) => ({ ...s, crashOnly: s.containers.some(lacksHealthcheck) }));

// What else is recreated or restarted with a service: those that share its
// network, IPC or PID namespace. '' without any.
export function sayFollowers({ name, followers = [] }) {
  if (!followers.length) return '';
  return `Recreating, updating or restarting ${name} does the same to ${list(followers)}, which ${many(followers, 'shares', 'share')} its network or its processes.`;
}

const PENDING = 'compose.yaml was saved but not applied: press “Apply changes” first';

// The same, in the dialog before an update or a return.
export function sayRecreatedToo({ followers = [] }) {
  return followers.length ? `${list(followers)} ${many(followers, 'is', 'are')} recreated with it, because ${many(followers, 'it shares', 'they share')} its network or its processes.` : '';
}

// Why neither an update nor a return can start; '' when one can.
function refused(summary) {
  if (isOldCompose(summary.update_problem)) return 'Updates need the compose.yml of this version of Marineris: see the top of the page';
  return summary.pending_changes ? PENDING : '';
}

export function stackUpdateOff(summary) {
  return refused(summary) || (concerned(summary.services).length ? '' : 'Every image of this stack is pinned: they never have an update');
}

export function updateOff(summary, service) {
  if (!service.containers.length) return 'No container yet: deploy the stack first';
  return refused(summary) || (pinned(service) ? 'This image is pinned: it never has an update' : '');
}

export function returnOff(summary, service) {
  if (!service.containers.length) return 'No container yet: deploy the stack first';
  if (!service.previous_image) return 'No previous image to return to: there is one after an update';
  if (service.previous_image.gone) return 'The previous image is no longer on the server';
  return refused(summary);
}
