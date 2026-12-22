// Who a Restricted route or OIDC client admits: its Allow-list, as the API gives
// it: { groups: [{ id, name }], users: [{ id, username, display_name }] }.

// Its names, abridged with a count when long; '' when it admits no one.
export function allowText(list) {
  const names = [...(list?.groups || []).map((g) => g.name), ...(list?.users || []).map((u) => u.username)];
  return names.length > 3 ? `${names.slice(0, 3).join(', ')} +${names.length - 3}` : names.join(', ');
}

// Every name of routes or clients, for a warning before a change.
export const namesOf = (items) => items.map((x) => x.name).join(', ');

// What Marineris cannot do when someone loses access to an app.
export const APP_SESSION = 'The app itself may keep people signed in until its own session ends.';

// Before cutting someone's access: the same, with the clients that admit them;
// '' without any.
export const stillSignedIn = (clients) =>
  clients?.length ? ` OIDC clients that admit them: ${namesOf(clients)}. ${APP_SESSION}` : '';

// The same list as the forms edit it and the API takes it: Group names and User ids.
export const allowChoice = (list) => ({
  groups: (list?.groups || []).map((g) => g.name),
  users: (list?.users || []).map((u) => u.id),
});

// The access fields of a form, for an existing route or client or a new one
// open to any User, and what they send to the API.
export const accessForm = (item) => ({ auth: item?.auth ?? 'authelia', allow_list: allowChoice(item?.allow_list) });
export const accessBody = ({ auth, allow_list }) => (auth === 'restricted' ? { auth, allow_list } : { auth });

// What a form sends to change the access of an existing client: both fields, or
// neither when it is still the one the form opened with. The server then keeps
// the access it has, which someone else may have changed meanwhile.
export function accessChange(form, opened) {
  const whole = ({ auth, allow_list }) => ({ auth, allow_list: auth === 'restricted' ? allow_list : allowChoice() });
  const key = (access) => {
    const { auth, allow_list } = whole(access);
    return JSON.stringify([auth, [...allow_list.groups].sort(), [...allow_list.users].sort((a, b) => a - b)]);
  };
  return key(form) === key(opened) ? {} : whole(form);
}

// How a User is admitted: "directly and through family".
export const admittedText = (a) =>
  [...(a.direct ? ['directly'] : []), ...(a.groups.length ? [`through ${a.groups.join(', ')}`] : [])].join(' and ');
