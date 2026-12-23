// Who sees a route on the Hub: 'hidden' (no one), 'users' (those who may open
// it) or 'everyone', people who are not signed in included. It never changes
// who can open the route.

export const VISIBILITY_NAMES = { hidden: 'No one', users: 'Users', everyone: 'Everyone' };

// The boxes of the route form, for an existing route or a new one shown to
// Users, and the visibility they give: only a Public route is shown to everyone.
export const hubForm = (visibility = 'users') => ({ hub_shown: visibility !== 'hidden', hub_everyone: visibility === 'everyone' });
export function hubVisibility({ auth, hub_shown, hub_everyone }) {
  if (!hub_shown) return 'hidden';
  return hub_everyone && auth === 'none' ? 'everyone' : 'users';
}

const CAN_OPEN = {
  none: 'Anyone with the address can open this app',
  authelia: 'Any User can open this app after signing in',
  restricted: 'Only the people you chose can open this app, after signing in',
};
// How the sentence goes on for a route shown to Users.
const USERS_SEE = {
  none: '. Only signed-in Users see it on the Hub.',
  authelia: ', and sees it on the Hub.',
  restricted: '. Only they see it on the Hub.',
};

// What the choices of the route form come to, in a sentence. hubOpen: the Hub
// is open to people who are not signed in.
export function routeSummary({ auth, visibility, enabled }, hubOpen) {
  if (!enabled) return 'This route is off: nobody can open the app or see it on the Hub.';
  const ends = {
    hidden: '. Nobody sees it on the Hub.',
    users: USERS_SEE[auth],
    everyone: hubOpen ? '. Everyone sees it on the Hub, even without signing in.' : '. Only signed-in Users see it on the Hub until you open it in the Settings.',
  };
  return CAN_OPEN[auth] + ends[visibility];
}
