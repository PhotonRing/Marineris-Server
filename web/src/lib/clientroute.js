// What the form of a new OIDC client takes from the route of its app.
import { accessForm } from './access.js';
import { proposeClientID } from './clientid.js';

export const routeAddress = (r) => `https://${r.host}${r.path_prefix || ''}`;

// The most precise of the domains a host is in.
const domainOf = (host, domains) =>
  domains.filter((d) => host === d.name || host.endsWith(`.${d.name}`)).sort((a, b) => b.name.length - a.name.length)[0];

// The fields of a new client for this route, or for none. A client is never
// Public: a Public route gives "any User".
export function fromRoute(route, domains) {
  const domain = (route && domainOf(route.host, domains)) || domains[0];
  return {
    name: route?.name ?? '',
    client_id: proposeClientID(route?.name ?? ''),
    domain_id: domain?.id ?? null,
    callback_addresses: [route ? `${routeAddress(route)}/` : ''],
    ...accessForm(route && { ...route, auth: route.auth === 'none' ? 'authelia' : route.auth }),
  };
}

// The fields to change when another route (or none) is chosen: those still as
// the previous choice filled them in. What was typed stays.
export function relinked(form, from, to, domains) {
  const next = fromRoute(to, domains);
  const untouched = Object.entries(fromRoute(from, domains)).filter(([k, v]) => JSON.stringify(form[k]) === JSON.stringify(v));
  return Object.fromEntries(untouched.map(([k]) => [k, next[k]]));
}
