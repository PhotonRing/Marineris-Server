// Filling in the templates of a preset (internal/api/oidc_presets.go).

// The address of an app as it is typed, ready for {app}: with a scheme and
// without a slash at the end; '' for none.
export function appAddress(typed) {
  const address = typed.trim().replace(/\/+$/, '');
  return !address || /^[a-z][a-z0-9+.-]*:/i.test(address) && !/^[^/]*:\d/.test(address) ? address : `https://${address}`;
}

const APP = '{app}';

// The Callback addresses of the app at this address; an empty one to type
// while it is not known.
export const presetCallbacks = (preset, app) => (app ? preset.callback_addresses.map((a) => a.replaceAll(APP, app)) : ['']);

// Where the app of a client is, read back from its Callback addresses; '' when
// none of them is as the preset has it.
export function appOf(preset, callbacks) {
  const found = preset.callback_addresses
    .filter((pattern) => pattern.startsWith(APP))
    .flatMap((pattern) => {
      const end = pattern.slice(APP.length);
      return callbacks.filter((a) => a.endsWith(end)).map((a) => a.slice(0, -end.length));
    });
  return found.sort((a, b) => a.length - b.length)[0] ?? '';
}

// What stands for a secret that is not known any more.
export const NO_SECRET = 'CLIENT_SECRET';
const NO_APP = 'https://app.example.com';

// The steps to set up the app of a client, ready to show. A field that is the
// secret alone has no value without it (secret: true); one that has it among
// other things says CLIENT_SECRET in its place (partial: true).
export function presetSteps(preset, client, secret = '') {
  const values = { app: appOf(preset, client.callback_addresses) || NO_APP, issuer: client.issuer, client_id: client.client_id, secret: secret || NO_SECRET };
  const filled = (f) => ({
    label: f.label,
    help: f.help ?? '',
    value: f.value.replace(/\{(app|issuer|client_id|secret)\}/g, (_, name) => values[name]),
    secret: !secret && f.value === '{secret}',
    partial: !secret && f.value !== '{secret}' && f.value.includes('{secret}'),
  });
  return preset.steps.map((s) => ({ title: s.title, text: s.text, fields: (s.fields ?? []).map(filled) }));
}
