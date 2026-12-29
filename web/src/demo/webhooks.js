// The webhooks in the static demo: same answers and messages as
// internal/api/webhooks.go. Nothing is sent: a test always works.
import { covers, parseAddress } from './crowdsec/addresses.js';
import { special } from './crowdsec/special.js';

const NAME = /^[\p{L}\p{N}]([\p{L}\p{N} ._()-]{0,62}[\p{L}\p{N}._()-])?$/u;
const LABEL = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;
const LOCAL = ['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', '100.64.0.0/10', 'fc00::/7'].map(parseAddress);
const FORMATS = [
  { id: 'ntfy', name: 'ntfy', token: 'optional' },
  { id: 'gotify', name: 'Gotify', token: 'required' },
  { id: 'discord', name: 'Discord', token: 'none' },
  { id: 'generic', name: 'Generic JSON', token: 'optional' },
];

// The IP address or the name in an address, or why it is refused: what both kinds
// of address have in common.
function hostOf(address, schemes, malformed) {
  if (!address) return { wrong: 'is required' };
  if (address.length > 2048) return { wrong: 'is longer than 2048 characters' };
  if (!schemes.some((s) => address.startsWith(s))) return { wrong: `must start with ${schemes.map((s) => `${s}//`).join(' or ')}` };
  if (address.includes('#')) return { wrong: 'must not contain a # part' };
  const [, authority, path] = address.match(/^https?:\/\/([A-Za-z0-9._~:[\]@!$&'()*+,;=%-]+)([A-Za-z0-9._~:/[\]@!$&'()*+,;=%-]*)(\?[A-Za-z0-9._~:/?[\]@!$&'()*+,;=%-]*)?$/) ?? [];
  if (!authority || /%(?![0-9a-f]{2})/i.test(path)) return { wrong: malformed };
  if (authority.includes('@')) return { wrong: 'must not contain a username or a password' };
  const [, host, port] = authority.toLowerCase().match(/^(.*?)(?::(\d+))?$/);
  if (port !== undefined && !(+port >= 1 && +port <= 65535)) return { wrong: malformed };
  const [, v6, zone] = host.match(/^\[([0-9a-f:.]*:[0-9a-f:.]*)(%25.+)?\]$/) ?? [];
  const ip = parseAddress(v6 ?? host);
  if (ip) return { ip, zone };
  if (/^(.*\.)?localhost$/.test(host)) return { localhost: true };
  const labels = host.split('.');
  // The browser reads some names of digits alone as an IP address, or not at all.
  if (host.length > 253 || !labels.every((l) => LABEL.test(l)) || !URL.canParse(address)) return { wrong: malformed };
  return { labels };
}

// Like validate.WebhookAddress.
export function addressError(address) {
  const malformed = 'must be an address like https://hooks.example.com/path';
  const { wrong, ip, zone, localhost, labels } = hostOf(address, ['https:'], malformed);
  if (wrong) return wrong;
  if (localhost || (ip && (zone || special(ip)))) return 'must be on the internet: not this server nor a local network';
  return ip || (labels.length > 1 && !/^\d+$/.test(labels.at(-1))) ? '' : malformed;
}

// Like validate.LocalWebhookAddress.
export function localAddressError(address) {
  const { wrong, ip, zone, localhost } = hostOf(address, ['http:', 'https:'], 'must be an address like http://192.168.1.10/path');
  if (wrong) return wrong;
  return localhost || (ip && (zone || !LOCAL.some((range) => covers(range, ip)))) ? 'must be on the local network: not this server nor the internet' : '';
}

// Like Format.CheckAddress (internal/webhooks), for an address that the checks above accept.
export function formatAddressError(format, address) {
  const [, path, query] = address.match(/^https?:\/\/[^/?]+([^?]*)(\?.*)?$/);
  if (format === 'ntfy' && (query !== undefined || !/^\/[-_A-Za-z0-9]{1,64}$/.test(path))) return 'must be that of a topic, like https://ntfy.sh/my-topic';
  if (format === 'gotify' && (query !== undefined || /\/message\/*$/.test(path))) return 'must be that of the server, like https://gotify.example.com, without /message';
  if (format === 'discord' && !/^\/api(\/v\d+)?\/webhooks\/\d+\/[-_A-Za-z0-9]+$/.test(path)) return 'must be that of a Discord webhook, like https://discord.com/api/webhooks/123/abc';
  return '';
}

// Like Hosts.Place (internal/outbound): the kind of an address, or why not.
export function placeOf(db, address, local, { routesRefused = false } = {}) {
  const host = new URL(address).hostname;
  if (host === db.settings.ui_host || db.domains.some((d) => host === `${db.settings.auth_subdomain}.${d.name}`)) return { wrong: 'must not be on the host of the web interface or of a sign-in portal' };
  const routes = db.routes.filter((r) => r.host === host);
  if (routesRefused && routes.length) return { wrong: 'must not be on a route of this server, which stops with it' };
  const served = /^https:\/\/[^/:?]+(:443)?([/?]|$)/.test(address) && routes.some((r) => r.enabled);
  if (local && served) return { wrong: 'is on a route of this server, which is not reached through the local network' };
  return { place: local ? 'local' : served ? 'route' : 'internet' };
}

export function webhookRoutes({ db, ok, fail, notFound, audit, unconfirmed, newID, alerting }) {
  // Address and token stay in the page, as they stay in the real server.
  const view = ({ address, token, ...w }) => {
    const { protocol, host } = new URL(address);
    return { ...w, scheme: protocol.slice(0, -1), host, token_set: !!token, used: alerting.uses(`webhook:${w.id}`) };
  };
  const isOwner = () => !!db.session?.rights?.owner;
  const onlyOwner = () => ({ err: fail(403, 'not_allowed', 'only the Owner adds or changes a webhook on the local network') });
  const routesOf = (address) => db.routes.filter((r) => r.host === new URL(address).hostname);

  // Why a test is not sent, by the route it goes to; '' when it is.
  function refusal(w) {
    if (w.place !== 'route') return '';
    const routes = routesOf(w.address);
    if (!routes.length) return 'no route of this server has this host any more';
    if (!routes.some((r) => r.enabled)) return 'its route is turned off';
    return routes.some((r) => r.enabled && r.auth === 'none') ? '' : 'its route is not Public';
  }
  const refuse = (field, why) => ({ err: fail(400, 'invalid', `${field}: ${why}`, { field }) });
  const find = (id) => db.webhooks.find((w) => w.id === +id);

  // Returns the webhook after the request, or an error.
  function read(b, saved = { address: '', token: '', place: 'internet' }) {
    const next = { ...saved, name: (b.name || '').trim(), format: b.format };
    if (!NAME.test(next.name)) return refuse('name', "must be 1-64 characters: letters, digits, spaces, '.', '_', '(', ')' or '-', starting with a letter or digit");
    const tokens = FORMATS.find((f) => f.id === next.format)?.token;
    if (!tokens) return refuse('format', 'must be one of those offered');
    const wasLocal = saved.place === 'local';
    const local = b.local ?? wasLocal;
    if ((local || wasLocal) && !isOwner()) return onlyOwner();
    if (b.address !== undefined) next.address = b.address.trim();
    const kind = () => (b.address === undefined && local === wasLocal ? {} : placeOf(db, next.address, local));
    const malformed = local ? localAddressError(next.address) : addressError(next.address);
    const { place = saved.place, wrong } = malformed ? { wrong: malformed } : kind();
    next.place = place;
    const refused = wrong || formatAddressError(next.format, next.address);
    if (refused) return refuse('address', refused);
    if (tokens === 'none') {
      if (b.token?.trim()) return refuse('token', 'this format has none: its address is enough');
      next.token = '';
    } else if (b.token !== undefined) next.token = b.token.trim();
    else if (saved.token && next.address !== saved.address) return refuse('token', `enter the token again${tokens === 'required' ? '' : ', or remove it'}: the address changed`);
    if (!next.token && tokens === 'required') return refuse('token', 'is required');
    if (next.token && !/^[!-~]{1,1024}$/.test(next.token)) return refuse('token', 'must be 1-1024 characters: letters, digits or punctuation, without spaces or accents');
    if (db.webhooks.some((w) => w.id !== saved.id && w.name.toLowerCase() === next.name.toLowerCase())) return { err: fail(409, 'conflict', 'an item with the same name already exists') };
    if (next.address !== saved.address || next.token !== saved.token || next.format !== saved.format) next.last_success_at = null;
    return { next };
  }

  // Like webhookDiff.
  function changes(from, to) {
    const [was, host] = [view(from).host, view(to).host];
    const token = to.token ? 'token changed' : 'token removed';
    return [
      was === host ? host : `${was} → ${host}`,
      ...(from.name === to.name ? [] : [`name: ${from.name} → ${to.name}`]),
      ...(from.format === to.format ? [] : [`format: ${from.format} → ${to.format}`]),
      ...(from.address === to.address ? [] : ['address changed']),
      ...(from.place !== 'local' && to.place === 'local' ? ['now on the local network'] : []),
      ...(from.place === 'local' && to.place !== 'local' ? ['no longer on the local network'] : []),
      ...(from.token === to.token ? [] : [token]),
    ].join('; ');
  }

  return [
    ['GET', '/api/webhooks', () => ok({ formats: FORMATS, webhooks: db.webhooks.map(view).sort((a, b) => a.name.localeCompare(b.name)) })],
    ['POST', '/api/webhooks', (p, b) => {
      const stepUp = unconfirmed();
      if (stepUp) return stepUp;
      const { err, next } = read(b);
      if (err) return err;
      const w = { id: newID(), ...next };
      db.webhooks.push(w);
      audit('webhook.add', w.name, `${view(w).host}${w.place === 'local' ? '; on the local network' : ''}`);
      return ok(view(w));
    }],
    ['PUT', '/api/webhooks/{id}', (p, b) => {
      const stepUp = unconfirmed();
      if (stepUp) return stepUp;
      const w = find(p.id);
      if (!w) return notFound();
      const { err, next } = read(b, w);
      if (err) return err;
      audit('webhook.change', next.name, changes(w, next));
      return ok(view(Object.assign(w, next)));
    }],
    ['DELETE', '/api/webhooks/{id}', (p) => {
      const stepUp = unconfirmed();
      if (stepUp) return stepUp;
      const w = find(p.id);
      if (!w) return notFound();
      const { host, used } = view(w);
      db.webhooks = db.webhooks.filter((x) => x !== w);
      alerting.forget(`webhook:${w.id}`);
      audit('webhook.delete', w.name, `${host}${used ? '; no longer a Destination of the Alerts' : ''}`);
      return ok({ ok: true });
    }],
    ['POST', '/api/webhooks/{id}/test', (p) => {
      const w = find(p.id);
      if (!w) return notFound();
      const why = refusal(w);
      if (why) {
        audit('webhook.test', w.name, `${view(w).host}: not sent, ${why}`);
        return ok({ ok: false, status: 0, why });
      }
      w.last_success_at = new Date().toISOString();
      const status = w.format === 'discord' ? 204 : 200; // what each app answers
      audit('webhook.test', w.name, `${view(w).host}: HTTP ${status}`);
      return ok({ ok: true, status });
    }],
  ];
}
