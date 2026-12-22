// What the form of a new OIDC client takes from its preset and from the route or
// the address of its app.
import { accessForm } from './access.js';
import { proposeClientID } from './clientid.js';
import { appAddress, presetCallbacks } from './oidcpreset.js';

export const routeAddress = (r) => `https://${r.host}${r.path_prefix || ''}`;

// The most precise of the domains a host is in.
export const domainOfHost = (host, domains) =>
  domains.filter((d) => host === d.name || host.endsWith(`.${d.name}`)).sort((a, b) => b.name.length - a.name.length)[0];

// The host of an address, or '' while it is not one.
const hostOf = (address) => (URL.canParse(address) ? new URL(address).hostname : '');

const OPTIONS = { pkce: true, id_token_claims: false, refresh_tokens: false, secret_method: 'client_secret_basic' };

// The fields of a new client for these choices: the preset, or null; the route,
// or null; the address typed for an app without a route. A client is never
// Public: a Public route gives "any User".
export function proposed({ preset = null, route = null, address = '' }, domains) {
  const app = route ? routeAddress(route) : preset ? appAddress(address) : '';
  const domain = domainOfHost(hostOf(app), domains) || domains[0];
  const name = preset?.name ?? route?.name ?? '';
  return {
    name,
    client_id: proposeClientID(name),
    domain_id: domain?.id ?? null,
    callback_addresses: preset ? presetCallbacks(preset, app) : [app && `${app}/`],
    ...accessForm(route && { ...route, auth: route.auth === 'none' ? 'authelia' : route.auth }),
    ...Object.fromEntries(Object.entries(OPTIONS).map(([k, v]) => [k, preset ? preset[k] : v])),
  };
}

// The fields to change when other choices are made: those still as the previous
// ones filled them in. What was typed stays.
export function reproposed(form, from, to, domains) {
  const next = proposed(to, domains);
  const untouched = Object.entries(proposed(from, domains)).filter(([k, v]) => JSON.stringify(form[k]) === JSON.stringify(v));
  return Object.fromEntries(untouched.map(([k]) => [k, next[k]]));
}
