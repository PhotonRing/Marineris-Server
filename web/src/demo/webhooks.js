// The webhooks in the static demo: same answers and messages as
// internal/api/webhooks.go. Nothing is sent: a test always works.
const NAME = /^[\p{L}\p{N}]([\p{L}\p{N} ._()-]{0,62}[\p{L}\p{N}._()-])?$/u;
const HOST = /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$/;
const FORMATS = [
  { id: 'ntfy', name: 'ntfy', token: 'optional' },
  { id: 'gotify', name: 'Gotify', token: 'required' },
  { id: 'discord', name: 'Discord', token: 'none' },
  { id: 'generic', name: 'Generic JSON', token: 'optional' },
];

// Like validate.WebhookAddress, except that it takes no IP address.
export function addressError(address) {
  if (!address) return 'is required';
  if (address.length > 2048) return 'is longer than 2048 characters';
  if (!address.startsWith('https:')) return 'must start with https://';
  if (address.includes('#')) return 'must not contain a # part';
  const malformed = 'must be an address like https://hooks.example.com/path';
  const [, authority] = address.match(/^https:\/\/([^/?]+)[A-Za-z0-9._~:/?[\]@!$&'()*+,;=%-]*$/) ?? [];
  if (!authority) return malformed;
  if (authority.includes('@')) return 'must not contain a username or a password';
  const [, host, port] = authority.toLowerCase().match(/^(.*?)(?::(\d+))?$/);
  if (/^(.*\.)?localhost$/.test(host) || /^[\d.]+$/.test(host) || host.startsWith('[')) return 'must be on the internet: not this server nor a local network';
  if (!HOST.test(host) || port !== undefined && !(+port >= 1 && +port <= 65535)) return malformed;
  return '';
}

// Like Format.CheckAddress (internal/webhooks), for an address that addressError accepts.
export function formatAddressError(format, address) {
  const [, path, query] = address.match(/^https:\/\/[^/?]+([^?]*)(\?.*)?$/);
  if (format === 'ntfy' && (query !== undefined || !/^\/[-_A-Za-z0-9]{1,64}$/.test(path))) return 'must be that of a topic, like https://ntfy.sh/my-topic';
  if (format === 'gotify' && (query !== undefined || /\/message\/*$/.test(path))) return 'must be that of the server, like https://gotify.example.com, without /message';
  if (format === 'discord' && !/^\/api(\/v\d+)?\/webhooks\/\d+\/[-_A-Za-z0-9]+$/.test(path)) return 'must be that of a Discord webhook, like https://discord.com/api/webhooks/123/abc';
  return '';
}

export function webhookRoutes({ db, ok, fail, notFound, audit, unconfirmed, newID }) {
  db.webhooks ??= [];
  // Address and token stay in the page, as they stay in the real server.
  const view = ({ address, token, ...w }) => ({ ...w, scheme: 'https', host: new URL(address).host, token_set: !!token, used: false });
  const refuse = (field, why) => ({ err: fail(400, 'invalid', `${field}: ${why}`, { field }) });
  const find = (id) => db.webhooks.find((w) => w.id === +id);

  // Returns the webhook after the request, or an error.
  function read(b, saved = { address: '', token: '' }) {
    const next = { ...saved, name: (b.name || '').trim(), format: b.format };
    if (!NAME.test(next.name)) return refuse('name', "must be 1-64 characters: letters, digits, spaces, '.', '_', '(', ')' or '-', starting with a letter or digit");
    const tokens = FORMATS.find((f) => f.id === next.format)?.token;
    if (!tokens) return refuse('format', 'must be one of those offered');
    if (b.address !== undefined) next.address = b.address.trim();
    const wrong = addressError(next.address) || formatAddressError(next.format, next.address);
    if (wrong) return refuse('address', wrong);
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
      audit('webhook.add', w.name, view(w).host);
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
      db.webhooks = db.webhooks.filter((x) => x !== w);
      audit('webhook.delete', w.name, view(w).host);
      return ok({ ok: true });
    }],
    ['POST', '/api/webhooks/{id}/test', (p) => {
      const w = find(p.id);
      if (!w) return notFound();
      w.last_success_at = new Date().toISOString();
      audit('webhook.test', w.name, `${view(w).host}: HTTP 200`);
      return ok({ ok: true, status: 200 });
    }],
  ];
}
