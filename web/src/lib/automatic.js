// Which services of a stack are updated automatically, as the API gives it with
// the services (internal/api/stack_automatic.go).
const words = new Intl.ListFormat('en');

const OWNER_ONLY = 'Only the Owner chooses, because this stack has unsafe settings';
const UNCHECKED = 'Only the Owner chooses for now: the settings of this stack could not be checked';
const PINNED = 'This image is pinned: it never has an update';

// Why the caller cannot change the choices of a stack; '' when they can. unsafe:
// the stack is known to have an unsafe setting.
const refused = (summary, unsafe) => (summary.may_choose_automatic ? '' : unsafe ? OWNER_ONLY : UNCHECKED);

// The checkbox of a service: { checked, off }, off being why it cannot be changed.
export const serviceChoice = (summary, service, unsafe) => ({ checked: !!service.automatic, off: service.pinned ? PINNED : refused(summary, unsafe) });

// The checkbox of the stack. With one service it is that service's, which it
// names; with several it only shows theirs, without those that are pinned.
export function stackChoice(summary, unsafe) {
  const { services } = summary;
  if (services.length === 1) return { service: services[0].name, indeterminate: false, ...serviceChoice(summary, services[0], unsafe) };
  const can = services.filter((s) => !s.pinned);
  const chosen = can.filter((s) => s.automatic).length;
  return {
    service: '', checked: chosen > 0 && chosen === can.length, indeterminate: chosen > 0 && chosen < can.length,
    off: can.length ? 'Choose service by service' : 'Every image of this stack is pinned: they never have an update',
  };
}

// Whether what the policy found has an unsafe setting, accepted or not.
export const isUnsafe = (stack) => !!stack.locked || stack.findings.some((f) => f.level === 'unsafe');

// What a change of the stack turned off, for the page.
export function describeOff(services, isOwner) {
  const again = isOwner ? 'only you, the Owner, can choose them again' : 'only the Owner can choose them again';
  return `${words.format(services)} ${services.length === 1 ? 'is' : 'are'} no longer updated automatically, because this stack now has unsafe settings: ${again}.`;
}
