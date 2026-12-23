// What the check for Updates found about a service, in words (see
// internal/updatecheck/state.go).
import { fromNow } from './fromnow.js';

const states = {
  up_to_date: 'Up to date',
  update_available: 'Update available',
  pinned: 'Pinned',
  uncheckable: 'Cannot be checked',
  not_checked: 'Not checked yet',
};

// Why there is no answer: lasting reasons, then those the next check may not meet.
const reasons = {
  sign_in_required: 'the registry asks for a sign-in, because the image is private or does not exist',
  not_found: 'the registry has no such image or tag',
  internal_address: 'its registry has an internal address, which Marineris does not contact',
  not_from_registry: 'its name does not lead to a registry',
  no_network: 'the registry could not be reached',
  timeout: 'the registry took too long to answer',
  registry_error: 'the registry answered with an error',
  too_many_requests: 'the registry had too many requests from this address',
};

export const why = (reason) => reasons[reason] || reason;

// Why a control is off. The state of the service, next to it, says what pinned means.
export const PINNED = 'This image is pinned';
export const ALL_PINNED = 'Every image of this stack is pinned: they never have an update';

// label is the state in two or three words, note what explains it ('' when
// there is nothing to add).
export function describeCheck(check, now = Date.now()) {
  const label = states[check.state] || check.state;
  if (check.state === 'pinned') return { label, note: 'compose.yaml names this image by its digest, or says never to download it (pull_policy: never): it never has an update.' };
  if (check.reason === 'not_applied') return { label, note: 'The image changed in compose.yaml: apply the changes, then check.' };
  const notes = [];
  if (check.reason) notes.push(`${why(check.reason).replace(/^./, (c) => c.toUpperCase())}.`);
  if (check.failure) {
    notes.push(`The last check failed: ${why(check.failure)}.`);
    if (check.checked_at) notes.push(`This is what was known ${fromNow(check.checked_at, now)}.`);
  }
  return { label, note: notes.join(' ') };
}

// What happened with the image the registry has now, when the service had it and
// left it.
const lefts = { update_failed: 'The last try failed', returned: 'You returned from it' };
export const describeLeft = (check) => lefts[check?.left] || '';
